import assert from 'node:assert/strict';
import { test } from 'node:test';
import { parseSync } from 'vite';
import postcss from 'postcss';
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

function walk(node, visit) {
  if (!node || typeof node !== 'object') return;
  if (node.type) visit(node);
  for (const value of Object.values(node)) walk(value, visit);
}

function checkBoundary(file, target) {
  const [owner, area] = file.split('/');
  const [dest, sub] = target.split('/');
  const reason = file + ' -> ' + target;
  if (owner === 'shared' || owner === 'api') assert.equal(dest, owner, reason);
  if (owner === 'shared') {
    if (area === 'ui') assert.notEqual(sub, 'patterns', reason);
    if (area === 'theme') assert.equal(sub, 'theme', reason);
  }
  if (owner === 'app' && area === 'state') {
    assert.ok(!['features', 'shell'].includes(dest), reason);
  }
  if (owner === 'features') assert.notEqual(dest, 'shell', reason);
  if (['features', 'shell'].includes(owner) && dest === 'app') {
    assert.equal(sub, 'state', reason);
  }
  if (dest === 'features' && (owner !== 'features' || area !== sub)) {
    assert.equal(target, 'features/' + sub + '/index.ts', 'Use public feature entry: ' + reason);
  }
}

function relative(file) {
  return path.relative(root, file).split(path.sep).join('/');
}

test('layers, feature entry points and runtime imports stay acyclic', () => {
  const graph = new Map();
  for (const file of sources(root)) {
    const name = relative(file);
    const parsed = parseSync(file, readFileSync(file, 'utf8'));
    assert.deepEqual(parsed.errors, [], name);
    const edges = [];
    const imports = [];
    walk(parsed.program, node => {
      if (node.type === 'ImportExpression') {
        if (typeof node.source.value === 'string') imports.push([node.source.value, false]);
      } else if (node.source && ['ImportDeclaration', 'ExportNamedDeclaration', 'ExportAllDeclaration'].includes(node.type)) {
        const types = node.importKind === 'type' || node.exportKind === 'type' ||
          (node.specifiers?.length && node.specifiers.every(s => s.importKind === 'type' || s.exportKind === 'type'));
        imports.push([node.source.value, types]);
        if (name.startsWith('shell/')) {
          for (const item of node.specifiers ?? []) {
            assert.notEqual(item.imported?.name, 'desktopCall', 'Use a feature action in ' + name);
          }
        }
      }
    });
    for (const [specifier, typeOnly] of imports) {
      if (specifier === '@wailsio/runtime') {
        assert.ok(['api/transport.ts', 'api/events.ts'].includes(name), file);
      }
      if (!specifier.startsWith('.')) continue;
      const base = path.resolve(path.dirname(file), specifier);
      const target = [base + '.ts', base + '.tsx', base + '.css', path.join(base, 'index.ts'), path.join(base, 'index.tsx'), base].find(p => { try { return statSync(p).isFile(); } catch { return false; } });
      assert.ok(target, `Unresolved import ${specifier} in ${file}`);
      checkBoundary(name, relative(target));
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
    const name = relative(file);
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

const radiusProperty = /^border(?:-(?:top|bottom)-(?:left|right)|-(?:start|end)-(?:start|end))?-radius$/i;

test('JSX uses shared fields, tables and control variants', () => {
  const internal = /(?:^|\s)(?:btn|link-btn|tb-icon|native-input|mac-switch-input|search-input|field|seg|toolbar|inline-actions|data-table)(?:\s|$)/;
  for (const file of sources(root)) {
    const name = relative(file);
    if (!name.endsWith('.tsx') || name.startsWith('shared/')) continue;
    const source = readFileSync(file, 'utf8');
    walk(parseSync(file, source).program, element => {
      if (element.type !== 'JSXOpeningElement') return;
      const tag = element.name.name;
      const where = name + ':' + source.slice(0, element.start).split('\n').length;
      assert.ok(!['button', 'input', 'textarea', 'select', 'table'].includes(tag), 'Use a shared control in ' + where);
      for (const attr of element.attributes) {
        if (['Button', 'LinkButton', 'IconButton', 'ButtonBase'].includes(tag)) {
          assert.notEqual(attr.name?.name, 'aria-busy', 'Use loading for action buttons in ' + where);
        }
        if (tag === 'Input' && attr.name?.name === 'type') {
          assert.ok(!['radio', 'checkbox', 'search'].includes(attr.value?.value), 'Use the dedicated control in ' + where);
        }
        if (attr.name?.name === 'className') {
          walk(attr.value, node => {
            if (node.type === 'Literal' && typeof node.value === 'string') assert.doesNotMatch(node.value, internal, where);
            if (node.type === 'TemplateElement') assert.doesNotMatch(node.value.raw, internal, where);
          });
        }
        if (attr.name?.name === 'style') {
          walk(attr.value, node => {
            if (node.type !== 'Property') return;
            const key = node.key.name ?? node.key.value;
            const cssKey = String(key).replace(/[A-Z]/g, c => '-' + c.toLowerCase());
            if (radiusProperty.test(cssKey)) {
              assert.doesNotMatch(String(node.value.value), /^\d+(?:\.\d+)?$|[\d.]+px\b/i, where);
            } else if (/^(fontSize|fontWeight|gap|columnGap|rowGap)$/.test(key)) {
              assert.doesNotMatch(String(node.value.value), /^\d+(?:\.\d+)?(?:px)?$/, where);
            }
          });
        }
      }
    });
  }
});

test('layout and features consume tokens without restyling shared control states', () => {
  for (const file of readdirSync(root, { recursive: true })) {
    if (!file.endsWith('.css')) continue;
    const name = file.split(path.sep).join('/');
    const css = postcss.parse(readFileSync(path.join(root, file), 'utf8'), { from: file });
    css.walkAtRules('import', rule => {
      const match = rule.params.match(/^["']([^"']+)["']/);
      if (match) checkBoundary(name, path.posix.join(path.posix.dirname(name), match[1]));
    });
    if (name === 'shared/styles/tokens.css') continue;
    css.walkDecls(decl => {
      const { prop, value } = decl;
      const where = name + ':' + decl.source.start.line + ' ' + prop;
      assert.doesNotMatch(prop, /^--(?:space-|control(?:-|$)|text-|weight-|motion-|r-)/, where);
      if (radiusProperty.test(prop) || /^(?:(?:row-|column-)?gap|font-size|transition(?:-duration)?)$/.test(prop)) {
        assert.doesNotMatch(value, /[\d.]+(?:px|ms|s)\b/i, where);
      }
      if (prop === 'font') assert.doesNotMatch(value, /(?:^|\s)\d+(?:\.\d+)?px\b/, where);
      if (prop === 'font-weight') assert.doesNotMatch(value, /^\d+$/, where);
      if (!/^(features|shell)\//.test(name)) return;
      const selector = decl.parent.selector ?? '';
      if (/\.(btn|tb-icon|link-btn|native-input|search-input)(?![\w-])/.test(selector.replace(/:has\([^)]*\)/g, ''))) {
        assert.doesNotMatch(prop, /^(?:color|background.*|border.*|box-shadow|opacity|font.*|transition)$/, where);
      }
    });
  }
});
