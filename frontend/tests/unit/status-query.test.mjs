import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { stripTypeScriptTypes } from 'node:module';
import vm from 'node:vm';
import { test } from 'node:test';
import { CancellablePromise, CancelError } from '../../node_modules/@wailsio/runtime/dist/cancellable.js';

const tick = () => new Promise(resolve => setImmediate(resolve));

// Run the production adapter/effect with controlled bindings and lifecycle
// hooks. Requests use Wails' actual promise implementation and cancellation.
function loadFunction(relative, name, globals) {
  const source = readFileSync(new URL(relative, import.meta.url), 'utf8')
    .replace(/^import[\s\S]*?;\r?\n/gm, '')
    .replace(/export (?=function)/g, '');
  return vm.runInNewContext(stripTypeScriptTypes(source) + `\n${name};`, {
    Promise, Map, JSON, ...globals,
  });
}

test('transport preserves Wails cancellation while normalizing business errors', async () => {
  const raw = CancellablePromise.withResolvers();
  let cancelled = 0;
  raw.oncancelled = () => { cancelled++; };
  const call = loadFunction('../../src/api/transport.ts', 'desktopCall', { Call: { ByName: () => raw.promise } });
  const request = call('Pulse', { connection_id: 'one' });
  const completed = Promise.resolve(request).catch(error => error);
  assert.equal(typeof request.cancel, 'function');
  await request.cancel();
  assert.equal(cancelled, 1, 'the wrapper discarded cancellation');
  assert.ok(await completed instanceof CancelError);

  const failure = { code: 'DENIED', message: 'permission changed' };
  const failing = loadFunction('../../src/api/transport.ts', 'desktopCall', {
    Call: { ByName: () => CancellablePromise.reject({ cause: failure }) },
  });
  await assert.rejects(Promise.resolve(failing('Pulse', {})), error => error === failure);
});

function statusHarness() {
  const states = [];
  const requests = [];
  const listeners = new Set();
  const timers = new Map();
  let nextTimer = 0, cursor = 0, cleanup;
  const document = {
    hidden: false,
    addEventListener: (_name, listener) => listeners.add(listener),
    removeEventListener: (_name, listener) => listeners.delete(listener),
  };
  const hook = loadFunction('../../src/features/inspect/useStatusQuery.ts', 'useStatusQuery', {
    useState(initial) {
      const index = cursor++;
      if (!(index in states)) states[index] = initial;
      return [states[index], value => { states[index] = typeof value === 'function' ? value(states[index]) : value; }];
    },
    useEffect(effect) { cleanup?.(); cleanup = effect(); },
    desktopCall(method, ...args) {
      const pending = CancellablePromise.withResolvers();
      const request = { ...pending, method, args, cancelled: 0 };
      pending.oncancelled = () => { request.cancelled++; };
      requests.push(request);
      return pending.promise;
    },
    errorText: error => error.message,
    document,
    setTimeout: (callback, delay) => { const id = ++nextTimer; timers.set(id, { callback, delay }); return id; },
    clearTimeout: id => timers.delete(id),
  });
  return {
    states, requests, timers,
    render(connection) { cursor = 0; return hook('Pulse', [{ connection_id: connection }], true, true); },
    cleanup() { cleanup?.(); cleanup = undefined; },
    visibility(hidden) { document.hidden = hidden; for (const listener of listeners) listener(); },
  };
}

test('status query cleanup cancels backend work and discards late results', async () => {
  const harness = statusHarness();
  harness.render('one');
  assert.equal(harness.requests.length, 1);
  harness.cleanup();
  assert.equal(harness.requests[0].cancelled, 1);
  harness.requests[0].resolve({ state: 'ok', host_id: 'old' });
  await tick();
  assert.equal(harness.states[0], null);
  assert.equal(harness.timers.size, 0);
});

test('changing the target cancels the old query without overwriting the new target', async () => {
  const harness = statusHarness();
  harness.render('old');
  harness.render('new');
  assert.equal(harness.requests[0].cancelled, 1);
  assert.equal(harness.requests.length, 2);
  harness.requests[1].resolve({ state: 'ok', host_id: 'new' });
  await tick();
  harness.requests[0].resolve({ state: 'ok', host_id: 'old' });
  await tick();
  assert.equal(harness.states[0].data.host_id, 'new');
  assert.match(harness.states[0].key, /new/);
  harness.cleanup();
});

test('hiding cancels sampling; showing starts a fresh query without a cancellation error', async () => {
  const harness = statusHarness();
  harness.render('one');
  harness.visibility(true);
  assert.equal(harness.requests[0].cancelled, 1);
  await tick();
  assert.equal(harness.states[2], '');
  assert.equal(harness.timers.size, 0);
  harness.visibility(false);
  assert.equal(harness.requests.length, 2);
  harness.requests[1].resolve({ state: 'ok', host_id: 'one' });
  await tick();
  assert.equal(harness.states[0].data.host_id, 'one');
  assert.equal([...harness.timers.values()][0].delay, 10_000);
  harness.cleanup();
});

