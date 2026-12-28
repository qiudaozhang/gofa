// Uses a real compiler over stdio and a small stand-in for the VS Code API.
const fs = require('node:fs');
const path = require('node:path');
const os = require('node:os');
const vm = require('node:vm');
const assert = require('node:assert/strict');
const {pathToFileURL} = require('node:url');
const exe = path.resolve(process.argv[2] || '../../bin/gora');
const dir = fs.mkdtempSync(path.join(os.tmpdir(),'gora-vscode-'));
const file = path.join(dir,'main.gora');
let text='fn main() {\nprintln(broken())\n}\n';
fs.writeFileSync(file,text);
const doc={languageId:'gora',version:1,uri:{scheme:'file',toString:()=>pathToFileURL(file).href},getText:()=>text};
const providers={};
let diagnostics,change;
const vscode={
    workspace:{
        isTrusted:true,textDocuments:[doc],
        getConfiguration:()=>({get:()=>exe}),
        onDidChangeTextDocument:f=>{change=f},
        onDidOpenTextDocument(){},onDidSaveTextDocument(){},onDidCloseTextDocument(){}
    },
    window:{createOutputChannel:()=>({append(){},appendLine(){}}),showErrorMessage:e=>{throw Error(e)}},
    languages:new Proxy({createDiagnosticCollection:()=>({set:(_,list)=>diagnostics=list})},{
        get(target,key){return target[key] || ((_,p)=>{providers[key]=p})}
    }),
    Range:class{},Diagnostic:class{constructor(_,message){this.message=message}},
    DiagnosticSeverity:{Error:0},TextEdit:{replace:(_,s)=>s},CompletionItem:class{constructor(label){this.label=label}}
};
const mod={exports:{}},subscriptions=[];
vm.runInNewContext(fs.readFileSync(path.join(__dirname,'extension.js'),'utf8'),{
    module:mod,require:n=>n==='vscode'?vscode:require(n),process,Buffer,clearTimeout,setTimeout
});
(async()=>{
    await mod.exports.activate({subscriptions});
    const complete=()=>providers.registerCompletionItemProvider.provideCompletionItems(doc,{line:1,character:0});
    await complete();
    assert.match(diagnostics[0].message,/broken/);
    text='fn main() {\nprintln(7)\n}\n';
    doc.version++;change({document:doc});
    assert.ok((await complete()).some(x=>x.label==='main'));
    assert.equal(diagnostics.length,0);
    const result=await providers.registerDocumentFormattingEditProvider.provideDocumentFormattingEdits(doc);
    assert.equal(result[0],'fn main() {\n    println(7)\n}\n');
    console.log('LSP client: unsaved diagnostics, completion, formatting passed');
})().catch(e=>{console.error(e);process.exitCode=1}).finally(()=>{
    for(const item of subscriptions)item?.dispose?.();
    fs.rmSync(dir,{recursive:true,force:true});
});
