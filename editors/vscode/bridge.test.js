// Uses a real compiler over stdio and a small stand-in for the VS Code API.
const fs = require('node:fs');
const path = require('node:path');
const os = require('node:os');
const vm = require('node:vm');
const assert = require('node:assert/strict');
const {pathToFileURL} = require('node:url');
const exe = path.resolve(process.argv[2] || '../../bin/gofa');
const dir = fs.mkdtempSync(path.join(os.tmpdir(),'gofa-vscode-'));
const file = path.join(dir,'main.gofa');
let text='fn main() {\nprintln(broken())\n}\n';
fs.writeFileSync(file,text);
const doc={languageId:'gofa',version:1,uri:{scheme:'file',toString:()=>pathToFileURL(file).href},getText:()=>text};
const providers={},commands={};
let diagnostics,change,notify,open,close,disposed=false;
fs.mkdirSync(path.join(dir,'lib'));
fs.writeFileSync(path.join(dir,'go.work'),'go 1.23\nuse (\n .\n ./lib\n)\n');
fs.writeFileSync(path.join(dir,'go.mod'),'module example.org/app\ngo 1.23\n');
fs.writeFileSync(path.join(dir,'lib','go.mod'),'module example.org/lib\ngo 1.23\n');
const dep = path.join(dir,'lib','lib.go');
fs.writeFileSync(dep,'package lib\nfunc Value() int { return 1 }\n');
async function until(predicate) {
    for(let i=0;i<200;i++) {
        if(predicate()) return;
        await new Promise(resolve=>setTimeout(resolve,50));
    }
    throw Error('watcher timeout: '+JSON.stringify(diagnostics));
}
const vscode={
    workspace:{
        getWorkspaceFolder:()=>({}),isTrusted:true,textDocuments:[doc],
        getConfiguration:()=>({get:key=>key==='lint'?true:exe}),
        onDidChangeTextDocument:f=>{change=f},
        onDidOpenTextDocument(f){open=f},onDidSaveTextDocument(){},onDidCloseTextDocument(f){close=f},
        createFileSystemWatcher(pattern){
            assert.equal(fs.realpathSync(pattern.root),fs.realpathSync(dir));
            assert.ok(pattern.pattern.includes('*.gofa'), pattern.pattern);
            assert.ok(pattern.pattern.includes('gofa-modules.json'), pattern.pattern);
            return {onDidChange(f){notify=f},onDidCreate(){},onDidDelete(){},dispose(){disposed=true}};
        }
    },
    window:{createOutputChannel:()=>({append(){},appendLine(){}}),showErrorMessage:e=>{throw Error(e)}},
    languages:new Proxy({createDiagnosticCollection:()=>({set:(_,list)=>diagnostics=list,delete(){}})},{
        get(target,key){
            if (key in target) return target[key];
            if (typeof key === 'symbol' || !String(key).startsWith('register')) throw Error('Unexpected vscode.languages.'+String(key));
            return (_,p)=>{providers[key]=p};
        }
    }),
    CodeLens:class{constructor(range,command){this.range=range;this.command=command}},
    commands:{registerCommand(name,fn){commands[name]=fn}},
    ProcessExecution:class{constructor(exe,args,options){Object.assign(this,{exe,args,options})}},
    Task:class{constructor(def,scope,name,source,execution){this.execution=execution}},
    tasks:{executeTask:task=>task.execution},
    Uri:{parse:u=>u},WorkspaceEdit:class {
        changes=[];
        replace(uri,range,text){this.changes.push({uri,range,text})}
    },
    RelativePattern:class{constructor(root,pattern){this.root=root;this.pattern=pattern}},Range:class{constructor(sl,sc,el,ec){this.start={line:sl,character:sc};this.end={line:el,character:ec}}},
    Diagnostic:class{constructor(range,message,severity){Object.assign(this,{range,message,severity})}},
    DiagnosticSeverity:{Error:0,Warning:1,Hint:3},TextEdit:{replace:(_,s)=>s},CompletionItem:class{constructor(label){this.label=label}},
    CodeAction:class{constructor(title,kind){this.title=title;this.kind=kind}},CodeActionKind:{QuickFix:1},
    DebugAdapterExecutable:class{constructor(command,args){this.command=command;this.args=args}},
    debug:{
        configProvider:null,factory:null,startDebugging:(folder,config)=>config,
        registerDebugConfigurationProvider(type,provider){assert.equal(type,'gofa');this.configProvider=provider;return{dispose(){}}},
        registerDebugAdapterDescriptorFactory(type,factory){assert.equal(type,'gofa');this.factory=factory;return{dispose(){}}}
    }
};
const mod={exports:{}},subscriptions=[];
vm.runInNewContext(fs.readFileSync(path.join(__dirname,'extension.js'),'utf8'),{
    module:mod,require:n=>n==='vscode'?vscode:require(n),process,Buffer,clearTimeout,setTimeout
});
(async()=>{
    await mod.exports.activate({subscriptions});
    assert.ok(vscode.debug.configProvider && vscode.debug.factory);
    const resolvedConfig=await vscode.debug.configProvider.resolveDebugConfiguration(null,{});
    assert.equal(resolvedConfig.type,'gofa'); assert.equal(resolvedConfig.request,'launch');
    const previousEditor=vscode.window.activeTextEditor;
    const testFile=path.join(dir,'service_test.gofa');
    vscode.window.activeTextEditor={document:{uri:{fsPath:testFile}}};
    const testConfig=vscode.debug.configProvider.resolveDebugConfiguration(null,{});
    assert.equal(testConfig.mode,'test');
    assert.equal(testConfig.program,testFile);
    vscode.window.activeTextEditor=previousEditor;
    const adapter=vscode.debug.factory.createDebugAdapterDescriptor();
    assert.equal(adapter.command,exe); assert.equal(adapter.args.length,1); assert.equal(adapter.args[0],'dap');
    const lenses=await providers.registerCodeLensProvider.provideCodeLenses(doc);
    assert.equal(lenses.map(l=>l.command.title).join(','),'Run,Debug');
    const mainURI={scheme:'file',fsPath:file,toString:()=>pathToFileURL(file).href};
    const task=await commands['gofa.run'](mainURI);
    assert.equal(task.args.join(' '),'run .');
    assert.equal(task.options.cwd,dir);
    if (process.platform==='darwin') assert.ok(task.options.env.PATH.split(':').includes('/opt/homebrew/bin'));
    const sibling=path.join(dir,'hello.gofa');
    fs.writeFileSync(sibling,'fn main() {}');
    assert.equal((await commands['gofa.run'](mainURI)).args[1],file);
    assert.equal((await commands['gofa.debug'](mainURI)).program,file);
    fs.unlinkSync(sibling);
    const pattern='^A/B 中文$';
    const selected=await commands['gofa.run']({scheme:'file',fsPath:testFile},pattern);
    assert.equal(selected.args.join('|'),'test|--no-cache|-run|'+pattern+'|.');
    const debug=await commands['gofa.debug']({scheme:'file',fsPath:testFile},pattern);
    assert.equal(debug.testRun,pattern);
    assert.equal(debug.mode,'test');
    const complete=()=>providers.registerCompletionItemProvider.provideCompletionItems(doc,{line:1,character:0});
    await complete();
    assert.match(diagnostics[0].message,/broken/);
    text='import "strconv"\nfn main() { n, _ := strconv.Atoi("bad") loop { break } println(n) }\n';
    doc.version++;change({document:doc});
    await complete();
    assert.equal(diagnostics.find(d=>d.code==='gofa.ignored-go-error').severity,1);
    const loop=diagnostics.find(d=>d.code==='gofa.migrate-loop');
    assert.equal(loop.severity,3);
    const migration=await providers.registerCodeActionsProvider.provideCodeActions(doc,loop.range,{diagnostics:[loop]});
    assert.equal(migration[0].edit.changes[0].text,'for');
    text='fn main() {\nprintln(7)\n}\n';
    doc.version++;change({document:doc});
    assert.ok((await complete()).some(x=>x.label==='main'));
    assert.equal(diagnostics.length,0);
    text='fn risky() throws {}\nfn main() {\nrisky()\n}\n';
    doc.version++;change({document:doc});
    await complete();
    assert.match(diagnostics[0].message,/unhandled error/);
    const actions=await providers.registerCodeActionsProvider.provideCodeActions(doc,{start:{line:2,character:0},end:{line:2,character:5}},{diagnostics});
    assert.ok(actions.length>=1 && actions[0].title.includes('catch'));
    assert.equal(actions[0].edit.changes[0].text,' catch err { println(err) }');
    const pendingFix=providers.registerCodeActionsProvider.provideCodeActions(doc,diagnostics[0].range,{diagnostics});
    doc.version++;
    assert.equal((await pendingFix).length,0);
    text='fn main() {\nprintln(7)\n}\n';
    doc.version++;change({document:doc});
    await complete();
    assert.equal(diagnostics.length,0);
    const result=await providers.registerDocumentFormattingEditProvider.provideDocumentFormattingEdits(doc);
    assert.equal(result[0],'fn main() {\n    println(7)\n}\n');
    text='import "example.org/lib"\nfn main() { println(lib.Value()) }\n';
    doc.version++;change({document:doc});
    await complete();
    assert.equal(diagnostics.length,0);
    fs.writeFileSync(dep,'package lib\nfunc Updated() int { return 1 }\n');
    notify(pathToFileURL(dep));
    await until(()=>diagnostics.some(d=>d.message.includes('Value')));
    const members = await providers.registerCompletionItemProvider.provideCompletionItems(doc,{line:1,character:24});
    assert.ok(members.some(m=>m.label==='Updated'));
    assert.ok(!members.some(m=>m.label==='Value'));
    fs.writeFileSync(dep,'package lib\nfunc Value() int { return 1 }\n');
    notify(pathToFileURL(dep));
    await until(()=>diagnostics.length===0);
    const otherFile=path.join(dir,'other.gofa');
    const other={...doc,uri:{scheme:'file',toString:()=>pathToFileURL(otherFile).href},getText:()=> 'fn value() -> int => 1'};
    vscode.workspace.textDocuments.push(other);
    open(other);
    other.version++;
    text='fn main(){println(value())}';
    doc.version++;change({document:doc});
    change({document:other});
    const rename=()=>providers.registerRenameProvider.provideRenameEdits(doc,{line:0,character:19},'answer');
    const edits=await rename();
    assert.equal(edits.changes.length,2);
    assert.ok(edits.changes.some(c=>c.uri===other.uri.toString() && c.text==='answer'));
    const stale=rename();
    other.version++;
    await assert.rejects(stale,/changed during rename/);
    const pending=rename();
    const opened={...other,uri:{scheme:'file',toString:()=>pathToFileURL(path.join(dir,'opened.gofa')).href}};
    vscode.workspace.textDocuments.push(opened);
    open(opened);
    await assert.rejects(pending,/changed during rename/);
    close(opened);
    vscode.workspace.textDocuments.pop();
    close(other);
    vscode.workspace.textDocuments.pop();
    close(doc);
    await until(()=>disposed);
    console.log('LSP client: overlays, rename, dependency refresh, watcher disposal and formatting passed');
})().catch(e=>{console.error(e);process.exitCode=1}).finally(()=>{
    for(const item of subscriptions)item?.dispose?.();
    fs.rmSync(dir,{recursive:true,force:true});
});
