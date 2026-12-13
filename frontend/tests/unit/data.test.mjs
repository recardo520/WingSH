import assert from 'node:assert/strict';
import { test } from 'node:test';
import { OutputBuffer, safeCutForward, safeCutBackward, buildChunkOffsets } from '../../src/features/output/outputBuffer.ts';
import { formatBytes, formatSpeed, formatModTime } from '../../src/shared/lib/format.ts';
import { useCoreDataStore } from '../../src/app/state/stores/coreDataStore.ts';

test('output retains identical Unicode text across arbitrary stream boundaries', () => {
  const text = ('stdout 中文 😀 e\u0301\tend\n' + 'x'.repeat(2100) + '\n').repeat(8);
  for (const size of [1, 7, 31, 2048]) {
    const buffer = new OutputBuffer(100_000);
    for (let i = 0; i < text.length; i += size) buffer.append(text.slice(i, i + size));
    assert.equal(buffer.getFullText(), text);
    assert.equal(buffer.truncated, false);
    assert.equal(buffer.totalChars, text.length);
  }
});

test('bounded output remains a valid suffix while old coordinates expire', () => {
  const buffer = new OutputBuffer(40);
  buffer.append('first line\n');
  const firstID = buffer.firstLineId;
  const text = 'first line\n' + '中文😀\n'.repeat(25);
  buffer.append(text.slice(11));
  assert.ok(buffer.totalChars <= 40);
  assert.ok(text.endsWith(buffer.getFullText()));
  assert.ok(buffer.getFullText().isWellFormed());
  assert.equal(buffer.truncated, true);
  assert.equal(buffer.sliceRange(firstID, 0, firstID, 1), null);
});

test('Unicode cuts and wrapping never divide a surrogate pair', () => {
  assert.equal(safeCutForward('a😀b', 2), 3);
  assert.equal(safeCutBackward('a😀b', 2), 1);
  const text = 'x'.repeat(2047) + '😀' + 'y'.repeat(2200);
  const offsets = buildChunkOffsets(text);
  assert.ok(offsets && offsets.length > 1);
  for (const at of offsets) assert.ok(text.slice(0, at).isWellFormed());
});

test('shared formatting preserves binary units and invalid-value feedback', () => {
  assert.equal(formatBytes(1024), '1.00 KiB');
  assert.equal(formatBytes(2 * 1024 ** 3), '2.00 GiB');
  assert.equal(formatBytes(NaN), '—');
  assert.equal(formatBytes(-1), '—');
  assert.equal(formatSpeed(0), '');
  assert.equal(formatSpeed(1024), '1.00 KiB/s');
  assert.equal(formatModTime('invalid'), '—');
});

test('partial terminal pages preserve known sessions; complete lists remove stale entries', () => {
  const store = useCoreDataStore;
  const snapshot = { hosts: [{ id: 'host-a', name: 'A' }], connections: [], workspaces: [], jobs: [], pending_approvals: [] };
  const terminal = (id, day) => ({ id, host_id: 'host-a', created_at: `2026-12-0${day}T00:00:00Z` });
  store.getState().applyRefreshSuccess(snapshot, { items: [terminal('one', 1)], complete: true });
  const first = store.getState();
  store.getState().applyRefreshSuccess(structuredClone(snapshot), { items: [terminal('two', 2)], complete: false });
  assert.deepEqual(store.getState().terminals.map(t => t.id), ['one', 'two']);
  assert.equal(store.getState().terminalsComplete, false);
  assert.equal(store.getState().snapshot, first.snapshot);
  assert.equal(store.getState().hostMap, first.hostMap);
  store.getState().applyRefreshFailure('offline');
  assert.equal(store.getState().terminals.length, 2);
  store.getState().applyRefreshSuccess(snapshot, null);
  assert.equal(store.getState().terminals.length, 2);
  store.getState().applyRefreshSuccess(snapshot, { items: [terminal('two', 2)], complete: true });
  assert.deepEqual(store.getState().terminals.map(t => t.id), ['two']);
  assert.equal(store.getState().terminalsComplete, true);
});

test('SSH quick paste keeps option values separate from the destination', async () => {
  const { parseSSHCommand } = await import('../../src/features/hosts/parseSSHCommand.ts');
  assert.deepEqual(parseSSHCommand('ssh -o StrictHostKeyChecking=yes -p 2222 -i "key file" user@db.internal'), {
    user: 'user', address: 'db.internal', port: '2222', privateKeyPath: 'key file', jump: undefined,
  });
  assert.equal(parseSSHCommand(''), null);
  assert.equal(parseSSHCommand('ssh -J jump.internal -- user@db.internal').address, 'db.internal');
});

