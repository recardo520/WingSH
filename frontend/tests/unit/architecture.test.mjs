import assert from 'node:assert/strict';
import { test } from 'node:test';
import { readdirSync, readFileSync, statSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const root = fileURLToPath(new URL('../../src/', import.meta.url));
function sources(dir) {
  return readdirSync(dir, { withFileTypes: true }).flatMap(entry => {
    const file = path.join(dir, entry.name);
    return entry.isDirectory() ? sources(file) : /\.(ts|tsx)$/.test(file) ? [file] : [];
  });
}

test('shared/API layers stay independent of application and feature owners', () => {
  const graph = new Map();
  for (const file of sources(root)) {
    const text = readFileSync(file, 'utf8');
    const owner = path.relative(root, file).split(path.sep)[0];
    const edges = [];
    const imports = text.matchAll(/^\s*(import|export)\s+(?:(type)\s+)?(?:(\{[\s\S]*?\}|[\w$]+(?:\s*,\s*\{[\s\S]*?\})?|\*(?:\s+as\s+[\w$]+)?)\s+from\s*)?["']([^"']+)["']/gm);
    for (const match of imports) {
      const specifier = match[4];
      const typeOnly = match[2] || (match[3]?.startsWith("{") && match[3].slice(1, -1).split(",").filter(s => s.trim()).every(s => s.trim().startsWith("type ")));
      if (specifier === '@wailsio/runtime') {
        assert.ok(['api/transport.ts', 'api/events.ts'].includes(path.relative(root, file)), file);
      }
      if (!specifier.startsWith('.')) continue;
      const base = path.resolve(path.dirname(file), specifier);
      const target = [base + '.ts', base + '.tsx', base + '.css', path.join(base, 'index.ts'), base].find(p => { try { return statSync(p).isFile(); } catch { return false; } });
      assert.ok(target, `Unresolved import ${specifier} in ${file}`);
      const targetOwner = path.relative(root, target).split(path.sep)[0];
      if (owner === 'shared') assert.equal(targetOwner, 'shared', `${file} imports ${target}`);
      if (owner === 'api') assert.equal(targetOwner, 'api', `${file} imports ${target}`);
      if (!typeOnly && /\.(ts|tsx)$/.test(target)) edges.push(target);
    }
    graph.set(file, edges);
  }
  const active = new Set(), done = new Set();
  function visit(file, trail) {
    assert.ok(!active.has(file), `Runtime dependency cycle: ${[...trail, file].map(p => path.relative(root, p)).join(' -> ')}`);
    if (done.has(file)) return;
    active.add(file);
    for (const edge of graph.get(file) ?? []) visit(edge, [...trail, file]);
    active.delete(file); done.add(file);
  }
  for (const file of graph.keys()) visit(file, []);
});

test('Wails service name remains stable', () => {
  assert.match(readFileSync(path.join(root, 'api/transport.ts'), 'utf8'), /wingsh\/internal\/desktop\.Service\.\$\{method\}/);
});

test('only the typed transport can dispatch desktop operations', () => {
  for (const file of sources(root)) {
    const name = path.relative(root, file);
    const source = readFileSync(file, 'utf8');
    if (name !== 'api/transport.ts') {
      assert.doesNotMatch(source, /\bas\s+DesktopMethods\[|\bCall\s*\.|wingsh\/internal\/desktop\.Service\.|\bcall\s*(?:<|\()/, name);
    }
    if (!['api/transport.ts', 'api/events.ts'].includes(name)) {
      assert.doesNotMatch(source, /@wailsio\/runtime|window\.(?:wails|_wails)/, name);
    }
    assert.doesNotMatch(source, /\buseCoreDataStore\.setState\s*\(/, name);
    if (name !== 'app/state/useCoreRefresh.ts') {
      assert.doesNotMatch(source, /desktopCall\(\s*['"]Snapshot(?:Domains)?['"]|\bsubscribeCoreChanges\(\s*\w+\s*=>/, name);
    }
  }
  const contract = readFileSync(path.join(root, 'api/desktopContract.ts'), 'utf8');
  assert.doesNotMatch(contract, /\b(?:ServiceStartup|ServiceShutdown|HandleWindowFilesDropped):/);
  for (const [method, key] of [['TerminalWrite', 'data'], ['SaveHost', 'policy'], ['SaveWorkspace', 'host_ids'], ['FileCreate', 'idempotency_key']]) {
    assert.match(contract, new RegExp(`${method}: \\{ args: \\[arg0: Input<[^>]*"${key}"`));
  }
});
