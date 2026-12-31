const vscode = require('vscode');
const path = require('node:path');
const { spawn } = require('node:child_process');

// GUI launches on macOS may omit the Go and Delve directories from PATH.
// Preserve explicitly configured tools and leave the extension host untouched.
function toolEnvironment() {
    const env = {...process.env};
    if (process.platform === 'darwin') {
        const dirs = [env.PATH, '/opt/homebrew/bin', '/usr/local/bin', '/usr/local/go/bin'];
        if (env.HOME) dirs.push(path.join(env.HOME,'go','bin'));
        env.PATH = dirs.filter(Boolean).join(path.delimiter);
    }
    return env;
}

// Small stdio client. The Go server is also usable by other LSP clients.
function connect(exe, publish, output) {
    const env = toolEnvironment();
    if (vscode.workspace.getConfiguration('gofa').get('lint') === true) env.GOFA_LINT = '1';
    const child = spawn(exe, ['lsp'], { env, stdio: ['pipe', 'pipe', 'pipe'] });
    const pending = new Map();
    let buffer = Buffer.alloc(0), next = 0, closed = false;
    const close = error => {
        if (closed) return;
        closed = true;
        output.appendLine(error.message);
        for (const p of pending.values()) p.reject(error);
        pending.clear();
    };
    child.on('error', close);
    child.stdin.on('error', close);
    child.on('exit', code => close(new Error('gofa lsp exited: ' + code)));
    child.stderr.on('data', data => output.append(data.toString()));
    child.stdout.on('data', data => {
        buffer = Buffer.concat([buffer, data]);
        for (;;) {
            const n = buffer.indexOf('\r\n\r\n');
            if (n < 0) return;
            const match = /Content-Length:\s*(\d+)/i.exec(buffer.subarray(0,n).toString());
            if (!match) { close(new Error('Invalid LSP frame')); child.kill(); return; }
            const end = n + 4 + Number(match[1]);
            if (buffer.length < end) return;
            const msg = JSON.parse(buffer.subarray(n + 4, end).toString());
            buffer = buffer.subarray(end);
            if (msg.method === 'textDocument/publishDiagnostics') publish(msg.params);
            const p = pending.get(msg.id);
            if (!p) continue;
            pending.delete(msg.id);
            if (msg.error?.code === -32800) p.reject(new vscode.CancellationError());
            else if (msg.error) p.reject(new Error(msg.error.message));
            else p.resolve(msg.result);
        }
    });
    function send(method, params, id) {
        if (closed) return;
        const body = JSON.stringify({jsonrpc:'2.0',method,params,id});
        child.stdin.write('Content-Length: ' + Buffer.byteLength(body) + '\r\n\r\n' + body);
    }
    function request(method,params,token) {
        let listener;
        return new Promise((resolve,reject) => {
            if (closed) return reject(new Error('Gofa server unavailable'));
            if (token?.isCancellationRequested) return reject(new vscode.CancellationError());
            const id = ++next;
            pending.set(id,{resolve,reject});
            send(method,params,id);
            listener = token?.onCancellationRequested(()=>send('$/cancelRequest',{id}));
        }).finally(()=>listener?.dispose());
    }
    return {send,request,dispose() {
        if (closed) return;
        send('shutdown',{},++next);
        send('exit',{});
        child.stdin.end();
        setTimeout(() => { if (!closed) child.kill(); },1500).unref();
    }};
}

const range = r => new vscode.Range(r.start.line,r.start.character,r.end.line,r.end.character);
const wireRange = r => ({start:{line:r.start.line,character:r.start.character},end:{line:r.end.line,character:r.end.character}});
const location = l => new vscode.Location(vscode.Uri.parse(l.uri),range(l.range));
const document = d => ({uri:d.uri.toString(), version:d.version});
const selector = {language:'gofa',scheme:'file'};
const accepts = d => d.languageId === 'gofa' && d.uri.scheme === 'file';