test('a sampling error remains visible until a scheduled retry succeeds', async () => {
  const harness = statusHarness();
  harness.render('one');
  harness.requests[0].reject(new Error('permission changed'));
  await tick();
  assert.equal(harness.states[2], 'permission changed');
  assert.equal(harness.timers.size, 1);
  const [retry] = harness.timers.values();
  assert.equal(retry.delay, 10_000);
  retry.callback();
  assert.equal(harness.requests.length, 2);
  assert.equal(harness.states[2], 'permission changed');
  assert.equal(harness.timers.size, 0, 'no concurrent polling during a pending request');
  harness.requests[1].resolve({ state: 'ok', host_id: 'one' });
  await tick();
  assert.equal(harness.states[2], '');
  assert.equal(harness.states[0].data.host_id, 'one');
  assert.equal(harness.timers.size, 1);
  harness.cleanup();
  assert.equal(harness.timers.size, 0);
});

test('unmount cancels a core read, discards its queued successor and releases all subscriptions', async () => {
  const { createRefreshCoordinator } = await import('../../src/app/state/refreshCoordinator.ts');
  const listeners = new Set(), requests = [];
  let cleanup, writes = 0;
  const hook = loadFunction('../../src/app/state/useCoreRefresh.ts', 'useCoreRefresh', {
    AbortController, createRefreshCoordinator,
    useRef: current => ({ current }), useCallback: fn => fn,
    useEffect: effect => { cleanup = effect(); },
    window: {
      addEventListener: (_, fn) => listeners.add(fn), removeEventListener: (_, fn) => listeners.delete(fn),
    },
    document: {
      addEventListener: (_, fn) => listeners.add(fn), removeEventListener: (_, fn) => listeners.delete(fn),
    },
    subscribeCoreChanges: (fn, checkpoint) => {
      listeners.add(fn); listeners.add(checkpoint);
      return () => { listeners.delete(fn); listeners.delete(checkpoint); };
    },
    useCoreDataStore: { getState: () => ({ markLoaded: () => writes++, applyRefreshFailure: () => writes++, applyRefreshSuccess: () => writes++ }) },
    useFeedbackStore: { getState: () => ({ clearTimers() {} }) },
    desktopCall(method) {
      const pending = CancellablePromise.withResolvers();
      const request = { ...pending, method, cancellations: 0 };
      pending.oncancelled = () => request.cancellations++;
      requests.push(request);
      return pending.promise;
    },
    fetchAllTerminals: async () => ({ complete: true, items: [] }),
  });
  for (let i = 0; i < 100; i++) {
    const actions = hook();
    await tick();
    assert.equal(listeners.size, 4);
    const queued = actions.refresh();
    cleanup();
    assert.equal(await queued, null);
    assert.equal(listeners.size, 0);
    assert.equal(requests.length, i + 1);
    assert.equal(requests[i].cancellations, 1);
  }
  assert.equal(writes, 0);
});

test('checkpoint repairs failed reads and incomplete terminals without polling a healthy view', async () => {
  const { createRefreshCoordinator } = await import('../../src/app/state/refreshCoordinator.ts');
  const calls = [];
  let checkpoint, visible, online, cleanup;
  const state = {
    coreOnline: false, terminalsComplete: false, snapshot: null,
    applyRefreshFailure() { this.coreOnline = false; },
    applyRefreshSuccess(snapshot, update) {
      this.snapshot = snapshot;
      this.coreOnline = true;
      this.terminalsComplete = update.complete;
    },
    applyTerminalRefreshResult() {}, applyProgress() {}, markLoaded() {},
  };
  const document = { hidden: false, addEventListener: (_, fn) => { visible = fn; }, removeEventListener() {} };
  const hook = loadFunction('../../src/app/state/useCoreRefresh.ts', 'useCoreRefresh', {
    AbortController, createRefreshCoordinator, document,
    window: { addEventListener: (_, fn) => { online = fn; }, removeEventListener() {} },
    useRef: current => ({ current }), useCallback: fn => fn,
    useEffect: effect => { cleanup = effect(); },
    subscribeCoreChanges: (_, fn) => { checkpoint = fn; return () => {}; },
    useCoreDataStore: { getState: () => state },
    useFeedbackStore: { getState: () => ({ setNotificationNotice() {}, clearTimers() {} }) },
    adaptSnapshot: value => value, reconcileTerminals: page => page, errorText: String,
    desktopCall: async (method, domains) => {
      calls.push(domains ? `${method}:${Object.keys(domains)}` : method);
      if (calls.length === 1) throw new Error('offline');
      return { snapshot: {} };
    },
    fetchAllTerminals: async () => ({ items: [], complete: calls.length >= 3 }),
  });
  hook();
  await tick();
  assert.equal(state.coreOnline, false);
  checkpoint(0);
  await tick();
  assert.equal(state.coreOnline, true);
  assert.equal(state.terminalsComplete, false);
  checkpoint(0);
  await tick();
  assert.equal(state.terminalsComplete, true);
  checkpoint(0);
  await tick();
  document.hidden = true;
  visible();
  checkpoint(1);
  await tick();
  assert.deepEqual(calls, ['Snapshot', 'Snapshot', 'SnapshotDomains:terminals']);
  document.hidden = false;
  visible();
  await tick();
  checkpoint(1);
  await tick();
  assert.deepEqual(calls.slice(3), ['Snapshot'], 'already repaired on return to foreground');
  online();
  await tick();
  assert.deepEqual(calls.slice(3), ['Snapshot', 'Snapshot']);
  cleanup();
});
