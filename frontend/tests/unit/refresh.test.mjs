import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createRefreshCoordinator } from '../../src/app/state/refreshCoordinator.ts';

function pending() {
  let resolve, reject;
  const promise = new Promise((res, rej) => { resolve = res; reject = rej; });
  return { promise, resolve, reject };
}
const tick = () => new Promise(resolve => setImmediate(resolve));

test('ordinary concurrent refreshes wait for the same snapshot', async () => {
  const read = pending();
  let calls = 0;
  const coordinator = createRefreshCoordinator(() => { calls++; return read.promise; });
  const first = coordinator.refresh();
  const second = coordinator.refresh();
  assert.equal(first, second);
  await tick();
  assert.equal(calls, 1);
  read.resolve({ version: 1 });
  assert.deepEqual(await second, { version: 1 });
});

test('mutation refreshes coalesce into a read started after the current read', async () => {
  const reads = [pending(), pending(), pending()];
  let calls = 0;
  const coordinator = createRefreshCoordinator(() => reads[calls++].promise);
  const old = coordinator.refresh();
  await tick();
  const afterMutation = coordinator.refresh(true);
  assert.equal(afterMutation, coordinator.refresh(true));
  let settled = false;
  void afterMutation.then(() => { settled = true; });
  reads[0].resolve({ version: 1 });
  await old;
  await tick();
  assert.equal(calls, 2);
  assert.equal(settled, false, 'mutation caller received a pre-mutation snapshot');
  const afterAnotherMutation = coordinator.refresh(true);
  reads[1].resolve({ version: 2 });
  assert.deepEqual(await afterMutation, { version: 2 });
  await tick();
  assert.equal(calls, 3);
  reads[2].resolve({ version: 3 });
  assert.deepEqual(await afterAnotherMutation, { version: 3 });
});

test('a failed refresh settles its callers and leaves later explicit reads usable', async () => {
  const reads = [pending(), pending(), pending()];
  let calls = 0;
  const coordinator = createRefreshCoordinator(() => reads[calls++].promise);
  const old = coordinator.refresh();
  const failure = assert.rejects(old, /offline/);
  const fresh = coordinator.refresh(true);
  reads[0].reject(new Error('offline'));
  await failure;
  await tick();
  reads[1].resolve(null);
  assert.equal(await fresh, null);
  await tick();
  assert.equal(calls, 2, 'failure silently retried a read');
  const later = coordinator.refresh();
  reads[2].resolve({ version: 3 });
  assert.deepEqual(await later, { version: 3 });
});

test('queued domains merge, later progress wins, authoritative reads supersede deltas', async () => {
  const gate = pending();
  const batches = [];
  const reader = createRefreshCoordinator(async batch => {
    batches.push(batch);
    if (batches.length === 1) await gate.promise;
  });
  const first = reader.refresh();
  const joined = reader.refresh(true, { domains: { hosts: true }, progress: { a: 1 } });
  assert.equal(joined, reader.refresh(true, { domains: { privacy: true }, progress: { a: 2, b: 3 } }));
  gate.resolve();
  await Promise.all([first, joined]);
  assert.deepEqual(batches, [undefined, { domains: { hosts: true, privacy: true }, progress: { a: 2, b: 3 } }]);
  const partial = reader.refresh(true, { domains: { jobs: true } });
  reader.refresh(true, { domains: { hosts: true } });
  const full = reader.refresh(true);
  reader.refresh(true, { domains: { terminals: true } });
  await Promise.all([partial, full]);
  assert.equal(batches.length, 4);
  assert.equal(batches.at(-1), undefined);
});