async function start(context) {
    const exe = vscode.workspace.getConfiguration('gofa').get('compilerPath');
    if (exe !== 'gofa' && !path.isAbsolute(exe)) throw new Error('Use an absolute gofa.compilerPath or gofa on PATH');
    const diagnostics = vscode.languages.createDiagnosticCollection('gofa');
    const output = vscode.window.createOutputChannel('Gofa');
    if (vscode.debug?.registerDebugAdapterDescriptorFactory && vscode.DebugAdapterExecutable) {
        context.subscriptions.push(
            vscode.debug.registerDebugConfigurationProvider('gofa', {
                resolveDebugConfiguration(folder, config) {
                    if (!config.type && !config.request && !config.name) {
                        const file = vscode.window.activeTextEditor?.document?.uri?.fsPath;
                        const test = file?.endsWith('_test.gofa');
                        const program = test ? file : folder?.uri?.fsPath || '${workspaceFolder}';
                        config = {type:'gofa', request:'launch', name:test ? 'Debug Gofa Tests' : 'Debug Gofa', program};
                        if (test) config.mode = 'test';
                    }
                    if (!config.program) config.program = folder?.uri?.fsPath || '${workspaceFolder}';
                    return config;
                }
            }),
            vscode.debug.registerDebugAdapterDescriptorFactory('gofa', {
                createDebugAdapterDescriptor() {
                    return new vscode.DebugAdapterExecutable(exe, ['dap'], {env:toolEnvironment()});
                },
                dispose() {}
            })
        );
    }
    const client = connect(exe, ({uri,version,diagnostics:items}) => {
        const doc = vscode.workspace.textDocuments.find(d => d.uri.toString() === uri);
        if (version !== undefined && (!doc || doc.version !== version)) return;
        if (version === undefined && doc) return;
        diagnostics.set(doc?.uri || vscode.Uri.parse(uri),items.map(item => {
            const {Error,Warning,Information,Hint} = vscode.DiagnosticSeverity;
            const severity = [Error,Error,Warning,Information,Hint][item.severity] ?? Error;
            const d = new vscode.Diagnostic(range(item.range),item.message,severity);
            d.source = 'gofa'; d.code = item.code;
            return d;
        }));
    },output);
    context.subscriptions.push(client,output,diagnostics);
    await client.request('initialize',{processId:process.pid,capabilities:{}});
    client.send('initialized',{});
    const timers = new Map();
    const watchers = new Map(), changes = new Map();
    let refreshTimer, generation = 0, disposed = false;
    function changed(uri,type) {
        changes.set(uri.toString(), {uri:uri.toString(),type});
        clearTimeout(refreshTimer);
        refreshTimer = setTimeout(() => {
            for (const d of timers.keys()) flush(d);
            client.send('workspace/didChangeWatchedFiles',{changes:[...changes.values()]});
            changes.clear();
            refreshRoots();
        }, 120);
    }
    async function refreshRoots() {
        const id = ++generation;
        try {
            const roots = await client.request('gofa/watchRoots',{});
            if (disposed || id !== generation) return;
            for (const [root, watcher] of watchers) {
                if (!roots.includes(root)) { watcher.dispose(); watchers.delete(root); }
            }
            for (const root of roots) {
                if (watchers.has(root)) continue;
                const pattern = new vscode.RelativePattern(root,'**/{*.go,*.gofa,go.mod,go.sum,go.work,go.work.sum,modules.txt,gofa-modules.json}');
                const watcher = vscode.workspace.createFileSystemWatcher(pattern);
                watcher.onDidCreate(uri=>changed(uri,1));
                watcher.onDidChange(uri=>changed(uri,2));
                watcher.onDidDelete(uri=>changed(uri,3));
                watchers.set(root, watcher);
            }
        } catch (error) { if (!disposed) output.appendLine(error.message); }
    }
    function open(d) {
        if (accepts(d)) client.send('textDocument/didOpen',{textDocument:{...document(d),languageId:'gofa',text:d.getText()}});
    }
    function flush(d) {
        if (!timers.has(d)) return;
        clearTimeout(timers.get(d)); timers.delete(d);
        client.send('textDocument/didChange',{textDocument:document(d),contentChanges:[{text:d.getText()}]});
    }
    function call(method,d,position,extra={},token) {
        if (['definition','references','prepareRename','rename'].includes(method)) {
            for (const pending of timers.keys()) flush(pending);
        } else flush(d);
        return client.request('textDocument/'+method,{textDocument:document(d),position,...extra},token);
    }
    const w = vscode.workspace, l = vscode.languages;
    async function launch(debug, resource, pattern) {
        const uri = typeof resource === 'string' ? vscode.Uri.parse(resource) : resource || vscode.window.activeTextEditor?.document.uri;
        if (!uri || uri.scheme !== 'file' || !uri.fsPath.endsWith('.gofa') || !w.isTrusted) return;
        const doc = w.textDocuments.find(d=>d.uri.toString()===uri.toString());
        if (doc?.isDirty && !await doc.save()) return;
        const dir = path.dirname(uri.fsPath);
        const tests = uri.fsPath.endsWith('_test.gofa');
        const name = tests ? 'Gofa Tests' : 'Gofa';
        // Match the compiler's treatment of directories containing independent scripts.
        const standalone = !tests && await client.request('gofa/isStandalone',{textDocument:{uri:uri.toString()}});
        if (typeof pattern !== 'string') pattern = undefined;
        const folder = w.getWorkspaceFolder(uri);
        if (debug) {
            const config = {name,type:'gofa',request:'launch',program:standalone ? uri.fsPath : dir,cwd:dir,mode:tests?'test':'debug'};
            if (tests && pattern) config.testRun=pattern;
            return vscode.debug.startDebugging(folder,config);
        }
        const args = tests ? ['test','--no-cache'] : ['run'];
        if (tests && pattern) args.push('-run',pattern);
        args.push(standalone ? uri.fsPath : '.');
        const execution = new vscode.ProcessExecution(exe,args,{cwd:dir,env:toolEnvironment()});
        const task = new vscode.Task({type:'gofa',file:uri.fsPath,pattern},folder || vscode.TaskScope.Workspace,name,'Gofa',execution);
        return vscode.tasks.executeTask(task);
    }
    w.textDocuments.forEach(open);
    await refreshRoots();
    context.subscriptions.push(
        {dispose(){for(const t of timers.values()) clearTimeout(t);timers.clear();}},
        {dispose(){
            disposed = true;
            clearTimeout(refreshTimer);
            for (const watcher of watchers.values()) watcher.dispose();
            watchers.clear();
        }},
        w.onDidOpenTextDocument(d=>{if (accepts(d)) {open(d);refreshRoots();}}),
        w.onDidChangeTextDocument(({document:d}) => {
            if (!accepts(d)) return;
            clearTimeout(timers.get(d));
            timers.set(d,setTimeout(()=>flush(d),250));
        }),
        w.onDidSaveTextDocument(d => {
            if (!accepts(d)) return;
            flush(d);
            if (w.getConfiguration('gofa',d.uri).get('checkOnSave')) client.send('textDocument/didSave',{textDocument:document(d)});
        }),
        w.onDidCloseTextDocument(d => {
            if (!accepts(d)) return;
            clearTimeout(timers.get(d)); timers.delete(d);
            diagnostics.delete(d.uri);
            client.send('textDocument/didClose',{textDocument:document(d)});
            refreshRoots();
        }),
        vscode.commands.registerCommand('gofa.run',(uri,pattern)=>launch(false,uri,pattern)),
        vscode.commands.registerCommand('gofa.debug',(uri,pattern)=>launch(true,uri,pattern)),
        l.registerCodeLensProvider(selector,{async provideCodeLenses(d,token){
            const version=d.version;
            const items=await call('codeLens',d,undefined,{},token);
            return version===d.version ? items.map(i=>new vscode.CodeLens(range(i.range),i.command)) : [];
        }}),
        l.registerCompletionItemProvider(selector,{async provideCompletionItems(d,p,token){
            return (await call('completion',d,p,{},token)).map(i=>{
                const entry = new vscode.CompletionItem(i.label,({3:1,6:5,14:13})[i.kind]);
                entry.detail=i.detail;return entry;
            });
        }},'.'),
        l.registerDefinitionProvider(selector,{async provideDefinition(d,p){
            const v=await call('definition',d,p);return v?location(v):undefined;
        }}),
        l.registerHoverProvider(selector,{async provideHover(d,p,token){
            const h=await call('hover',d,p,{},token);
            if (h) return new vscode.Hover(new vscode.MarkdownString().appendCodeblock(h.contents.value,'gofa'),range(h.range));
        }}),
        l.registerReferenceProvider(selector,{async provideReferences(d,p,ctx,token){
            return (await call('references',d,p,{context:ctx},token)||[]).map(location);
        }}),
        l.registerDocumentSymbolProvider(selector,{async provideDocumentSymbols(d){
            return (await call('documentSymbol',d)).map(i=>new vscode.SymbolInformation(i.name,i.kind-1,'',location(i.location)));
        }}),
        l.registerWorkspaceSymbolProvider({async provideWorkspaceSymbols(query){
            return (await client.request('workspace/symbol',{query})).map(i=>new vscode.SymbolInformation(i.name,i.kind-1,'',location(i.location)));
        }}),
        l.registerRenameProvider(selector,{
            async prepareRename(d,p){const r=await call('prepareRename',d,p);return r?range(r):undefined;},
            async provideRenameEdits(d,p,newName){
                const versions=new Map(w.textDocuments.filter(accepts).map(doc=>[doc,doc.version]));
                const edits=await call('rename',d,p,{newName});
                for (const [doc,version] of versions) {
                    if (doc.isClosed || doc.version!==version) throw new Error('Gofa documents changed during rename. Please retry.');
                }
                if (w.textDocuments.some(doc => accepts(doc) && !versions.has(doc))) {
                    throw new Error('Gofa documents changed during rename. Please retry.');
                }
                if (!edits) return;
                const result=new vscode.WorkspaceEdit();
                for(const [u,changes] of Object.entries(edits.changes)){
                    for(const c of changes) result.replace(vscode.Uri.parse(u),range(c.range),c.newText);
                }
                return result;
            }
        }),
        l.registerDocumentFormattingEditProvider(selector,{async provideDocumentFormattingEdits(d){
            const version=d.version;
            const changes=await call('formatting',d);
            return version===d.version?changes.map(e=>vscode.TextEdit.replace(range(e.range),e.newText)):[];
        }}),
        l.registerCodeActionsProvider(selector,{async provideCodeActions(d,r,context,token){
            const version=d.version;
            const diagnostics=(context.diagnostics||[]).filter(item=>item.source==='gofa').map(item=>({code:item.code,message:item.message,range:wireRange(item.range)}));
            const actions=await call('codeAction',d,r.start,{range:wireRange(r),context:{diagnostics}},token);
            if (d.isClosed || version!==d.version) return [];
            return (actions||[]).map(item=>{
                const action=new vscode.CodeAction(item.title,vscode.CodeActionKind.QuickFix);
                if (item.edit?.changes) {
                    action.edit=new vscode.WorkspaceEdit();
                    for (const [u,edits] of Object.entries(item.edit.changes))
                        for (const e of edits) action.edit.replace(vscode.Uri.parse(u),range(e.range),e.newText);
                }
                return action;
            });
        }})
    );
}
function activate(context) {
    const run = () => start(context).catch(e=>vscode.window.showErrorMessage('Gofa: '+e.message));
    if (vscode.workspace.isTrusted) return run();
    vscode.window.showWarningMessage('Gofa: 当前工作区处于受限模式，语言服务未启动。请信任此工作区以启用补全、跳转和诊断。', '管理工作区信任').then(choice => {
        if (choice) return vscode.commands.executeCommand('workbench.trust.manage');
    });
    context.subscriptions.push(vscode.workspace.onDidGrantWorkspaceTrust(run));
}
module.exports={activate};
