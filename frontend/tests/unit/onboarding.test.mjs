import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { stripTypeScriptTypes } from 'node:module';
import vm from 'node:vm';
import { test } from 'node:test';
import { createStore } from 'zustand/vanilla';

function harness(desktopCall) {
  const source = readFileSync(new URL('../../src/features/onboarding/onboardingStore.ts', import.meta.url), 'utf8').replace(/^import .*;\n/gm, '').replace(/^export /gm, '');
  return vm.runInNewContext(stripTypeScriptTypes(source) + '\nuseOnboardingStore', { create: factory => createStore(factory), desktopCall, errorText: e => e.message });
}
const status = { version: '1.0.2', seen: false, first_use: true, automatic: true };

test('startup is deduplicated and only unseen release builds auto-present', async () => {
  for (const patch of [{}, { seen: true }, { automatic: false }, { first_use: false }]) {
    let calls = 0;
    const store = harness(async method => { assert.equal(method, 'GetOnboardingStatus'); calls++; return { ...status, ...patch }; });
    await Promise.all([store.getState().initialize(), store.getState().initialize()]);
    await store.getState().initialize();
    assert.equal(calls, 1);
    assert.equal(store.getState().request?.kind, patch.seen || patch.automatic === false ? undefined : patch.first_use === false ? 'release' : 'intro');
  }
});

test('seen records are written only when presented, once despite repeated effects', async () => {
  let marks = 0, release;
  const store = harness(async (method, version) => {
    if (method === 'GetOnboardingStatus') return status;
    assert.equal(method, 'MarkOnboardingSeen'); assert.equal(version, status.version); marks++;
    await new Promise(resolve => { release = resolve; });
  });
  await store.getState().initialize();
  assert.equal(marks, 0);
  const first = store.getState().markPresented();
  await store.getState().markPresented();
  assert.equal(marks, 1);
  release(); await first;
  store.getState().close();
  store.getState().open('intro');
  await store.getState().markPresented();
  assert.equal(marks, 1);
  assert.equal(store.getState().status.seen, true);
});

test('manual tour shown before a slow status response does not trigger a second automatic tour', async () => {
  let deliver, marks = 0;
  const store = harness(async method => {
    if (method === 'GetOnboardingStatus') return await new Promise(resolve => { deliver = resolve; });
    marks++;
  });
  const pending = store.getState().initialize();
  store.getState().open('intro');
  await store.getState().markPresented();
  store.getState().close();
  deliver(status); await pending;
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(store.getState().request, null);
  assert.equal(store.getState().status.seen, true);
  assert.equal(marks, 1);
});

test('persistence/read failures stay visible and do not fabricate a seen record', async () => {
  const write = harness(async method => { if (method === 'GetOnboardingStatus') return status; throw Error('read only'); });
  await write.getState().initialize(); await write.getState().markPresented();
  assert.equal(write.getState().status.seen, false);
  assert.equal(write.getState().persistenceError, 'read only');
  write.getState().close();
  assert.equal(write.getState().request, null);
  const read = harness(async () => { throw Error('corrupted preferences'); });
  await read.getState().initialize();
  assert.equal(read.getState().error, 'corrupted preferences');
  assert.equal(read.getState().request, null);
  read.getState().open('intro');
  assert.equal(read.getState().request.kind, 'intro');
});
