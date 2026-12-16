import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { stripTypeScriptTypes } from 'node:module';
import vm from 'node:vm';
import { test } from 'node:test';
import { createStore } from 'zustand/vanilla';
import { CancellablePromise } from '../../node_modules/@wailsio/runtime/dist/cancellable.js';

// Exercise production store actions with the same cancellation primitive used
// by the desktop transport; do not make requests or load a real WebView.
function harness(desktopCall, localStorage) {
  const source = readFileSync(new URL('../../src/app/state/stores/updateStore.ts', import.meta.url), 'utf8')
    .replace(/^import .*;\n/gm, '').replace(/^export /gm, '');
  const listeners = new Set();
  const timers = new Map();
  const store = vm.runInNewContext(stripTypeScriptTypes(source) + '\n({ useUpdateStore, useUpdateSchedule })', {
    create(initializer) {
      const store = createStore(initializer);
      return Object.assign(selector => selector(store.getState()), store);
    },
    desktopCall, errorText: String, localStorage,
    subscribeUpdateProgress(fn) { listeners.add(fn); return () => listeners.delete(fn); },
    useEffect(fn) { fn(); }, window: { setTimeout(fn, ms) { timers.set(fn, ms); } },
    Date,
  });
  return { get: store.useUpdateStore.getState, listeners, timers, schedule: store.useUpdateSchedule };
}

function preferences() {
  const saved = new Map();
  return { getItem: k => saved.get(k), setItem: (k, v) => saved.set(k, v) };
}

test('download cancellation releases listener and never enables installation', async () => {
  const request = CancellablePromise.withResolvers();
  let cancelled = 0;
  request.oncancelled = () => cancelled++;
  const { get, listeners } = harness(method => {
    if (method === 'CheckForUpdate') return { version: '2.0.0', packages: [{ name: 'package' }], ready: '' };
    assert.equal(method, 'DownloadUpdate');
    return request.promise;
  }, preferences());
  get().initialize('1.0.0', 'fixture/repo');
  await get().check();
  const pending = get().download();
  assert.equal(listeners.size, 1);
  get().cancel();
  await pending;
  assert.equal(get().error, 'UPDATE_CANCELLED');
  assert.equal(get().info.ready, '');
  assert.equal(get().busy, '');
  assert.equal(cancelled, 1);
  assert.equal(listeners.size, 0);
});

test('daily checks respect failed attempts, disabled checks and missing configuration', async () => {
  const storage = preferences();
  const calls = [];
  const check = async (_, cached) => { calls.push(cached); throw Error('offline'); };
  const first = harness(check, storage);
  first.get().initialize('1.0.0', 'fixture/repo');
  first.schedule();
  assert.deepEqual([...first.timers.values()], [0]);
  await first.get().check();
  assert.equal(first.get().checked, 0);
  const restart = harness(check, storage);
  restart.get().initialize('1.0.0', 'fixture/repo');
  restart.schedule();
  assert.ok([...restart.timers.values()][0] > 86300000);
  restart.get().save({ auto: false });
  for (const repo of ['', 'fixture/repo']) {
    const disabled = harness(check, storage);
    disabled.get().initialize('1.0.0', repo);
    disabled.schedule();
    assert.equal(disabled.timers.size, 0);
  }
  assert.deepEqual(calls, [false]);
});

test('installation keeps verified packages for busy sessions but clears invalid ones', async () => {
  const name = 'WingSH-2.0.0-macos-arm64.dmg';
  const calls = [];
  const { get } = harness(async (method, asset) => {
    if (method === 'CheckForUpdate') return { version: '2.0.0', packages: [{ name }], ready: name };
    calls.push([method, asset]);
    throw calls.length === 1 ? 'UPDATE_ACTIVE' : 'UPDATE_INVALID';
  }, preferences());
  get().initialize('1.0.0', 'fixture/repo');
  await get().check();
  await get().install();
  assert.equal(get().info.ready, name);
  await get().install();
  assert.equal(get().info.ready, '');
  assert.equal(get().info.damaged, true);
  await get().install();
  assert.deepEqual(calls, [['InstallUpdate', name], ['InstallUpdate', name]]);
});
