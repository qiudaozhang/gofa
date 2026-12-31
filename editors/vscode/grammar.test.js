// Run with vscode-textmate and vscode-oniguruma on Node's module path.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const tm = require('vscode-textmate');
const onig = require('vscode-oniguruma');

async function test() {
  await onig.loadWASM(fs.readFileSync(require.resolve('vscode-oniguruma/release/onig.wasm')));
  const registry = new tm.Registry({
    onigLib: Promise.resolve(onig),
    loadGrammar: async () => require('./grammar.json')
  });
  const grammar = await registry.loadGrammar('source.gofa');
  function scopes(line, marker, state = tm.INITIAL) {
    const index = line.indexOf(marker);
    return grammar.tokenizeLine(line, state).tokens.find(
      t => t.startIndex <= index && index < t.endIndex
    ).scopes;
  }

  assert.equal(scopes('n := 1', ':=').at(-1), 'keyword.operator.gofa');
  for (const literal of ['\\"}\\"', '"}"', '`}`', "'}'", '/* } */ 1']) {
    const line = '"${if ok { ' + literal + ' } else { 0 } + value} tail"';
    assert.ok(scopes(line, 'value').includes('meta.interpolation.gofa'), line);
    assert.equal(scopes(line, 'tail').at(-1), 'string.quoted.double.gofa');
  }
  for (const quote of ['"', "'"]) {
    const state = grammar.tokenizeLine(quote + 'unfinished', tm.INITIAL).ruleStack;
    assert.equal(scopes('fn 示例() {}', '示例', state).at(-1), 'entity.name.function.gofa');
  }
  const multi = grammar.tokenizeLine('"""first', tm.INITIAL).ruleStack;
  assert.equal(scopes('next"""', 'next', multi).at(-1), 'string.quoted.triple.gofa');
}

test().catch(error => { console.error(error); process.exitCode = 1; });
