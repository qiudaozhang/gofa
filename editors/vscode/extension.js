const vscode = require('vscode');
const path = require('node:path');
const { spawn } = require('node:child_process');

// Small stdio client. The Go server is also usable by other LSP clients.
function connect(exe, publish, output) {
    const child = spawn(exe, ['lsp'], { stdio: ['pipe', 'pipe', 'pipe'] });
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
            if (msg.error) p.reject(new Error(msg.error.message));
            else p.resolve(msg.result);
        }
    });
    function send(method, params, id) {
        if (closed) return;
        const body = JSON.stringify({jsonrpc:'2.0',method,params,id});
        child.stdin.write('Content-Length: ' + Buffer.byteLength(body) + '\r\n\r\n' + body);
    }
    function request(method,params) {
        return new Promise((resolve,reject) => {
            if (closed) return reject(new Error('Gofa server unavailable'));
            const id = ++next;
            pending.set(id,{resolve,reject});
            send(method,params,id);
        });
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
const location = l => new vscode.Location(vscode.Uri.parse(l.uri),range(l.range));
const document = d => ({uri:d.uri.toString(), version:d.version});
const selector = {language:'gofa',scheme:'file'};
const accepts = d => d.languageId === 'gofa' && d.uri.scheme === 'file';

async function start(context) {
    const exe = vscode.workspace.getConfiguration('gofa').get('compilerPath');
    if (exe !== 'gofa' && !path.isAbsolute(exe)) throw new Error('Use an absolute gofa.compilerPath or gofa on PATH');
    const diagnostics = vscode.languages.createDiagnosticCollection('gofa');
    const output = vscode.window.createOutputChannel('Gofa');
    const client = connect(exe, ({uri,version,diagnostics:items}) => {
        const doc = vscode.workspace.textDocuments.find(d => d.uri.toString() === uri);
        if (!doc || doc.version !== version) return;
        diagnostics.set(doc.uri,items.map(item => {
            const d = new vscode.Diagnostic(range(item.range),item.message,vscode.DiagnosticSeverity.Error);
            d.source = 'gofa'; d.code = item.code;
            return d;
        }));
    },output);
    context.subscriptions.push(client,output,diagnostics);
    await client.request('initialize',{processId:process.pid,capabilities:{}});
    client.send('initialized',{});
    const timers = new Map();
    function open(d) {
        if (accepts(d)) client.send('textDocument/didOpen',{textDocument:{...document(d),languageId:'gofa',text:d.getText()}});
    }
    function flush(d) {
        if (!timers.has(d)) return;
        clearTimeout(timers.get(d)); timers.delete(d);
        client.send('textDocument/didChange',{textDocument:document(d),contentChanges:[{text:d.getText()}]});
    }
    function call(method,d,position,extra={}) {
        flush(d);
        return client.request('textDocument/'+method,{textDocument:document(d),position,...extra});
    }
    const w = vscode.workspace, l = vscode.languages;
    w.textDocuments.forEach(open);
    context.subscriptions.push(
        {dispose(){for(const t of timers.values()) clearTimeout(t);timers.clear();}},
        w.onDidOpenTextDocument(open),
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
        }),
        l.registerCompletionItemProvider(selector,{async provideCompletionItems(d,p){
            return (await call('completion',d,p)).map(i=>{
                const entry = new vscode.CompletionItem(i.label,({3:1,6:5,14:13})[i.kind]);
                entry.detail=i.detail;return entry;
            });
        }},'.'),
        l.registerDefinitionProvider(selector,{async provideDefinition(d,p){
            const v=await call('definition',d,p);return v?location(v):undefined;
        }}),
        l.registerHoverProvider(selector,{async provideHover(d,p){
            const h=await call('hover',d,p);
            if (h) return new vscode.Hover(new vscode.MarkdownString().appendCodeblock(h.contents.value,'gofa'),range(h.range));
        }}),
        l.registerReferenceProvider(selector,{async provideReferences(d,p,ctx){
            return (await call('references',d,p,{context:ctx})||[]).map(location);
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
                const edits=await call('rename',d,p,{newName});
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
        }})
    );
}
function activate(context) {
    const run = () => start(context).catch(e=>vscode.window.showErrorMessage('Gofa: '+e.message));
    if (vscode.workspace.isTrusted) return run();
    context.subscriptions.push(vscode.workspace.onDidGrantWorkspaceTrust(run));
}
module.exports={activate};