test('SSH quick paste distinguishes IPv6 addresses from explicit ports', async () => {
  const { parseSSHCommand } = await import('../../src/features/hosts/parseSSHCommand.ts');
  for (const [input, address, port, user] of [
    ['2001:db8::1', '2001:db8::1', undefined, undefined],
    ['2001:db8::1234', '2001:db8::1234', undefined, undefined],
    ['ssh ops@2001:db8::1', '2001:db8::1', undefined, 'ops'],
    ['ssh -p 2200 ops@fe80::1%eth0', 'fe80::1%eth0', '2200', 'ops'],
    ['[2001:db8::1]', '2001:db8::1', undefined, undefined],
    ['[2001:db8::1]:2222', '2001:db8::1', '2222', undefined],
    ['ssh://ops@[2001:db8::1]:2222/path', '2001:db8::1', '2222', 'ops'],
    ['ssh -p 2200 ops@[2001:db8::1]:2222', '2001:db8::1', '2200', 'ops'],
    ['db.internal:2222', 'db.internal', '2222', undefined],
    ['ops@192.0.2.1:2222', '192.0.2.1', '2222', 'ops'],
  ]) {
    const parsed = parseSSHCommand(input);
    assert.equal(parsed.address, address, input);
    assert.equal(parsed.port, port, input);
    assert.equal(parsed.user, user, input);
  }
});

test('terminal refresh failures stay separate from a successful snapshot and mark old data stale', () => {
  const store = useCoreDataStore;
  const snapshot = { hosts: [{ id: 'host-a', name: 'A' }], connections: [], workspaces: [], jobs: [], pending_approvals: [] };
  const terminal = { id: 'terminal-a', host_id: 'host-a', input_owner: 'ai' };
  store.getState().applyRefreshSuccess(snapshot, { items: [terminal], complete: true });

  store.getState().applyRefreshSuccess(structuredClone(snapshot), null, 'terminal service offline');
  const stale = store.getState();
  assert.equal(stale.snapshotError, '');
  assert.equal(stale.coreOnline, true);
  assert.equal(stale.terminalListError, 'terminal service offline');
  assert.equal(stale.terminalsComplete, false);
  assert.deepEqual(stale.terminals, [terminal]);

  store.getState().applyRefreshSuccess(snapshot, { items: [terminal], complete: true }, '');
  const fresh = store.getState();
  assert.equal(fresh.terminalListError, '');
  assert.equal(fresh.terminalsComplete, true);
  assert.deepEqual(fresh.terminals, [terminal]);
});

test('selected snapshot clears omitted optional fields only in its own domain', async () => {
  const { adaptSnapshot, adaptSFTPTransfer, adaptPrivacyDashboard } = await import('../../src/api/adapters.ts');
  const previous = adaptSnapshot({ hosts: [], workspaces: [], connections: [], trust: [], jobs: [], deleted_hosts: [],
    approval_grants: [], pending_approvals: [], pending_terminal_requests: [{ id: 'keep' }], pending_connect_requests: [{ id: 'clear' }],
    authentication: [{ questions: null, echo: null }], sleep_held: false });
  assert.deepEqual(previous.authentication[0], { questions: [], echo: [] });
  const next = adaptSnapshot({ hosts: null, jobs: null, connections: [], trust: [], authentication: null, sleep_held: false },
    { previous, domains: { connections: true } });
  assert.equal(next.pending_connect_requests, undefined);
  assert.equal(next.authentication, undefined);
  assert.equal(next.pending_terminal_requests, previous.pending_terminal_requests);
  assert.equal(next.hosts, previous.hosts);
  assert.throws(() => adaptSnapshot({ jobs: null }, { previous, domains: { jobs: true } }), /jobs must be an array/);
  const state = useCoreDataStore.getState();
  state.applyRefreshSuccess(previous, { items: [{ id: 'keep' }], complete: true });
  state.applyRefreshSuccess(next, undefined);
  assert.equal(useCoreDataStore.getState().terminalsComplete, true);
  assert.equal(useCoreDataStore.getState().terminals[0].id, 'keep');
  assert.deepEqual(adaptPrivacyDashboard({ categories: null }).categories, []);
  const transfer = { direction: 'upload', scope: 'file', state: 'running', failed_entries: null };
  assert.equal(adaptSFTPTransfer(transfer).failed_entries, undefined);
  assert.throws(() => adaptSFTPTransfer({ ...transfer, state: 'unknown' }), /unknown state/);
});
