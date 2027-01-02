// Isolated Wails fixture: exercises frontend workflows end-to-end.
const assert = require('node:assert/strict');
const path = require('node:path');
const fs = require('node:fs');
const { spawn } = require('node:child_process');
const { chromium } = require(process.env.WINGSH_PLAYWRIGHT_MODULE || 'playwright');
const root = path.resolve(__dirname, '../../..');
const output = path.join(root, '.cache/workflow-ui');
fs.mkdirSync(output, { recursive: true });

const runtime = `
const hosts = [
  { id: 'h1', name: '确认策略主机', address: '192.0.2.21', port: 22, user: 'ops', policy: 'confirm', production: false, allow_ai_auto_connect: false, credential_status: 'saved', credential_kind: 'password', fingerprint: 'SHA256:existing-h1' },
];
const connections = [{ id: 'c1', host_id: 'h1', state: 'ready', created_at: '2026-11-29T01:00:00Z' }];
const terminals = [
  { id: 't1', number: 5, ai_access: 'default', attach_policy: 'confirm', host_id: 'h1', connection_id: 'c1', state: 'ready', input_owner: 'human', control_mode: 'human', write_epoch: 1, ai_authorized: false, ai_read_paused: false, created_by_ai: false, read_allowed: true, created_at: '2026-11-29T01:00:00Z' },
];
const jobs = [
  {
    job_id: 'job_unk1', host_id: 'h1', connection_id: 'c1', caller: 'codex', name: '远端失联未知任务',
    state: 'unknown', mode: 'exec', created_at: '2026-11-29T00:50:00Z', updated_at: '2026-11-29T00:51:00Z',
    execution_digest: 'dig_unk1', idempotency_key: 'idem_unk1', remote_exit_code: null, cancel_delivered: false, resolved_manually: false,
    target_address: '192.0.2.21', target_port: 22, remote_user: 'ops'
  },
  {
    job_id: 'job_ok1', host_id: 'h1', connection_id: 'c1', caller: 'codex', name: '检查服务日志',
    state: 'succeeded', mode: 'exec', created_at: '2026-11-29T01:01:00Z', updated_at: '2026-11-29T01:01:05Z',
    execution_digest: 'dig_ok1', idempotency_key: 'idem_ok1', remote_exit_code: 0, cancel_delivered: false,
    target_address: '192.0.2.21', target_port: 22, remote_user: 'ops'
  }
];
const pendingRequests = [
  {
    request_id: 'creq_1', host_id: 'h1', caller: 'codex', method: 'jobs.start',
    idempotency_key: 'idem_req1', state: 'pending',
    created_at: '2026-11-29T01:02:00Z', expires_at: new Date(Date.now() + 90000).toISOString()
  }
];
const pendingTerminalRequests = [
  {
    request_id: 'treq_1', terminal_id: 't1', terminal_number: 5, host_id: 'h1',
    caller: 'codex', session_id: 'codex-ops', requested_mode: 'control', state: 'pending',
    created_at: '2026-11-29T01:02:05Z', expires_at: new Date(Date.now() + 90000).toISOString()
  }
];
const connectionTests = [];
const mappings = [
  { alias: 'sx-person-aaaaaaaaaaab', category: 'pii', origin_engine: 'model', hit_count: 2, restore_count: 0, restricted: false, host_ids: ['h1'], hosts: ['确认策略主机'], hosts_truncated: false, last_seen_at: '2026-11-29T01:02:00Z' },
  { alias: 'sx-sec-aaaaaaaaaaac', category: 'secret', origin_engine: 'rule', hit_count: 1, restore_count: 0, restricted: true, hosts: ['确认策略主机'], hosts_truncated: false, last_seen_at: '2026-11-29T01:02:00Z', context: { before: 'API_KEY=', after: '', host_id: 'h1', channel: 'job_output', source_id: 'job_ok1' } },
];

const f = { calls: [], listeners: [], testSeq: 0, hosts, terminals, jobs, pendingRequests, pendingTerminalRequests, connectionTests, connections, mappings };
window.workflowFixture = f;
Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: async () => {}, readText: async () => 'pasted' } });
f.emit = () => f.listeners.slice().forEach(fn => fn());

export const Events = { On: (_, fn) => { f.listeners.push(fn); return () => { f.listeners = f.listeners.filter(x => x !== fn); }; } };
export const Call = { ByName: async (full, ...args) => {
  const method = full.split('.').at(-1);
  f.calls.push({ method, args });

  if (method === 'SetLanguage') {
    if (f.holdLanguage === args[0]) {
      f.holdLanguage = null;
      await new Promise((resolve, reject) => { f.releaseLanguage = resolve; f.rejectHeldLanguage = reject; });
    }
    if (f.rejectLanguage) throw Error('Fixture native language sync failed');
    f.nativeLanguage = args[0];
    return;
  }
  if (method === 'ReportStart') return {id:'r_i18n',mode:'rules',text:'fixture report',next_after:0,has_more:false,truncated:false,redacted:true};
  if (method === 'ReportClose') return;
  if (method === 'SaveReport') throw {code:'QUOTA_EXCEEDED',message:'排障包超过保存上限'};
  if (method === 'Snapshot') {
    return {
      snapshot: {
        hosts: structuredClone(hosts),
        workspaces: structuredClone(f.workspaces || []),
        connections: structuredClone(connections),
        jobs: structuredClone(jobs),
        pending_approvals: [],
        pending_connect_requests: structuredClone(pendingRequests),
        pending_terminal_requests: structuredClone(pendingTerminalRequests),
        connection_tests: structuredClone(connectionTests),
        approval_grants: [],
        trust: [],
        authentication: [],
        deleted_hosts: [],
        privacy: { mode: 'rules', scope: 'all', revision: 3, active_entities: mappings.length, process_id: 'p1', stats_generation: 1, mapping_epoch: 1 },
        sleep_held: false,
      },
      notification_notice: '',
    };
  }
  if (method === 'Terminals') return { items: structuredClone(terminals) };
  if (method === 'ListAgentKeys') return [
    {comment:'开发公钥',fingerprint:'SHA256:development'},
    {comment:'生产公钥',fingerprint:'SHA256:production'}
  ];
  if (method === 'Pulse') return { state: 'ok', text: JSON.stringify({ data: { cpu: { usage_percent: 8.5 } } }) };
  if (method === 'TerminalRead') {
    if (args[0].format !== 'screen') return new Promise(() => {});
    const targetTerm = terminals.find(t => t.id === args[0].id) || terminals[0];
    return { terminal: structuredClone(targetTerm), screen: { columns: 100, rows: 30, lines: ['ops@confirm:~$ '], ansi: 'ops@confirm:~$ ', applied_through_seq: 1, screen_epoch: 1, cursor_x: 15, cursor_y: 0 } };
  }
  if (method === 'TerminalResize') return;
  if (method === 'RespondTerminalRequest') {
    const [id, decision] = args;
    const req = pendingTerminalRequests.find(r => r.request_id === id);
    const t = terminals.find(x => x.id === req.terminal_id);
    if (decision === 'read_only') {
      req.state = 'approved_read';
      t.read_allowed = true;
      f.emit();
      return { request: structuredClone(req), terminal: structuredClone(t), granted_mode: 'read_only' };
    }
    if (decision === 'allow') {
      req.state = 'approved';
      Object.assign(t, { control_mode: 'ai_active', input_owner: 'ai', ai_authorized: true, read_allowed: true, ai_read_paused: false, bound_caller: req.caller, bound_session: req.session_id, attach_policy: 'busy', write_epoch: (t.write_epoch || 1) + 1 });
      f.emit();
      return { request: structuredClone(req), terminal: structuredClone(t), granted_mode: 'control' };
    }
    req.state = 'rejected';
    f.emit();
    return { request: structuredClone(req), error: {code:'PERMISSION_DENIED',message:'用户拒绝本次终端申请'} };
  }
  if (method === 'TerminalSetAIAccess') {
    const [id, access] = args;
    const t = terminals.find(x => x.id === id);
    t.ai_access = access;
    if (access === 'locked') {
      Object.assign(t, { control_mode: 'human', input_owner: 'human', ai_authorized: false, read_allowed: false, ai_read_paused: false, bound_caller: '', bound_session: '', attach_policy: 'locked', write_epoch: (t.write_epoch || 1) + 1 });
    } else if (access === 'open') {
      t.attach_policy = 'auto';
    } else {
      t.attach_policy = hosts[0].policy === 'auto' ? 'auto' : 'confirm';
    }
    f.emit();
    return structuredClone(t);
  }
  if (method === 'TerminalHumanTakeover') {
    const [id, shield] = args;
    const t = terminals.find(x => x.id === id);
    Object.assign(t, { control_mode: 'human_assisting', input_owner: 'human', ai_read_paused: shield, ai_history_protected: shield, attach_policy: 'busy', write_epoch: (t.write_epoch || 1) + 1 });
    f.emit();
    return structuredClone(t);
  }
  if (method === 'TerminalResumeAI') {
    const [id] = args;
    const t = terminals.find(x => x.id === id);
    Object.assign(t, { control_mode: 'ai_active', input_owner: 'ai', ai_read_paused: false, attach_policy: 'busy', write_epoch: (t.write_epoch || 1) + 1 });
    f.emit();
    return structuredClone(t);
  }
  if (method === 'TerminalRevokeAI') {
    const [id] = args;
    const t = terminals.find(x => x.id === id);
    Object.assign(t, { control_mode: 'human', input_owner: 'human', ai_authorized: false, ai_read_paused: false, read_allowed: false, ai_access: 'locked', attach_policy: 'locked', bound_caller: '', bound_session: '', write_epoch: (t.write_epoch || 1) + 1 });
    f.emit();
    return structuredClone(t);
  }
  if (method === 'RespondConnectRequest') {
    const [id, decision] = args;
    const req = pendingRequests.find(r => r.request_id === id);
    req.state = decision === 'connect_and_enable' ? 'approved_auto' : decision === 'connect_once' ? 'approved_once' : 'rejected';
    if (decision === 'connect_and_enable') hosts[0].allow_ai_auto_connect = true;
    f.emit();
    return { request: structuredClone(req), connection: structuredClone(connections[0]) };
  }
  if (method === 'TestHostConnection') {
    const t = {
      id: 'ctest_' + (++f.testSeq), ok: false, stage: 'trust', state: 'awaiting_user_action',
      host_id: 'draft_1', fingerprint: 'SHA256:draft-fp-123', key_type: 'ssh-ed25519', changed: false,
      expires_at: new Date(Date.now() + 120000).toISOString(),
    };
    connectionTests.splice(0, connectionTests.length, t);
    f.emit();
    return structuredClone(t);
  }
  if (method === 'ContinueHostConnectionTest') {
    const [id, hostId, secret, fp] = args;
    const t = connectionTests.find(x => x.id === id);
    if (fp) {
      Object.assign(t, {
        stage: 'awaiting_user_action', state: 'awaiting_user_action',
        error: { code: 'AUTH_USER_ACTION_REQUIRED', message: '请提供测试连接凭据', details: { host_id: hostId, reason: 'missing' } },
        message: '请提供测试连接凭据',
      });
    } else if (secret) {
      Object.assign(t, { ok: true, stage: 'ready', state: 'ready', error: undefined, message: '' });
    }
    f.emit();
    return structuredClone(t);
  }
  if (method === 'CancelHostConnectionTest') {
    const index = connectionTests.findIndex(t => t.id === args[0]);
    if (index >= 0) connectionTests.splice(index, 1);
    f.emit();
    return;
  }
  if (method === 'SaveHost') {
    if (f.pauseSave) await new Promise(resolve => { f.finishSave = resolve; });
    const { password, ...input } = args[0];
    const index = hosts.findIndex(h => h.id === input.id);
    const saved = { ...(index < 0 ? {} : hosts[index]), ...input, ...input.ssh, id: input.id || 'h_new_1', fingerprint: '', credential_status: password ? 'session' : index < 0 ? 'none' : hosts[index].credential_status, credential_kind: input.ssh?.auth_method === 'private_key' ? 'passphrase' : 'password' };
    if (index < 0) hosts.push(saved);
    else hosts[index] = saved;
    f.emit();
    return structuredClone(saved);
  }
  if (method === 'StoreAuthenticationSecret') {
    if (args[2] && f.rememberError) throw Error(f.rememberError);
    const h = hosts.find(x => x.id === args[0]);
    if (h) h.credential_status = args[2] ? 'saved' : 'session';
    f.emit();
    return;
  }
  if (method === 'ForgetAuthenticationSecret') {
    hosts.find(h => h.id === args[0]).credential_status = 'none';
    f.emit();
    return;
  }
  if (method === 'Connect') {
    const connection = { id: 'c_retry_' + f.calls.filter(c => c.method === 'Connect').length, host_id: args[0], state: f.rejectNextCredentials ? 'awaiting_user_action' : 'ready', created_at: new Date().toISOString() };
    if (f.rejectNextCredentials) {
      f.rejectNextCredentials = false;
      connection.error = { code: 'AUTH_USER_ACTION_REQUIRED', message: '服务器拒绝了当前凭据', details: { host_id: args[0], reason: 'rejected' } };
    }
    connections.forEach(c => { c.state = 'closed'; });
    connections.push(connection);
    f.emit();
    return structuredClone(connection);
  }
  if (method === 'Jobs') {
    const q=args[0]||{};
    const workspace=f.workspaces?.find(w=>w.id===q.workspace_id);
    return {items:structuredClone(jobs.filter(j=>(!q.workspace_id||workspace?.host_ids.includes(j.host_id))&&(!q.host_id||j.host_id===q.host_id)&&(!q.state||j.state===q.state))),next_page_token:''};
  }
  if (method === 'PickSSHFile') return '/fixture/id_ed25519';
  if (method === 'InspectPrivateKeyFile') return { name:'id_ed25519', encrypted:false, key_type:'ssh-ed25519', fingerprint:'SHA256:rotated-fixture-key' };
  if (method === 'Details') {
    const j = jobs.find(x => x.job_id === args[0]) || jobs[0];
    return { job: structuredClone(j), script: 'echo ERR_TIMEOUT_42', execution: { cwd: '/tmp', interpreter: '/bin/sh', env: [], run_timeout_ms: 60000, }, delivered_through_seq: 2 };
  }
  if (method === 'Output') {
    return {
      events: [{ seq: 1, stream: 'stdout', text: 'line 1 ok\\nERR_TIMEOUT_42 happened\\n', decode_error: false }],
      first_available_seq: 1, last_seq: 1, next_after: 1, has_more: false, delivered_through_seq: 1,
      log: { state: 'complete', last_seq: 1, committed_seq: 1, saved_bytes: 34 }
    };
  }
  if (method === 'JobOutputSearch') {
    const [id, query] = args;
    return {
      matches: [{ seq: 1, stream: 'stdout', text: 'line 1 ok\\n' + query + ' happened' }],
      next_after: 1, has_more: false, coverage: 'retained_history',
      first_available_seq: 1, last_seq: 1,
      log: { state: 'complete', last_seq: 1, committed_seq: 1, saved_bytes: 34 }
    };
  }
  if (method === 'ResolveUnresolvedJob') {
    const [id, note] = args;
    const j = jobs.find(x => x.job_id === id);
    Object.assign(j, { resolved_manually: true, resolution_note: note, resolved_at: '2026-11-29T01:05:00Z' });
    f.emit();
    return structuredClone(j);
  }
  if (method === 'PrivacyStats') {
    return {
      stats_generation: 1, mapping_epoch: 1, dedup_scope: 'session', window: 'session', process_id: 'p1',
      generated_at: '2026-11-29T01:02:00Z', timezone: 'Asia/Shanghai', window_includes: '本次运行', retention_days: 90,
      protected_hosts: 1, total_hits: 3, rule_hits: 1, model_hits: 2, joint_hits: 0, model_only_hits: 2,
      custom_hits: 0, total_restored: 0, total_blocked: 0, previous_status: 'no_data', previous_hits: 0,
      health: { incomplete: false, status: 'ok', pending_rows: 0 }, mapper: { entries: 2, limit: 10000, bytes: 128, max_bytes: 4194304 },
      categories: [], series: [], hosts: [], channels: [], guard_events: [], live_oldest_seq: 0, live_latest_seq: 0, live_events: []
    };
  }
  if (method === 'PrivacyMappings') {
    const q=args[0]||{};
    const filtered=mappings.filter(m=>(!q.alias||m.alias===q.alias)&&(!q.host_id||m.host_ids?.includes(q.host_id))&&(!q.category||m.category===q.category));
    return { stats_generation: 1, mapping_epoch: 1, pagination: 'offset', process_id: 'p1', total: filtered.length, has_more: false, items: structuredClone(filtered.slice(q.offset,q.offset+q.limit)) };
  }
  if (method === 'AddPrivacyAllowFromAlias') {
    f.emit();
    return { mode: 'rules', scope: 'all', host_ids: [], redact_secrets: true, redact_network: true, redact_pii: true, hide_host_meta: false, custom_terms: [], allow_terms: [], model_score: 0.8, revision: 4 };
  }
  if (method === 'ConnectionSummaries') return [];
  if (method === 'OutputLogPolicy') return { retention_days: 30, max_bytes: 104857600, max_record_bytes: 1048576 };
  if (method === 'TerminalHistory') return { items: [], next_page_token: '' };
  if (method === 'FileBackupUsage') return {count: 0, used_bytes: 0, max_bytes: 2147483648};
 if (method === 'FileBackups') return {items:[],total:0};
  throw Error('Unexpected fixture RPC: ' + method);
}};
`;

const server = spawn(process.execPath, [path.join(root, 'frontend/node_modules/vite/bin/vite.js'), '--config', path.join(__dirname, '../fixtures/privacy-vite.config.mts'), '--port', '5199'], { cwd: root, stdio: ['ignore', 'pipe', 'pipe'] });
let serverFailure;
let serverReady = false;
let serverLog = '';
server.stdout.on('data', chunk => { serverLog += chunk; if (chunk.toString().includes('http://127.0.0.1:5199/')) serverReady = true; });
server.stderr.on('data', chunk => { serverLog += chunk; });
server.on('error', error => { serverFailure = error; });
server.on('exit', code => { serverFailure = new Error(`Fixture server exited: ${code}`); });
const delay = ms => new Promise(resolve => setTimeout(resolve, ms));

(async () => {
  let browser;
  try {
    for (let attempt = 0; !serverReady && attempt < 100; attempt++) {
      if (serverFailure) throw serverFailure;
      await delay(100);
    }
    assert.ok(serverReady, serverLog);
    browser = await chromium.launch({ headless: true, ...(process.env.WINGSH_CHROME ? { executablePath: process.env.WINGSH_CHROME } : {}) });
    const page = await browser.newPage({ locale: 'zh-CN', viewport: { width: 1280, height: 860 } });
    page.setDefaultTimeout(10000);
    const errors = [];
    page.on('pageerror', error => errors.push(error.message));
    await page.route('**/tests/fixtures/privacy-runtime.ts*', route => route.fulfill({ contentType: 'application/javascript', body: runtime }));
    await page.goto('http://127.0.0.1:5199');

    // 1. Pending AI connect request banner
    const banner = page.getByLabel('AI 按需连接请求');
    await banner.getByText('确认策略主机').waitFor();
    await page.screenshot({ path: path.join(output, '01-connect-request-banner.png') });
    await banner.getByRole('button', { name: '连接并开启按需连接', exact: true }).click();
    await page.waitForFunction(() => window.workflowFixture.calls.some(c => c.method === 'RespondConnectRequest' && c.args[0] === 'creq_1' && c.args[1] === 'connect_and_enable'));
    assert.equal(await page.evaluate(() => window.workflowFixture.hosts[0].allow_ai_auto_connect), true);

    // 2. AI-initiated Terminal Attach Banner, Read-Only Separation, Assist, and Revoke-Lock
    const termBanner = page.getByLabel('AI 终端接管请求');
    await termBanner.getByText('确认策略主机 终端 #5').waitFor();
    await termBanner.getByRole('button', { name: '查看终端', exact: true }).click();
    const session = page.locator('.host-session-wrap:not([hidden])');
    // Core-allocated persistent number #5 is rendered directly on the tab.
    await session.getByRole('tab', { name: /终端 #5/ }).waitFor();
    // Reading is implicit; control still requires one explicit approval.
    assert.equal(await termBanner.getByRole('button', { name:'仅允许读屏', exact:true }).count(), 0);
    assert.equal(await session.getByRole('button', { name:/AI 只读：/ }).count(), 0);
    await termBanner.getByRole('button', { name: '允许接管', exact: true }).click();
    await session.getByRole('button', { name: '我来处理', exact: true }).waitFor();
    await page.screenshot({ path: path.join(output, '02-terminal-ai-active.png') });
    await page.setViewportSize({width:760,height:780});
    const strip=session.locator('.terminal-keepalive:not([hidden]) .term-ai-strip');
    await strip.screenshot({path:path.join(output,'02-terminal-compact.png'),animations:'disabled'});
    assert.ok(await strip.evaluate(el=>el.scrollWidth<=el.clientWidth),'narrow terminal handoff overflows');
    assert.ok(await strip.getByRole('checkbox',{name:'接管时暂停 AI 读屏'}).isChecked());
    await page.setViewportSize({width:1280,height:860});
    // Takeover with default shield=true
    await session.getByRole('button', { name: '我来处理', exact: true }).click();
    await session.getByText('你正在操作 · AI 已暂停查看和输入',{exact:true}).waitFor();
    assert.equal(await session.getByRole('button',{name:'让 AI 继续',exact:true}).count(),1);
    await page.screenshot({ path: path.join(output, '03-terminal-human-assisting.png') });
    // Resume AI without re-copying lease
    await session.getByRole('button', { name: '让 AI 继续', exact: true }).first().click();
    await session.getByRole('button', { name: '我来处理', exact: true }).waitFor();
    // The inspector contains no independent read-consent switch.
    await page.getByRole('button', { name:'主机与会话检查器', exact:true }).click();
    assert.equal(await page.getByRole('switch', { name:'允许 AI 只读屏幕', exact:true }).count(), 0);
    await page.getByRole('button', { name:'主机与会话检查器', exact:true }).click();
    // Revoke AI control -> locks terminal so AI cannot immediately re-attach
    await session.getByRole('button', { name: '收回并锁定', exact: true }).click();
    const unlockBtn = session.getByRole('button', { name: '已禁止 · 允许', exact: true });
    await unlockBtn.waitFor();
    // Unlock restores policy-based attachment, without a separate "open AI" setting.
    await unlockBtn.click();
    await session.getByRole('button', { name:'禁止 AI', exact:true }).waitFor();
    assert.equal(await session.getByRole('button', { name:'开放给 AI', exact:true }).count(), 0);
    assert.deepEqual(
      await page.evaluate(() => window.workflowFixture.calls.filter(c => (c.method.startsWith('Terminal') || c.method === 'RespondTerminalRequest') && c.method !== 'TerminalRead' && c.method !== 'TerminalResize' && c.method !== 'Terminals').map(c => c.method)),
      ['RespondTerminalRequest', 'TerminalHumanTakeover', 'TerminalResumeAI', 'TerminalRevokeAI', 'TerminalSetAIAccess'],
    );

    // 3. Output History Search in Unified Task Center
    await session.getByRole('button', { name: /AI 任务/ }).click();
    const taskCenter = page.locator('[aria-label="任务与回放"]:not([hidden])');
    await taskCenter.getByRole('button', { name: '返回「确认策略主机」', exact: true }).waitFor();
    await taskCenter.getByText('检查服务日志').first().click();
    await taskCenter.getByRole('button', { name: '搜索历史输出', exact: true }).click();
    const searchRegion = taskCenter.getByRole('search', { name: '历史输出全文搜索' });
    await searchRegion.locator('input').fill('ERR_TIMEOUT_42');
    await searchRegion.getByRole('button', { name: '搜索', exact: true }).click();
    await searchRegion.getByText('已找到 1 处匹配').waitFor();
    await searchRegion.getByText(/范围：已保留历史输出/).waitFor();
    await page.screenshot({ path: path.join(output, '04-output-history-search.png') });

    // 4. Draft Connection Test & Auto-Connect Opt-In in HostFormSheet
    await page.getByRole('button', { name: '连接库', exact: true }).click();
    const library = page.locator('[aria-label="连接库"]');
    await library.getByRole('button', { name: '添加连接', exact: true }).click();
    await page.getByRole('button', { name: 'SSH 服务器', exact: true }).click();
    const hostDlg = page.getByRole('dialog', { name: '添加主机', exact: true });
    await hostDlg.locator('summary').filter({hasText:'高级 SSH 选项'}).click();
    await hostDlg.getByText(/决定单条 SSH 连接上同时打开的终端/).waitFor();
    await page.screenshot({path:path.join(output,'05-advanced-ssh.png')});
    // New hosts recommend automatic operations; advanced choices remain editable.
    const autoConnBox = hostDlg.locator('input[name="allow_ai_auto_connect"]');
    assert.equal(await autoConnBox.isChecked(), true);
    assert.equal(await hostDlg.getByRole('checkbox', { name:'记住密码', exact:true }).isChecked(), true);
    assert.equal(await hostDlg.locator('select[name="policy"]').inputValue(), 'auto');
    assert.equal(await autoConnBox.isVisible(), true, 'auto-connect is hidden behind disclosure');
    assert.equal(await hostDlg.getByText('只读检查自动放行',{exact:true}).count(), 0, 'auto-run shows irrelevant approval exceptions');
    const policySummary = hostDlg.locator('.host-policy-summary');
    const summaryText = () => policySummary.locator('span').first().textContent();
    assert.equal(await summaryText(), 'AI 权限 · 自动执行 · 允许自动连接');
    await hostDlg.locator('#host-policy').selectOption('confirm');
    assert.equal(await summaryText(), 'AI 权限 · 逐条审批 · 7 项只读检查自动放行 · 允许自动连接');
    assert.match(await hostDlg.locator('#host-policy option:checked').textContent(), /只读检查除外/);
    await policySummary.click();
    assert.equal(await page.evaluate(() => document.activeElement.id), 'host-policy');
    await hostDlg.locator('#host-policy').selectOption('auto');
    await hostDlg.locator('input[name="production"]').check();
    assert.equal(await hostDlg.locator('select[name="policy"]').inputValue(), 'confirm', 'production tag should downgrade new host policy to confirm');
    assert.equal(await autoConnBox.isChecked(), true, 'production tag should preserve default auto-connect');
    assert.equal(await summaryText(), 'AI 权限 · 逐条审批 · 0 项只读检查自动放行 · 允许自动连接');
    await hostDlg.getByRole('status').filter({hasText:'已自动切换为「逐条审批」'}).waitFor();
    await hostDlg.locator('input[name="production"]').uncheck();
    assert.equal(await hostDlg.locator('select[name="policy"]').inputValue(), 'auto', 'unchecking production should restore auto policy');
    assert.equal(await autoConnBox.isChecked(), true, 'unchecking production should restore auto-connect');
    await hostDlg.locator('input[name="production"]').check();
    await hostDlg.locator('select[name="policy"]').selectOption('deny');
    await hostDlg.locator('input[name="production"]').uncheck();
    assert.equal(await hostDlg.locator('select[name="policy"]').inputValue(), 'deny', 'production toggle overwrote the manually chosen policy');
    await hostDlg.locator('select[name="policy"]').selectOption('confirm');
    await hostDlg.locator('summary').filter({hasText:'只读检查自动放行'}).click();
    const diskAllow = hostDlg.getByRole('checkbox',{name:'磁盘空间（基础）',exact:true});
    await diskAllow.check();
    // Production confirmation settings leave connection preferences unchanged.
    await hostDlg.locator('input[name="production"]').check();
    assert.equal(await autoConnBox.isChecked(), true);
    assert.equal(await diskAllow.isChecked(), false);
    await hostDlg.getByRole('status').filter({hasText:'勾选时已关闭'}).waitFor();
    await hostDlg.locator('input[name="production"]').uncheck();
    assert.equal(await autoConnBox.isChecked(), true, 'production toggle lost original auto-connect choice');
    assert.equal(await diskAllow.isChecked(),true,'production toggle lost inspect choices');
    await hostDlg.locator('input[name="production"]').check();
    await autoConnBox.check();
    await autoConnBox.uncheck();
    await diskAllow.check();
    await hostDlg.locator('input[name="production"]').uncheck();
    assert.equal(await autoConnBox.isChecked(), false, 'production toggle overwrote the manually disabled auto-connect');
    assert.equal(await diskAllow.isChecked(), true);
    assert.equal(await hostDlg.locator('.host-inspect-grid input:checked').count(), 1, 'production toggle overwrote manually selected inspection permissions');
    assert.equal(await summaryText(), 'AI 权限 · 逐条审批 · 1 项只读检查自动放行 · 连接前确认');
    await hostDlg.locator('input[name="production"]').check();
    await hostDlg.locator('select[name="policy"]').selectOption('auto');
    await hostDlg.locator('input[name="production"]').uncheck();
    assert.equal(await hostDlg.locator('select[name="policy"]').inputValue(), 'auto');
    assert.equal(await autoConnBox.isChecked(), true, 'production toggle reverted the explicit auto-run choice');
    await hostDlg.locator('select[name="policy"]').selectOption('confirm');
    await hostDlg.locator('summary').filter({hasText:'只读检查自动放行'}).click();
    assert.equal(await hostDlg.locator('.host-inspect-grid input:not(:checked)').count(), 0, 'production toggle reverted inspections enabled by the explicit auto-run choice');
    assert.equal(await summaryText(), 'AI 权限 · 逐条审批 · 7 项只读检查自动放行 · 允许自动连接');
    await autoConnBox.uncheck();
    await hostDlg.getByText('连接服务器前需要你确认。',{exact:true}).waitFor();
    await hostDlg.locator('select[name="policy"]').selectOption('deny');
    assert.equal(await autoConnBox.count(),0,'deny mode shows inapplicable auto-connect settings');
    assert.equal(await summaryText(), 'AI 权限 · 禁止 AI');
    assert.equal(await hostDlg.getByText('只读检查自动放行',{exact:true}).count(),0);
    await hostDlg.locator('select[name="policy"]').selectOption('confirm');
    assert.equal(await autoConnBox.isChecked(),false,'hidden settings lost their value after switching modes');
    await hostDlg.locator('summary').filter({hasText:'只读检查自动放行'}).click();
    assert.equal(await diskAllow.isChecked(),true,'hidden read-only choices were reset');
    await hostDlg.locator('input[name="production"]').check();
    await hostDlg.locator('input[name="production"]').uncheck();
    assert.equal(await autoConnBox.isChecked(),false,'production toggle enabled previously disabled auto-connect');
    const addressInput = hostDlg.locator('input[name="address"]');
    for (const [text, address, port] of [
      ['2001:db8::1', '2001:db8::1', '22'],
      ['ssh://ops@[2001:db8::1]:2222', '2001:db8::1', '2222'],
      ['ssh ops@2001:db8::1234', '2001:db8::1234', '2222'],
    ]) {
      await addressInput.evaluate((el, text) => {
        const data = new DataTransfer();
        data.setData('text/plain', text);
        el.dispatchEvent(new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }));
      }, text);
      assert.equal(await addressInput.inputValue(), address, text);
      assert.equal(await hostDlg.locator('input[name="port"]').inputValue(), port, text);
    }
    // Quick paste SSH command with -o option does not pollute address/name
    await hostDlg.getByRole('button', { name: '从 SSH 命令解析', exact: true }).click();
    await hostDlg.getByPlaceholder(/ssh root@/).fill('ssh -o ServerAliveInterval=60 deploy@10.0.0.9 -p 2222');
    await hostDlg.getByRole('button', { name: '解析填充', exact: true }).click();
    assert.equal(await hostDlg.locator('input[name="address"]').inputValue(), '10.0.0.9');
    assert.equal(await hostDlg.locator('input[name="user"]').inputValue(), 'deploy');
    assert.equal(await hostDlg.locator('input[name="port"]').inputValue(), '2222');
    // Run draft connection test (trust -> missing secret -> OK)
    await hostDlg.getByRole('button', { name: '测试连接', exact: true }).click();
    await hostDlg.getByText('SHA256:draft-fp-123').waitFor();
    await hostDlg.getByRole('button', { name: '确认指纹并继续测试', exact: true }).click();
    await hostDlg.getByPlaceholder('输入测试密码或私钥解密口令').fill('temp-pass');
    await hostDlg.getByRole('button', { name: '继续测试', exact: true }).click();
    await hostDlg.getByText(/连接测试成功/).waitFor();
    await page.screenshot({ path: path.join(output, '05-host-draft-test-ok.png') });
    await hostDlg.getByRole('button', { name: '重新测试', exact: true }).click();
    await hostDlg.getByText('SHA256:draft-fp-123').waitFor();
    assert.equal(await hostDlg.getByText(/连接测试成功/).count(), 0, 'a new test retained the previous success');
    await hostDlg.getByRole('button', { name: '确认指纹并继续测试', exact: true }).click();
    await hostDlg.getByPlaceholder('输入测试密码或私钥解密口令').fill('temp-pass');
    await hostDlg.getByRole('button', { name: '继续测试', exact: true }).click();
    await hostDlg.getByText(/连接测试成功/).waitFor();
    // Success belongs to the tested identity; changing a target invalidates it.
    await hostDlg.locator('input[name="address"]').fill('192.0.2.99');
    assert.equal(await hostDlg.getByText(/连接测试成功/).count(), 0);
    await hostDlg.getByText('连接参数已变化，请重新测试。', { exact: true }).waitFor();
    await hostDlg.locator('input[name="address"]').fill('192.0.2.99');
    await hostDlg.getByText('连接参数已变化，请重新测试。', { exact: true }).waitFor();
    assert.equal(await hostDlg.getByText(/连接测试成功/).count(), 0, 'stale draft success stayed visible');
    await hostDlg.getByRole('button', { name: '取消', exact: true }).click();
    await hostDlg.getByRole('button', { name: '放弃更改', exact: true }).click();

    // 5. Unresolved Unknown Job Manual Resolution in Unified Task Center
    await page.getByRole('button', { name: '任务与回放', exact: true }).click();
    const history = page.locator('[aria-label="任务与回放"]:not([hidden])');
    await history.getByText('远端失联未知任务').first().click();
    await history.getByRole('button', { name: '写备注…', exact: true }).click();
    await history.getByPlaceholder(/填写核实说明/).fill('测试机已销毁');
    await history.getByRole('button', { name: '保存并核实', exact: true }).click();
    await page.waitForFunction(() => window.workflowFixture.calls.some(c => c.method === 'ResolveUnresolvedJob' && c.args[0] === 'job_unk1' && c.args[1] === '测试机已销毁'));
    await history.getByText(/已人工确认/).waitFor();

    // 6. Privacy Limited Allow From Alias (pii allowed, secret NOT allowed)
    await page.getByRole('button', { name: '隐私防护', exact: true }).click();
    await page.getByRole('tab', { name: /替换明细/ }).click();
    const allowBtns = page.getByRole('button', { name: '加入例外…', exact: true });
    await allowBtns.first().waitFor();
    assert.equal(await allowBtns.count(), 1, 'only pii/network may expose allow-list button, never secret');
    await allowBtns.first().click();
    const allowScope = page.getByLabel('例外生效范围');
    assert.equal(await allowScope.locator('option[value=""]').count(), 0, 'global alias exception must not be offered');
    assert.equal(await allowScope.inputValue(), 'h1');
    assert.deepEqual(await page.getByLabel('例外生效范围', { exact: true }).locator('option').evaluateAll(options => options.map(o => o.value)), ['h1']);
    await page.getByRole('button', { name: '确认加入例外', exact: true }).click();
    await page.waitForFunction(() => window.workflowFixture.calls.some(c => c.method === 'AddPrivacyAllowFromAlias' && c.args[0] === 'sx-person-aaaaaaaaaaab' && c.args[1] === 'h1'));

    // 7. A CLI dials only after GUI consent; authentication may appear later.
    const scenarioPage = async (scenarioRuntime, initScript) => {
      const scenario = await browser.newPage({ locale: 'zh-CN', viewport: { width: 1280, height: 860 } });
      scenario.setDefaultTimeout(10000);
      scenario.on('pageerror', error => errors.push(error.message));
      if (initScript) await scenario.addInitScript(initScript);
      await scenario.route('**/tests/fixtures/privacy-runtime.ts*', route => route.fulfill({ contentType: 'application/javascript', body: scenarioRuntime }));
      await scenario.goto('http://127.0.0.1:5199');
      return scenario;
    };
    // A burst of requests must leave the workspace usable at the minimum desktop size.
    const queuePage = await scenarioPage(runtime, () => localStorage.setItem('wingsh.language', 'en'));
    await queuePage.setViewportSize({ width: 860, height: 600 });
    await queuePage.locator('.lib-table').waitFor();
    await queuePage.evaluate(() => {
      const f = window.workflowFixture;
      for (let i = 2; i <= 8; i++) {
        const id = 'h' + i;
        f.hosts.push({
          ...f.hosts[0], id, name: 'Server ' + i, production: i === 8, policy: i === 8 ? 'auto' : 'confirm',
          inspect_allow: i === 2 ? ['disk','memory','service','pulse','logs','processes','containers'] : [],
        });
        f.pendingRequests.push({ ...f.pendingRequests[0], request_id: 'creq_' + i, host_id: id });
      }
      f.pendingTerminalRequests.push({ ...f.pendingTerminalRequests[0], request_id: 'treq_2' });
      f.emit();
    });
    const queue = queuePage.getByLabel('AI on-demand connection requests');
    const takeover = queuePage.getByLabel('AI terminal takeover requests');
    await queue.getByText(/requests · 8/).waitFor();
    const policy = name => queuePage.locator('.lib-row').filter({ hasText: name }).locator('.lib-policy');
    assert.equal(await policy('Server 2').innerText(), 'Ask by default · 7 read-only exemptions');
    assert.equal(await policy('Server 3').innerText(), 'Ask by default');
    assert.equal(await queue.getByRole('button', { name: 'Connect once' }).count(), 0);
    await queue.getByRole('button', { name: 'View all' }).click();
    await takeover.getByRole('button', { name: 'View all' }).click();
    const last = queue.locator('.global-alert').filter({ hasText: 'Server 8' });
    assert.match(await last.innerText(), /Production.*Auto-run/s);
    assert.match(await queue.locator('.global-alert').filter({ hasText: 'Server 2' }).innerText(), /7 read-only exemptions/);
    assert.ok(await queuePage.locator('.stage-row').evaluate(el => el.clientHeight >= 300));
    assert.ok(await queuePage.locator('.workspace-alerts').evaluate(el => el.scrollHeight > el.clientHeight));
    await last.getByRole('button', { name: 'Connect once' }).click();
    await queue.getByText(/requests · 7/).waitFor();
    await takeover.getByRole('button', { name: 'Reject' }).last().click();
    await takeover.getByRole('button', { name: 'Allow takeover' }).waitFor();
    assert.deepEqual(await queuePage.evaluate(() => window.workflowFixture.calls
      .filter(c => ['RespondConnectRequest','RespondTerminalRequest'].includes(c.method)).map(c => c.args)),
      [['creq_8', 'connect_once'], ['treq_2', 'reject']]);
    await queue.getByRole('button', { name: 'Collapse' }).click();
    await queuePage.evaluate(() => {
      window.workflowFixture.pendingRequests.splice(1);
      window.workflowFixture.emit();
    });
    await queue.getByRole('button', { name: 'Connect once' }).waitFor();
    await queuePage.getByRole('button', { name: 'Show sidebar', exact: true }).focus();
    await queuePage.keyboard.press('Tab');
    assert.equal(await queuePage.locator('.tabs-scroll [role=tab]:focus').count(), 1);
    await queuePage.keyboard.press('Enter');
    await queuePage.locator('.host-session-wrap:visible').waitFor();
    assert.equal(await queuePage.getByRole('button', { name: 'Close & terminate' }).count(), 0);
    await queuePage.close();

    for (const decision of ['allow', 'reject']) {
      const openPage = await scenarioPage(runtime);
      await openPage.evaluate(() => {
        const f = window.workflowFixture;
        f.terminals.push({id:'terminal-opening',number:8,host_id:'h1',connection_id:'c1',state:'pending_approval',created_by_ai:true,input_owner:'ai',control_mode:'ai_active',ai_authorized:false,created_at:new Date().toISOString()});
        f.pendingTerminalRequests.push({request_id:'terminal-open-review',operation:'open',terminal_id:'terminal-opening',terminal_number:8,host_id:'h1',connection_id:'c1',caller:'codex',session_id:'open-session',requested_mode:'control',state:'pending',columns:100,rows:30,created_at:new Date().toISOString(),expires_at:new Date(Date.now()+90000).toISOString()});
        f.emit();
      });
      const dock = openPage.getByRole('complementary', {name:'AI 审批抽屉'});
      await dock.getByRole('button', {name:'核对终端',exact:true}).click();
      const review = openPage.locator('.terminal-approval');
      await review.getByText('open-session',{exact:true}).waitFor();
      assert.equal(await openPage.getByLabel('AI 终端接管请求').getByText(/终端 #8/).count(),0,'creation appeared in the attach banner');
      await review.getByRole('button',{name:decision==='allow'?'允许创建与控制':'拒绝',exact:true}).click();
      await review.waitFor({state:'hidden'});
      assert.equal(await openPage.evaluate(() => window.workflowFixture.pendingTerminalRequests.find(r=>r.request_id==='terminal-open-review').state),decision==='allow'?'approved':'rejected');
      assert.equal(await openPage.evaluate(() => window.workflowFixture.calls.filter(c=>c.method==='RespondTerminalRequest'&&c.args[0]==='terminal-open-review').length),1);
      await openPage.close();
    }
    // UI locations restore without reconnecting, replaying commands, or changing AI grants.
    const alias = 'sx-host-oedvlxxq4ycj';
    const contextRuntime = runtime
      .replace("  if (method === 'Output') {", "  if (method === 'Output') { if(f.outputModelFail) throw {code:'REDACTION_MODEL_UNAVAILABLE',message:'测试：隐私模型未就绪，读取暂停'}; if(args[0]==='job_running'&&args[1]>0)return {events:[],next_after:args[1],has_more:false};")
      .replace("  if (method === 'SetLanguage') {", "  if(method==='AppPrivacy')return {mode:'rules+model',scope:'all',host_ids:[],redact_secrets:true,redact_network:true,redact_pii:true,custom_terms:[],allow_terms:[],model_score:0.8,revision:3}; if(method==='PrivacyModelStatus')return {state:'ready',backend:'cpu'}; if (method === 'SetLanguage') {")
      .replace('const f = {', `
        hosts.push({...hosts[0],id:'h2',name:'第二项目主机'});
        jobs.push({...jobs[1],job_id:'job_running',name:'正常运行任务',state:'running'});
        jobs.push({...jobs[0],job_id:'job_other',name:'其他项目未知任务',host_id:'h2'});
        mappings.push({alias:'${alias}',category:'network',origin_engine:'rule',hit_count:1,restore_count:0,restricted:false,host_ids:['h1'],hosts:['确认策略主机'],last_seen_at:'2026-12-06T12:00:00Z',context:{before:'server=',after:'',host_id:'h1',channel:'job_output',source_id:'job_ok1'}});
        const f = {`)
      .replace('window.workflowFixture = f;', "f.workspaces=[{id:'w1',name:'第一项目',host_ids:['h1']},{id:'w2',name:'第二项目',host_ids:['h2']}]; window.workflowFixture = f;")
      .replace("text: 'line 1 ok", `text: ${JSON.stringify(Array.from({length:160},(_,i)=>i===70?alias:'context line '+i).join('\n')+'\n')} + 'line 1 ok`);
    let contextPage = await scenarioPage(contextRuntime, () => localStorage.setItem('wingsh.workspaceID','w1'));
    const sideTabs=contextPage.getByRole('tablist',{name:'侧栏视图切换',exact:true});
    await sideTabs.getByRole('tab',{name:/^待办/}).click();
    const inbox=contextPage.locator('.sb-attention-list');
    await inbox.getByText('远端失联未知任务',{exact:true}).waitFor();
    assert.equal(await inbox.locator('.feed-item').count(),1,'normal work or another project polluted the inbox');
    assert.equal(await inbox.getByRole('button',{name:'全部核实',exact:true}).count(),0);
    await sideTabs.getByRole('tab',{name:'项目',exact:true}).click();
    await contextPage.locator('.sb-host-terms button').first().click();
    await contextPage.locator('.host-session-wrap:not([hidden])').waitFor();
    await contextPage.reload();
    await contextPage.locator('.host-session-wrap:not([hidden])').waitFor();
    assert.equal(await contextPage.getByRole('button',{name:'会话',exact:true}).getAttribute('aria-pressed'),'true');
    assert.equal(await contextPage.evaluate(()=>window.workflowFixture.calls.filter(c=>['Connect','TerminalOpen','RespondWorkspaceAccess'].includes(c.method)).length),0);
    await contextPage.getByRole('button',{name:'任务与回放',exact:true}).click();
    const contextHistory=contextPage.locator('[aria-label="任务与回放"]:not([hidden])');
    await contextHistory.getByLabel('项目范围',{exact:true}).selectOption('w2');
    await contextHistory.getByText('其他项目未知任务',{exact:true}).waitFor();
    assert.equal(await contextPage.evaluate(()=>localStorage.getItem('wingsh.workspaceID')),'w2');
    await contextHistory.getByRole('button',{name:'交互终端',exact:true}).click();
    await contextPage.waitForFunction(()=>window.workflowFixture.calls.some(c=>c.method==='TerminalHistory'&&c.args[0].workspace_id==='w2'));
    await contextPage.getByLabel('浏览项目筛选',{exact:true}).selectOption('w1');
    await contextPage.waitForFunction(()=>window.workflowFixture.calls.filter(c=>c.method==='TerminalHistory').at(-1)?.args[0].workspace_id==='w1');
    await contextPage.getByRole('button',{name:'AI 任务',exact:true}).click();
    await contextHistory.getByRole('button',{name:'管理文件备份',exact:true}).click();
    const contextBackups=contextPage.getByRole('dialog',{name:'全局加密文件备份',exact:true});
    await contextBackups.getByLabel('备份项目范围',{exact:true}).waitFor();
    assert.equal(await contextBackups.getByLabel('备份项目范围',{exact:true}).inputValue(),'w1');
    await contextBackups.getByRole('button',{name:'关闭',exact:true}).click();
    await contextHistory.getByLabel('按关键字搜索任务',{exact:true}).fill('检查服务');
    await contextHistory.getByText('检查服务日志',{exact:true}).first().click();
    const result=contextHistory.getByLabel('执行结果',{exact:true});
    await result.getByText('确认策略主机',{exact:true}).waitFor();
    await result.getByText('退出码 0',{exact:true}).waitFor();
    const contextOutput=contextHistory.locator('.output-viewport');
    await contextOutput.locator('.output-row').first().waitFor();
    await contextOutput.evaluate(el=>{el.scrollTop=1400;});
    await contextPage.waitForFunction(()=>[...document.querySelectorAll('.output-viewport')].some(el=>el.clientHeight>0&&el.scrollTop>1000));
    await contextHistory.getByRole('tab',{name:'脚本',exact:true}).click();
    await contextHistory.getByRole('tab',{name:'输出',exact:true}).click();
    await contextPage.waitForFunction(()=>[...document.querySelectorAll('.output-viewport')].some(el=>el.clientHeight>0&&Math.abs(el.scrollTop-1400)<30));
    const savedOutputTop=await contextOutput.evaluate(el=>el.scrollTop);
    const outputRow=contextHistory.locator('.output-row').filter({hasText:alias}).first();
    await outputRow.waitFor();
    await outputRow.evaluate((el,alias)=>{
      const walker=document.createTreeWalker(el,NodeFilter.SHOW_TEXT);
      while(walker.nextNode()) { const node=walker.currentNode; const start=node.textContent.indexOf(alias); if(start<0)continue;
        const range=document.createRange(); range.setStart(node,start);range.setEnd(node,start+alias.length);
        const selection=getSelection();selection.removeAllRanges();selection.addRange(range);return;
      }
      throw Error('Alias text not selectable');
    },alias);
    await outputRow.click({button:'right'});
    await contextPage.getByRole('menuitem',{name:'查看脱敏详情',exact:true}).click();
    await contextPage.getByLabel('按完整代号查找',{exact:true}).waitFor();
    assert.equal(await contextPage.getByLabel('按完整代号查找',{exact:true}).inputValue(),alias);
    await contextPage.waitForFunction(alias=>window.workflowFixture.calls.some(c=>c.method==='PrivacyMappings'&&c.args[0].alias===alias&&c.args[0].host_id==='h1'),alias);
    await contextPage.getByRole('listitem').filter({hasText:alias}).waitFor();
    await contextPage.getByLabel('按完整代号查找',{exact:true}).fill(alias.slice(0,-1)+'9');
    await contextPage.getByText('此代号在当前主机范围内不存在或已过期',{exact:true}).waitFor();
    await contextPage.getByRole('button',{name:'返回任务',exact:true}).click();
    assert.equal(await contextHistory.getByLabel('按关键字搜索任务',{exact:true}).inputValue(),'检查服务');
    await contextPage.waitForFunction(top=>[...document.querySelectorAll('.output-viewport')].some(el=>el.clientHeight>0&&Math.abs(el.scrollTop-top)<30),savedOutputTop);
    await contextPage.evaluate(()=>window.workflowFixture.outputModelFail=true);
    await contextPage.getByRole('button',{name:'连接库',exact:true}).click();
    await contextPage.getByRole('button',{name:'任务与回放',exact:true}).click();
    await contextHistory.getByRole('button',{name:'检查隐私模型',exact:true}).click();
    await contextPage.getByRole('tab',{name:'规则与模型',exact:true}).waitFor();
    await contextPage.getByRole('button',{name:'返回任务',exact:true}).click();
    await contextHistory.getByText('测试：隐私模型未就绪，读取暂停',{exact:true}).first().waitFor();
    await contextPage.evaluate(()=>window.workflowFixture.outputModelFail=false);
    await contextHistory.getByRole('button',{name:'重试读取',exact:true}).click();
    await contextOutput.evaluate(el=>{el.scrollTop=1400;});
    await contextHistory.locator('.output-row').filter({hasText:alias}).first().waitFor();
    assert.equal(await contextPage.evaluate(()=>window.workflowFixture.calls.filter(c=>['Start','FileCreate','FileRollback','Approve','SaveAppPrivacy','RespondWorkspaceAccess'].includes(c.method)).length),0,'recovering a read replayed a task or weakened privacy');
    await contextHistory.getByLabel('按关键字搜索任务',{exact:true}).fill('');
    await contextHistory.getByText('正常运行任务',{exact:true}).first().click();
    const followOutput=contextHistory.getByRole('button',{name:'跟随最新输出',exact:true});
    await contextPage.waitForFunction(()=>[...document.querySelectorAll('.output-viewport')].some(el=>el.clientHeight>0&&el.scrollTop>1000&&el.scrollHeight-el.clientHeight-el.scrollTop<30));
    await contextHistory.getByRole('tab',{name:'脚本',exact:true}).click();
    await contextHistory.getByRole('tab',{name:'输出',exact:true}).click();
    assert.equal(await followOutput.getAttribute('aria-pressed'),'true');
    await followOutput.click();
    await contextOutput.evaluate(el=>{el.scrollTop=1200;});
    await contextPage.waitForFunction(()=>[...document.querySelectorAll('.output-viewport')].some(el=>el.clientHeight>0&&Math.abs(el.scrollTop-1200)<30));
    await contextHistory.getByRole('tab',{name:'脚本',exact:true}).click();
    await contextHistory.getByRole('tab',{name:'输出',exact:true}).click();
    await contextPage.waitForFunction(()=>[...document.querySelectorAll('.output-viewport')].some(el=>el.clientHeight>0&&Math.abs(el.scrollTop-1200)<30));
    await followOutput.click();
    await contextPage.waitForFunction(()=>[...document.querySelectorAll('.output-viewport')].some(el=>el.clientHeight>0&&el.scrollTop>1000&&el.scrollHeight-el.clientHeight-el.scrollTop<30));
    await contextHistory.getByLabel('按关键字搜索任务',{exact:true}).fill('检查服务');
    await contextHistory.getByText('检查服务日志',{exact:true}).first().click();
    await contextPage.waitForFunction(()=>[...document.querySelectorAll('.output-viewport')].some(el=>el.clientHeight>0&&el.scrollTop===0));
    await contextPage.screenshot({path:path.join(output,'context-job-result.png')});
    await contextPage.setViewportSize({width:760,height:780});
    await contextPage.waitForFunction(()=>{
      const sidebar=document.querySelector('.sidebar');
      return sidebar?.classList.contains('collapsed')&&sidebar.getBoundingClientRect().width<1;
    });
    await contextPage.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))));
    await contextPage.screenshot({path:path.join(output,'context-job-narrow.png')});
    assert.ok(await contextPage.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'job result overflowed narrow window');
    await contextPage.reload();
    await contextPage.getByLabel('执行结果',{exact:true}).getByText('退出码 0',{exact:true}).waitFor();
    assert.equal(await contextPage.evaluate(()=>JSON.parse(localStorage.getItem('wingsh.location')).selectedTaskJobId),'job_ok1');
    assert.equal(await contextPage.evaluate(()=>window.workflowFixture.calls.filter(c=>['Connect','TerminalOpen','RespondWorkspaceAccess'].includes(c.method)).length),0);
    await contextPage.close();
    console.log('PASS: actionable project inbox, terminal/job restoration without replay, synchronized jobs/replay/backups, exact alias source roundtrip, narrow results');

    let scenario = await scenarioPage(runtime
      .replace('const connectionTests = [];', "connections.length=0; terminals.length=0; hosts[0].credential_status='none'; const connectionTests = [];")
      .replace('return { request: structuredClone(req), connection: structuredClone(connections[0]) };', 'return { request: structuredClone(req) };'));
    await scenario.getByLabel('AI 按需连接请求').getByRole('button', { name: '仅本次连接', exact: true }).click();
    await scenario.getByLabel('AI 按需连接请求').waitFor({ state: 'hidden' });
    await scenario.evaluate(() => {
      const f = window.workflowFixture;
      f.connections.push({ id:'c_delayed', host_id:'h1', state:'awaiting_user_action', error:{ code:'AUTH_USER_ACTION_REQUIRED', message:'请输入连接密码', details:{ host_id:'h1', reason:'missing' } } });
      f.emit();
    });
    await scenario.getByRole('dialog').locator('input[type="password"]').waitFor();
    await scenario.getByRole('dialog').locator('input[type="password"]').fill('first-connection-only');
    await scenario.evaluate(() => {
      const f = window.workflowFixture;
      f.connections.push({ ...structuredClone(f.connections[0]), id:'c_delayed_2' });
      f.emit();
    });
    assert.equal(await scenario.getByRole('dialog').locator('input[type="password"]').inputValue(), 'first-connection-only');
    await scenario.evaluate(() => {
      const f = window.workflowFixture;
      f.connections[0].state = 'ready';
      f.emit();
    });
    await scenario.waitForFunction(() => document.querySelector('[role="dialog"] input[type="password"]')?.value === '');
    assert.equal(await scenario.evaluate(() => window.workflowFixture.calls.filter(c => c.method === 'Connect' || c.method === 'TerminalOpen').length), 0, 'prompt discovery started another connection or terminal');
    await scenario.close();

    // 8. Unmount during an unresolved RPC must cancel its later returned test ID.
    scenario = await scenarioPage(runtime.replace('connectionTests.splice(0, connectionTests.length, t);', 'connectionTests.splice(0, connectionTests.length, t); await new Promise(resolve => { f.releaseDraftStart = resolve; });'));
    await scenario.getByRole('button', { name:'连接库', exact:true }).click();
    await scenario.locator('[aria-label="连接库"]').getByRole('button', { name:'添加连接', exact:true }).click();
    await scenario.getByRole('button', { name: 'SSH 服务器', exact: true }).click();
    const closingDraft = scenario.getByRole('dialog', { name:'添加主机', exact:true });
    await closingDraft.locator('input[name="address"]').fill('192.0.2.44');
    await closingDraft.locator('input[name="user"]').fill('ops');
    await closingDraft.getByRole('button', { name:'测试连接', exact:true }).click();
    await scenario.waitForFunction(() => Boolean(window.workflowFixture.releaseDraftStart));
    await closingDraft.getByRole('button', { name:'取消', exact:true }).click();
    await closingDraft.getByRole('button', { name:'放弃更改', exact:true }).click();
    await scenario.evaluate(() => window.workflowFixture.releaseDraftStart());
    await scenario.waitForFunction(() => window.workflowFixture.calls.some(c => c.method==='CancelHostConnectionTest'));
    assert.equal(await scenario.evaluate(() => window.workflowFixture.connectionTests.length), 0);
    await scenario.close();

    // A changed draft can start a new test while its obsolete start still waits.
    scenario = await scenarioPage(runtime.replace('connectionTests.splice(0, connectionTests.length, t);', 'connectionTests.splice(0, connectionTests.length, t); await new Promise(resolve => { f.releaseDraftStart = resolve; });'));
    await scenario.getByRole('button', { name:'连接库', exact:true }).click();
    await scenario.locator('[aria-label="连接库"]').getByRole('button', { name:'添加连接', exact:true }).click();
    await scenario.getByRole('button', { name: 'SSH 服务器', exact: true }).click();
    const changingDraft = scenario.getByRole('dialog', { name:'添加主机', exact:true });
    await changingDraft.locator('input[name="address"]').fill('192.0.2.44');
    await changingDraft.locator('input[name="user"]').fill('ops');
    await changingDraft.getByRole('button', { name:'测试连接', exact:true }).click();
    await scenario.waitForFunction(() => Boolean(window.workflowFixture.releaseDraftStart));
    await scenario.evaluate(() => {
      const f = window.workflowFixture;
      f.releaseFirstDraft = f.releaseDraftStart;
      f.releaseDraftStart = null;
    });
    await changingDraft.locator('input[name="address"]').fill('192.0.2.45');
    await changingDraft.getByRole('button', { name:'测试连接', exact:true }).click();
    await scenario.waitForFunction(() => Boolean(window.workflowFixture.releaseDraftStart));
    await scenario.evaluate(() => window.workflowFixture.releaseFirstDraft());
    await scenario.waitForFunction(() => window.workflowFixture.calls.some(c => c.method==='CancelHostConnectionTest' && c.args[0]==='ctest_1'));
    assert.deepEqual(await scenario.evaluate(() => window.workflowFixture.connectionTests.map(t => t.id)), ['ctest_2']);
    await scenario.evaluate(() => window.workflowFixture.releaseDraftStart());
    await changingDraft.getByText('SHA256:draft-fp-123').waitFor();
    await scenario.close();

    // 9. An entry without retained context still has a single-host exception path.
    scenario = await scenarioPage(runtime.replace('const f = {', 'delete mappings[0].context; const f = {'));
    await scenario.getByRole('button', { name:'隐私防护', exact:true }).click();
    await scenario.getByRole('tab', { name:/替换明细/ }).click();
    await scenario.getByRole('button', { name:'加入例外…', exact:true }).click();
    assert.equal(await scenario.getByLabel('例外生效范围').inputValue(), 'h1');
    await scenario.getByRole('button', { name:'确认加入例外', exact:true }).click();
    await scenario.waitForFunction(() => window.workflowFixture.calls.some(c => c.method==='AddPrivacyAllowFromAlias' && c.args[1]==='h1'));
    await scenario.close();

    // 10. Persisted auto-connect preference and cancelled waiter are distinct.
    scenario = await scenarioPage(runtime.replace('f.emit();\n    return { request: structuredClone(req), connection: structuredClone(connections[0]) };', "req.state='cancelled'; f.emit(); return {request:structuredClone(req), error:{code:'CONNECT_REQUEST_CANCELLED', message:'原请求已取消'}};"));
    await scenario.getByLabel('AI 按需连接请求').getByRole('button', { name:'连接并开启按需连接', exact:true }).click();
    await scenario.getByText('已为「确认策略主机」开启按需连接；原请求已结束，不会继续执行', { exact: true }).waitFor();
    assert.equal(await scenario.evaluate(() => window.workflowFixture.hosts[0].allow_ai_auto_connect), true);
    await scenario.close();

    // 11. Remembering defaults, private-key wording, and explicit temporary use.
    const openNewHost = async (p) => {
      await p.getByRole('button', { name:'连接库', exact:true }).click();
      await p.locator('[aria-label="连接库"]').getByRole('button', { name:'添加连接', exact:true }).click();
      await p.getByRole('button', { name: 'SSH 服务器', exact: true }).click();
      return p.getByRole('dialog', { name:'添加主机', exact:true });
    };
    scenario = await scenarioPage(runtime);
    let credentials = await openNewHost(scenario);
    const saveHost = credentials.getByRole('button', { name:'保存主机', exact:true });
    const fields = ['name', 'address', 'user'];
    for (const field of fields) await credentials.locator('#host-' + field).fill(' 　');
    await saveHost.click();
    for (const field of fields) {
      const input = credentials.locator('#host-' + field);
      assert.equal(await input.getAttribute('aria-invalid'), 'true');
      assert.equal(await input.getAttribute('aria-describedby'), 'host-' + field + '-error');
      assert.ok(await credentials.locator('#host-' + field + '-error').isVisible());
    }
    assert.equal(await scenario.evaluate(() => document.activeElement.id), 'host-name');
    await credentials.locator('#host-name').fill('测'.repeat(34));
    await credentials.getByText('名称不能超过 100 字节', {exact:true}).waitFor();
    await credentials.locator('#host-name').fill('  临时私钥  ');
    await saveHost.click();
    assert.equal(await scenario.evaluate(() => document.activeElement.id), 'host-address');
    await credentials.locator('#host-address').fill('bad address');
    await credentials.getByText('请输入有效的 SSH 地址', {exact:true}).waitFor();
    await credentials.locator('#host-address').fill(' 192.0.2.50 ');
    await saveHost.click();
    assert.equal(await scenario.evaluate(() => document.activeElement.id), 'host-user');
    assert.equal(await scenario.evaluate(() => window.workflowFixture.calls.some(c => c.method === 'SaveHost')), false);
    await credentials.locator('#host-user').fill(' tester ');
    for (const field of fields) {
      const input = credentials.locator('#host-' + field);
      assert.equal(await input.getAttribute('aria-invalid'), 'false');
      assert.equal(await input.getAttribute('aria-describedby'), null);
      assert.equal(await input.evaluate(el => el.validity.valid), true);
    }
    assert.equal(await credentials.getByRole('checkbox', { name:'记住密码', exact:true }).isChecked(), true);
    await credentials.getByText(/加密保存在 WingSH 本地库中/).waitFor();
    assert.equal(await credentials.getByText(/保存到.*钥匙串/).count(), 0);
    await credentials.locator('select[name="auth_method"]').selectOption('private_key');
    assert.equal(await credentials.getByRole('checkbox', { name:'记住私钥口令', exact:true }).isChecked(), true);
    await credentials.locator('input[name="private_key_path"]').fill('/fixture/id_ed25519');
    await credentials.getByRole('checkbox', { name:'记住私钥口令', exact:true }).uncheck();
    await credentials.getByText('新输入的密码或口令仅保留至应用退出。', { exact:true }).waitFor();
    await credentials.locator('input[name="password"]').fill('fixture-passphrase');
    await scenario.evaluate(() => { window.workflowFixture.pauseSave = true; });
    await credentials.getByRole('button', { name:'保存主机', exact:true }).click();
    await scenario.waitForFunction(() => !!window.workflowFixture.finishSave);
    const savingHost = credentials.getByRole('button', {name:'保存中…',exact:true});
    assert.ok(await savingHost.isDisabled());
    assert.equal(await savingHost.getAttribute('aria-busy'), 'true');
    assert.equal(await credentials.locator('button[aria-busy="true"]').count(), 1);
    assert.equal(await credentials.locator('.dialog-body :is(input, select, textarea, button):enabled').count(), 0);
    await scenario.evaluate(() => window.workflowFixture.finishSave());
    await credentials.waitFor({ state:'hidden' });
    assert.equal(await scenario.evaluate(() => window.workflowFixture.calls.filter(c => c.method==='StoreAuthenticationSecret').length), 0);
    assert.equal(await scenario.evaluate(() => window.workflowFixture.hosts.find(h => h.id==='h_new_1').credential_status), 'session');
    const hostCalls = await scenario.evaluate(() => window.workflowFixture.calls.filter(c => c.method === 'SaveHost'));
    assert.equal(hostCalls.length, 1);
    assert.deepEqual(fields.map(key => hostCalls[0].args[0][key]), ['临时私钥', '192.0.2.50', 'tester']);
    await scenario.close();

    // 12. Storage errors retain the draft; retry updates the same host.
    scenario = await scenarioPage(runtime);
    await scenario.evaluate(() => { window.workflowFixture.rememberError = '本机凭据服务未启用'; });
    credentials = await openNewHost(scenario);
    await credentials.locator('input[name="name"]').fill('记住密码回归');
    await credentials.locator('input[name="address"]').fill('192.0.2.51');
    await credentials.locator('input[name="user"]').fill('tester');
    await credentials.locator('input[name="password"]').fill('fixture-password');
    await credentials.getByRole('button', { name:'保存主机', exact:true }).click();
    credentials = scenario.getByRole('dialog', { name:'配置主机 · 记住密码回归', exact:true });
    await credentials.getByRole('alert').getByText(/主机配置已保存，但未能记住凭据/).waitFor();
    assert.ok(await credentials.locator('input[name="address"]').isEditable());
    await scenario.waitForFunction(() => {
      const alert=document.querySelector('[role="dialog"] [role="alert"]');
      if (!alert) return false;
      const rect=alert.getBoundingClientRect();
      const body=alert.closest('.dialog-body').getBoundingClientRect();
      return rect.top>=body.top-1 && rect.bottom<=body.bottom+1;
    }).catch(async error => {
      console.error('Storage error visibility:', await credentials.getByRole('alert').evaluate(el => ({ rect:el.getBoundingClientRect().toJSON(), body:el.closest('.dialog-body').getBoundingClientRect().toJSON(), scrollTop:el.closest('.dialog-body').scrollTop })));
      await scenario.screenshot({ path:path.join(output, 'remember-error-visibility-failure.png') });
      throw error;
    });
    assert.equal(await credentials.locator('input[name="password"]').inputValue(), 'fixture-password');
    assert.equal(await credentials.getByRole('checkbox', { name:'记住密码', exact:true }).isChecked(), true);
    assert.equal(await scenario.evaluate(() => window.workflowFixture.hosts.filter(h => h.id==='h_new_1').length), 1);
    await scenario.screenshot({ path:path.join(output, '06-remember-storage-error.png') });
    await scenario.evaluate(() => { window.workflowFixture.rememberError = ''; });
    await credentials.getByRole('button', { name:'保存主机', exact:true }).click();
    await credentials.waitFor({ state:'hidden' });
    assert.equal(await scenario.evaluate(() => window.workflowFixture.hosts.find(h => h.id==='h_new_1').credential_status), 'saved');
    assert.equal(await scenario.evaluate(() => window.workflowFixture.hosts.filter(h => h.id==='h_new_1').length), 1);

    // An existing remembered password can be updated or forgotten in place.
    await scenario.getByRole('button', { name:'记住密码回归 更多操作', exact:true }).click();
    await scenario.locator('.popover-menu').getByRole('button',{name:'配置主机',exact:true}).click();
    credentials = scenario.getByRole('dialog', { name:'配置主机 · 记住密码回归', exact:true });
    await credentials.locator('.stab-pill').filter({ hasText:'已记住' }).waitFor();
    await credentials.locator('input[name="password"]').fill('updated-fixture-password');
    await credentials.getByRole('button', { name:'忘记密码', exact:true }).click();
    await credentials.locator('.stab-pill').filter({ hasText:'未记住' }).waitFor();
    assert.equal(await credentials.locator('input[name="password"]').inputValue(), '');
    await scenario.screenshot({ path:path.join(output, '07-remember-forgotten.png') });
    await scenario.close();

    // 13. A delayed AI connection prompt remembers by default and preserves opt-out after rejection.
    scenario = await scenarioPage(runtime.replace('const connectionTests = [];', "connections.length=0; terminals.length=0; hosts[0].credential_status='none'; const connectionTests = [];"));
    await scenario.evaluate(() => {
      const f=window.workflowFixture;
      f.pendingRequests.length=0;
      f.pendingTerminalRequests.length=0;
      f.connections.push({ id:'c_auth', host_id:'h1', state:'awaiting_user_action', error:{code:'AUTH_USER_ACTION_REQUIRED', message:'请输入连接密码', details:{host_id:'h1', reason:'missing'}} });
      f.rejectNextCredentials=true;
      f.emit();
    });
    credentials = scenario.getByRole('dialog', { name:'连接 确认策略主机', exact:true });
    assert.equal(await credentials.getByRole('checkbox', { name:'记住密码', exact:true }).isChecked(), true);
    await credentials.getByRole('checkbox', { name:'记住密码', exact:true }).uncheck();
    await credentials.locator('input[name="password"]').fill('temporary-wrong');
    await credentials.getByRole('button', { name:'连接', exact:true }).click();
    await scenario.waitForFunction(() => window.workflowFixture.calls.some(c => c.method==='Connect'));
    await credentials.getByRole('alert').getByText('服务器拒绝了当前凭据', { exact:true }).waitFor();
    assert.equal(await credentials.getByRole('checkbox', { name:'记住密码', exact:true }).isChecked(), false);
    await credentials.locator('input[name="password"]').fill('temporary-correct');
    await credentials.getByRole('button', { name:'连接', exact:true }).click();
    await credentials.waitFor({ state:'hidden' });
    assert.deepEqual(await scenario.evaluate(() => window.workflowFixture.calls.filter(c => c.method==='StoreAuthenticationSecret').map(c => c.args[2])), [false, false]);
    await scenario.close();

    // 14. Selecting the same path explicitly replaces the imported key. Ordinary
    // edits preserve it; both draft testing and saving carry the replacement flag.
    const keyRuntime = runtime.replace('const connectionTests = [];', "connections.length=0; terminals.length=0; Object.assign(hosts[0], {auth_method:'private_key', private_key_path:'/fixture/id_ed25519', private_key_stored:true, private_key_name:'id_ed25519'}); const connectionTests = [];");
    for (const replace of [false, true]) {
      scenario = await scenarioPage(keyRuntime);
      await scenario.getByRole('button', { name:'连接库', exact:true }).click();
      await scenario.getByRole('button', { name:'确认策略主机 更多操作', exact:true }).click();
      await scenario.locator('.popover-menu').getByRole('button',{name:'配置主机',exact:true}).click();
      credentials = scenario.getByRole('dialog', { name:'配置主机 · 确认策略主机', exact:true });
      assert.equal(await credentials.locator('input[name="private_key_path"]').inputValue(), '/fixture/id_ed25519');
      if (replace) {
        await credentials.getByRole('button', { name:'选择文件…', exact:true }).click();
        await credentials.getByText(/已识别私钥/).waitFor();
        await credentials.getByRole('button', { name:'测试连接', exact:true }).click();
        await scenario.waitForFunction(() => window.workflowFixture.calls.some(c => c.method==='TestHostConnection'));
        const draft = await scenario.evaluate(() => window.workflowFixture.calls.find(c => c.method==='TestHostConnection').args[0]);
        assert.equal(draft.replace_private_key, true);
        assert.equal(draft.ssh.private_key_path, '/fixture/id_ed25519');
        await credentials.getByText('SHA256:draft-fp-123').waitFor();
        // A second selection of the same path must invalidate the first test.
        await credentials.getByRole('button', { name:'选择文件…', exact:true }).click();
        await credentials.getByText(/已识别私钥/).waitFor();
        assert.equal(await credentials.getByText('SHA256:draft-fp-123').count(), 0);
        await scenario.waitForFunction(() => window.workflowFixture.calls.some(c => c.method==='CancelHostConnectionTest'));
        await credentials.getByRole('button', { name:'测试连接', exact:true }).click();
        await credentials.getByText('SHA256:draft-fp-123').waitFor();
        await credentials.getByRole('button', { name:'取消测试', exact:true }).click();
      }
      await scenario.screenshot({path:path.join(output, replace ? '08-private-key-reimport.png' : '09-private-key-preserved.png')});
      await credentials.getByRole('button', { name:'保存主机', exact:true }).click();
      await credentials.waitFor({ state:'hidden' });
      const saved = await scenario.evaluate(() => window.workflowFixture.calls.find(c => c.method==='SaveHost').args[0]);
      assert.equal(saved.replace_private_key, replace);
      await scenario.close();
    }

    // Agent identities are explicit: neither save nor draft testing can claim
    // to try every key when the transport only accepts a pinned fingerprint.
    scenario = await scenarioPage(runtime);
    credentials = await openNewHost(scenario);
    await credentials.locator('input[name="name"]').fill('Agent 身份回归');
    await credentials.locator('input[name="address"]').fill('192.0.2.60');
    await credentials.locator('input[name="user"]').fill('tester');
    await credentials.locator('select[name="auth_method"]').selectOption('agent');
    await credentials.getByRole('button', {name:'测试连接',exact:true}).click();
    await credentials.getByText('请读取并选择用于此主机的 Agent 公钥，或填写公钥指纹。', {exact:true}).waitFor();
    assert.equal(await scenario.evaluate(() => window.workflowFixture.calls.filter(c => c.method==='TestHostConnection').length), 0);
    await credentials.getByRole('button', {name:'保存主机',exact:true}).click();
    assert.equal(await credentials.locator('input[name="agent_fingerprint"]').evaluate(e => e.validity.valueMissing), true);
    assert.equal(await scenario.evaluate(() => window.workflowFixture.calls.filter(c => c.method==='SaveHost').length), 0);
    await credentials.getByRole('button', {name:'读取公钥',exact:true}).click();
    assert.equal(await credentials.getByText('不限定指纹', {exact:true}).count(), 0);
    await credentials.getByRole('button', {name:/生产公钥/}).click();
    assert.equal(await credentials.locator('input[name="agent_fingerprint"]').inputValue(), 'SHA256:production');
    await credentials.getByRole('button', {name:'测试连接',exact:true}).click();
    await credentials.getByText('SHA256:draft-fp-123').waitFor();
    assert.equal(await scenario.evaluate(() => window.workflowFixture.calls.find(c => c.method==='TestHostConnection').args[0].ssh.agent_fingerprint), 'SHA256:production');
    await credentials.getByRole('button', {name:'取消测试',exact:true}).click();
    await scenario.screenshot({path:path.join(output,'09-agent-identity.png')});
    await credentials.getByRole('button', {name:'保存主机',exact:true}).click();
    await credentials.waitFor({state:'hidden'});
    assert.equal(await scenario.evaluate(() => window.workflowFixture.calls.find(c => c.method==='SaveHost').args[0].ssh.agent_fingerprint), 'SHA256:production');
    await scenario.close();

    // Imported agent hosts without a pinned fingerprint must not offer a dead-end Connect button.
    scenario = await scenarioPage(runtime.replace('const connectionTests = [];', "connections.length=0; terminals.length=0; Object.assign(hosts[0], {auth_method:'agent', agent_fingerprint:'', credential_status:'none'}); const connectionTests = [];"));
    await scenario.evaluate(() => {
      const f = window.workflowFixture;
      f.pendingRequests.length = 0;
      f.pendingTerminalRequests.length = 0;
      f.connections.push({ id: 'c_agent_missing', host_id: 'h1', state: 'awaiting_user_action', error: { code: 'AUTH_USER_ACTION_REQUIRED', message: '请先在桌面选择 agent 公钥', details: { host_id: 'h1' } } });
      f.emit();
    });
    credentials = scenario.getByRole('dialog', { name: '连接 确认策略主机', exact: true });
    await credentials.getByText('当前主机尚未指定 SSH Agent 公钥指纹，请先前往「确认策略主机」主机配置读取并选择公钥。', { exact: true }).waitFor();
    assert.equal(await credentials.getByText(/点击下方按钮将直接尝试建立连接/).count(), 0);
    assert.equal(await credentials.getByRole('button', { name: '连接', exact: true }).count(), 0);
    await credentials.getByRole('button', { name: '前往配置 Agent 公钥', exact: true }).click();
    await scenario.getByRole('dialog', { name: '配置主机 · 确认策略主机', exact: true }).waitFor();
    await scenario.close();

    // Same-host terminal tab switching shortcut and inline rename preserve stable #N numbers.
    const multiTermRuntime = runtime.replace(
      'const connectionTests = [];',
      "terminals.push({ id: 't2', number: 6, ai_access: 'default', attach_policy: 'confirm', host_id: 'h1', connection_id: 'c1', state: 'ready', input_owner: 'human', control_mode: 'human', write_epoch: 1, ai_authorized: false, ai_read_paused: false, created_by_ai: false, read_allowed: true, created_at: '2026-11-29T01:00:05Z' }); const connectionTests = [];"
    );
    scenario = await scenarioPage(multiTermRuntime);
    await scenario.locator('.sb-host-terms').getByRole('button', { name: /终端 #5/ }).click();
    const sessionTabs = scenario.locator('.host-session-wrap:not([hidden]) .session-subtabs');
    await sessionTabs.getByRole('tablist', { name: '确认策略主机 会话视图', exact: true }).waitFor();
    await sessionTabs.getByRole('tab', { name: /终端 #5/ }).waitFor();
    assert.equal(await sessionTabs.getByRole('tab', { name: /终端 #5/ }).getAttribute('aria-selected'), 'true');
    const nextTermShortcut = process.platform === 'darwin' ? 'Meta+Alt+ArrowRight' : 'Alt+Shift+]';
    const prevTermShortcut = process.platform === 'darwin' ? 'Meta+Alt+ArrowLeft' : 'Alt+Shift+[';
    await scenario.keyboard.press(nextTermShortcut);
    assert.equal(await sessionTabs.getByRole('tab', { name: /终端 #6/ }).getAttribute('aria-selected'), 'true');
    await scenario.keyboard.press(prevTermShortcut);
    assert.equal(await sessionTabs.getByRole('tab', { name: /终端 #5/ }).getAttribute('aria-selected'), 'true');
    await sessionTabs.getByRole('tab', { name: /终端 #5/ }).focus();
    for (const [key, name] of [
      ['ArrowRight', /终端 #6/], ['ArrowLeft', /终端 #5/],
      ['End', /^文件$/], ['Home', /终端 #5/],
      ['ArrowRight', /终端 #6/], ['ArrowLeft', /终端 #5/],
    ]) {
      await scenario.keyboard.press(key);
      await scenario.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
      const selected = sessionTabs.getByRole('tab', { name });
      assert.equal(await sessionTabs.locator('[role=tab][tabindex="0"]').count(), 1);
      assert.equal(await selected.getAttribute('tabindex'), '0');
      assert.equal(await selected.getAttribute('aria-selected'), 'true');
      assert.equal(await selected.evaluate(el => document.activeElement === el), true, 'terminal stole keyboard focus from the selected tab');
    }
    assert.equal(await scenario.evaluate(() => window.workflowFixture.calls.filter(c => c.method === 'TerminalWrite').length), 0, 'tab navigation sent input to the server');
    await sessionTabs.getByRole('tab', { name: /终端 #6/ }).click();
    await scenario.waitForFunction(() => document.activeElement?.classList.contains('xterm-helper-textarea'));
    await sessionTabs.getByRole('tab', { name: /终端 #5/ }).click();
    await scenario.waitForFunction(() => document.activeElement?.classList.contains('xterm-helper-textarea'));
    await sessionTabs.getByRole('tab', { name: /终端 #5/ }).dblclick();
    const renameInput = sessionTabs.getByRole('textbox', { name: '重命名 终端 #5', exact: true });
    await renameInput.waitFor();
    await renameInput.fill('日志监控');
    await renameInput.press('Enter');
    await sessionTabs.getByRole('tab', { name: /日志监控 #5/ }).waitFor();
    await scenario.locator('.sb-host-terms').getByRole('button', { name: /日志监控 #5/ }).waitFor();
    await sessionTabs.getByRole('tab', { name: /日志监控 #5/ }).dblclick();
    await renameInput.waitFor();
    assert.deepEqual(await renameInput.evaluate(input => [input.selectionStart, input.selectionEnd]), [0, 4]);
    await renameInput.fill('日志');
    await renameInput.evaluate(input => input.setSelectionRange(1, 1));
    // Background terminal refresh must preserve the draft, focus, and caret.
    await scenario.evaluate(() => {
      const f = window.workflowFixture;
      f.terminals.find(t => t.id === 't2').state = 'closed';
      f.emit();
    });
    await scenario.waitForFunction(() => document.querySelector('[role="tab"].stab.closed'));
    await scenario.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    assert.equal(await renameInput.inputValue(), '日志');
    assert.equal(await renameInput.evaluate(input => document.activeElement === input), true);
    assert.deepEqual(await renameInput.evaluate(input => [input.selectionStart, input.selectionEnd]), [1, 1]);
    await scenario.keyboard.insertText('放弃');
    assert.equal(await renameInput.inputValue(), '日放弃志');
    await renameInput.press('Escape');
    assert.equal(await sessionTabs.getByRole('tab', { name: /日志监控 #5/ }).count(), 1);
    await sessionTabs.getByRole('tab', { name: /日志监控 #5/ }).dblclick();
    await renameInput.waitFor();
    await renameInput.fill('');
    await renameInput.press('Enter');
    await sessionTabs.getByRole('tab', { name: /终端 #5/ }).waitFor();
    // The resource strip shares space with terminal tabs. Keep the active tab and add button reachable.
    await scenario.evaluate(() => {
      const f = window.workflowFixture;
      for (const number of [7, 8]) f.terminals.push({ ...f.terminals[0], number, id: 'extra' + number });
      f.emit();
    });
    await sessionTabs.getByRole('tab', { name: /终端 #8/ }).waitFor();
    await scenario.setViewportSize({ width: 1600, height: 860 });
    await sessionTabs.getByRole('tab', { name: /终端 #8/ }).click();
    await scenario.setViewportSize({ width: 1150, height: 860 });
    const checkActiveTab = async (list, name, add) => {
      const selected = list.getByRole('tab', { name, selected: true });
      await selected.waitFor();
      await scenario.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
      assert.ok(await selected.evaluate(tab => {
        const area = tab.closest('.session-term-tabs, .tabs-scroll').getBoundingClientRect();
        const rect = tab.getBoundingClientRect();
        return rect.left >= area.left - 1 && rect.right <= area.right + 1;
      }), 'the active tab scrolled out of view');
      assert.ok(await add.evaluate(button => {
        const { x, y, width, height } = button.getBoundingClientRect();
        return button.contains(document.elementFromPoint(x + width / 2, y + height / 2));
      }), 'the add button is clipped');
    };
    const newTerm = sessionTabs.locator('.stab-add');
    await checkActiveTab(sessionTabs, /终端 #8/, newTerm);
    await scenario.keyboard.press(nextTermShortcut);
    await checkActiveTab(sessionTabs, /终端 #5/, newTerm);
    await scenario.keyboard.press(prevTermShortcut);
    await checkActiveTab(sessionTabs, /终端 #8/, newTerm);

    await scenario.evaluate(() => {
      const f = window.workflowFixture;
      for (const n of [2, 3, 4]) {
        f.hosts.push({ ...f.hosts[0], id: 'h' + n, name: '项目主机-' + n + '-development-workspace' });
        f.connections.push({ ...f.connections[0], id: 'c' + n, host_id: 'h' + n });
        f.terminals.push({ ...f.terminals[0], id: 'host-term-' + n, number: 10 + n, host_id: 'h' + n, connection_id: 'c' + n });
      }
      f.emit();
    });
    const hostTabs = scenario.locator('.tabs-scroll');
    await scenario.getByRole('tablist', { name: '已打开连接' }).waitFor();
    const addHostTab = scenario.getByRole('button', { name: '打开会话', exact: true });
    await hostTabs.getByRole('tab', { name: /项目主机-4/ }).waitFor();
    await scenario.keyboard.press(process.platform === 'darwin' ? 'Meta+4' : 'Alt+4');
    await checkActiveTab(hostTabs, /项目主机-4/, addHostTab);
    await scenario.keyboard.press(process.platform === 'darwin' ? 'Meta+1' : 'Alt+1');
    await checkActiveTab(hostTabs, /确认策略主机/, addHostTab);
    assert.equal(await scenario.evaluate(() => window.workflowFixture.calls.filter(c => c.method === 'TerminalWrite').length), 0);
    await scenario.close();

    // 15. Cold-start Terminals failure must NOT wipe saved localStorage custom terminal names;
    // pruning only runs once a complete terminal list has loaded.
    const failOnceRuntime = runtime.replace(
      "if (method === 'Terminals') return { items: structuredClone(terminals) };",
      "if (method === 'Terminals') { if (!f.allowTerminals) throw Error('transient terminals failure'); return { items: structuredClone(terminals) }; }"
    );
    scenario = await scenarioPage(failOnceRuntime, () => {
      localStorage.setItem('wingsh.terminalNames', JSON.stringify({ t1: '构建日志', t_stale: '已失效旧终端' }));
    });
    await scenario.waitForFunction(() => window.workflowFixture.calls.some(c => c.method === 'Snapshot') && window.workflowFixture.calls.some(c => c.method === 'Terminals'));
    await scenario.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    assert.deepEqual(
      JSON.parse(await scenario.evaluate(() => localStorage.getItem('wingsh.terminalNames') || '{}')),
      { t1: '构建日志', t_stale: '已失效旧终端' },
      'saved terminal names were pruned despite failed Terminals fetch'
    );
    await scenario.evaluate(() => {
      window.workflowFixture.allowTerminals = true;
      window.workflowFixture.emit();
    });
    await scenario.locator('.sb-host-terms').getByRole('button', { name: /构建日志 #5/ }).waitFor();
    await scenario.waitForFunction(() => {
      const saved = JSON.parse(localStorage.getItem('wingsh.terminalNames') || '{}');
      return saved.t1 === '构建日志' && !('t_stale' in saved);
    });
    await scenario.close();

    // 16. Paginated Terminals responses must follow next_page_token and preserve names across pages.
    const paginatedTermRuntime = multiTermRuntime.replace(
      "if (method === 'Terminals') return { items: structuredClone(terminals) };",
      "if (method === 'Terminals') { const tok = args[0]?.page_token || ''; if (!tok) return { items: [structuredClone(terminals[0])], next_page_token: 'page_2' }; if (tok === 'page_2') return { items: [structuredClone(terminals[1])], next_page_token: '' }; return { items: [], next_page_token: '' }; }"
    );
    scenario = await scenarioPage(paginatedTermRuntime, () => {
      localStorage.setItem('wingsh.terminalNames', JSON.stringify({ t1: '首页终端', t2: '二页终端' }));
    });
    await scenario.locator('.sb-host-terms').getByRole('button', { name: /首页终端 #5/ }).waitFor();
    await scenario.locator('.sb-host-terms').getByRole('button', { name: /二页终端 #6/ }).waitFor();
    assert.deepEqual(
      JSON.parse(await scenario.evaluate(() => localStorage.getItem('wingsh.terminalNames') || '{}')),
      { t1: '首页终端', t2: '二页终端' },
      'paginated terminal names were lost across pages'
    );
    await scenario.close();

    // 17. State-isolation anti-regression: concurrent Snapshot refreshes, AI toast notifications,
    // and right-dock toggles must preserve an active rename draft, selection range, focus, and DOM node.
    const isoRuntime = multiTermRuntime.replace(
      'pending_approvals: [],',
      "pending_approvals: structuredClone(jobs.filter(j => j.state === 'pending_approval')),"
    );
    scenario = await scenarioPage(isoRuntime);
    await scenario.locator('.sb-host-terms button').first().click();
    const isoTabs = scenario.locator('.host-session-wrap:not([hidden]) .session-subtabs');
    await isoTabs.getByRole('tab', { name: /终端 #5/ }).dblclick();
    const isoInput = isoTabs.getByRole('textbox', { name: '重命名 终端 #5', exact: true });
    await isoInput.waitFor();
    await isoInput.fill('前端治理草稿');
    await isoInput.evaluate(input => {
      window.__isoRenameEl = input;
      input.setSelectionRange(2, 4);
    });
    const isoSnapsBefore = await scenario.evaluate(() => window.workflowFixture.calls.filter(c => c.method === 'Snapshot').length);
    for (let i = 0; i < 3; i++) {
      await scenario.evaluate(() => window.workflowFixture.emit());
      await scenario.waitForFunction(target => window.workflowFixture.calls.filter(c => c.method === 'Snapshot').length >= target, isoSnapsBefore + i + 1);
    }
    // Emit a brand-new AI terminal (toast) and a new pending approval (auto-opens approval dock) while editing.
    await scenario.evaluate(() => {
      const f = window.workflowFixture;
      f.terminals.push({ id: 't_ai_toast', number: 7, host_id: 'h1', connection_id: 'c1', state: 'ready', input_owner: 'ai', control_mode: 'ai_active', created_by_ai: true, read_allowed: true, created_at: '2026-11-26T08:05:00Z' });
      f.jobs.push({ job_id: 'job_iso_approve', host_id: 'h1', connection_id: 'c1', name: '后台到达待审任务', state: 'pending_approval', execution_digest: 'iso-digest', created_at: new Date().toISOString(), updated_at: new Date().toISOString(), approval_expires_at: new Date(Date.now() + 600000).toISOString() });
      f.emit();
    });
    await scenario.locator('.toast-stack').getByText(/打开了交互终端 #7/).waitFor();
    await scenario.getByRole('complementary', { name: 'AI 审批抽屉' }).waitFor();
    await scenario.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    assert.equal(await isoInput.inputValue(), '前端治理草稿');
    assert.equal(await isoInput.evaluate(input => input === window.__isoRenameEl && document.activeElement === input), true);
    assert.deepEqual(await isoInput.evaluate(input => [input.selectionStart, input.selectionEnd]), [2, 4]);
    await isoInput.press('Escape');
    await scenario.close();

    // 18. Incomplete paginated Terminals fetch must NOT drop previously known terminals,
    // switch activeTerminalId, clear confirmCloseTerminalId, or prune saved names.
    const partialTermRuntime = multiTermRuntime.replace(
      "if (method === 'Terminals') return { items: structuredClone(terminals) };",
      "if (method === 'Terminals') { const tok = args[0]?.page_token || ''; if (!tok) return { items: [structuredClone(terminals[0])], next_page_token: 'page_2' }; if (tok === 'page_2') { if (f.failPage2) throw Error('page 2 transient error'); return { items: [structuredClone(terminals[1])], next_page_token: '' }; } return { items: [], next_page_token: '' }; }"
    );
    scenario = await scenarioPage(partialTermRuntime, () => {
      localStorage.setItem('wingsh.terminalNames', JSON.stringify({ t1: '主终端', t2: '二页活跃终端' }));
    });
    await scenario.locator('.sb-host-terms').getByRole('button', { name: /二页活跃终端 #6/ }).click();
    const partialTabs = scenario.locator('.host-session-wrap:not([hidden]) .session-subtabs');
    const term6Tab = partialTabs.getByRole('tab', { name: /二页活跃终端 #6/ });
    await term6Tab.waitFor();
    assert.equal(await term6Tab.getAttribute('aria-selected'), 'true');
    await partialTabs.getByRole('button', { name: '关闭 二页活跃终端 #6', exact: true }).click();
    const closeAlert = scenario.getByRole('alert').filter({ hasText: '关闭活跃终端「确认策略主机 #6」将终止远端 Shell？' });
    await closeAlert.waitFor();
    const termCallsBefore = await scenario.evaluate(() => window.workflowFixture.calls.filter(c => c.method === 'Terminals').length);
    await scenario.evaluate(() => {
      window.workflowFixture.failPage2 = true;
      window.workflowFixture.emit();
    });
    await scenario.waitForFunction(target => window.workflowFixture.calls.filter(c => c.method === 'Terminals').length >= target, termCallsBefore + 2);
    await scenario.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    assert.equal(await term6Tab.getAttribute('aria-selected'), 'true', 'partial Terminals fetch switched away activeTerminalId');
    assert.equal(await closeAlert.isVisible(), true, 'partial Terminals fetch cleared confirmCloseTerminalId');
    assert.deepEqual(
      JSON.parse(await scenario.evaluate(() => localStorage.getItem('wingsh.terminalNames') || '{}')),
      { t1: '主终端', t2: '二页活跃终端' },
      'partial Terminals fetch pruned saved terminal names'
    );
    await scenario.close();

    // 19. Existing feedback and backend errors follow live language switches.
    scenario = await scenarioPage(runtime);
    const i18n = await scenario.evaluateHandle(() => import('/src/shared/i18n/index.ts'));
    const setLocale = async (lang) => {
      await i18n.evaluate(({ useI18nStore }, mode) => useI18nStore.getState().setLanguageMode(mode), lang);
      await scenario.waitForFunction(lang => document.documentElement.lang === lang, lang);
    };
    await scenario.waitForFunction(() => window.workflowFixture.nativeLanguage === 'zh-CN');
    await scenario.getByLabel('AI 终端接管请求').getByRole('button', { name:'查看终端', exact:true }).click();
    await scenario.locator('.xterm').first().waitFor();
    // The xterm node exists before the screen write finishes. Wait until the
    // initial screen has rendered and the fixture's pending raw read has begun.
    await scenario.waitForFunction(() => window.workflowFixture.calls.some(c => c.method === 'TerminalRead' && c.args[0].format === 'raw'));
    await i18n.evaluate(async ({ message }) => {
      window.i18nTerminalNode = document.querySelector('.xterm');
      window.i18nTerminalReads = window.workflowFixture.calls.filter(c => c.method === 'TerminalRead').length;
      const { useFeedbackStore } = await import('/src/app/state/stores/feedbackStore.ts');
      Object.defineProperty(navigator, 'clipboard', { configurable:true, value: {
        writeText:async () => { throw Error('No clipboard'); },
      }});
      await useFeedbackStore.getState().copyText('fixture text', '已复制');
      useFeedbackStore.getState().pushToast(message('现有提示', 'Existing notice'));
    });
    await scenario.getByText('复制失败：No clipboard', { exact:true }).waitFor();
    await setLocale('en');
    await scenario.getByText('Copy failed: No clipboard', { exact:true }).waitFor();
    await scenario.locator('.toast-stack').getByText('Existing notice', { exact:true }).waitFor();
    assert.equal(await scenario.evaluate(() => document.querySelector('.xterm') === window.i18nTerminalNode), true, 'language switch recreated terminal');
    assert.equal(await scenario.evaluate(() => window.workflowFixture.calls.filter(c => c.method === 'TerminalRead').length), await scenario.evaluate(() => window.i18nTerminalReads), 'language switch restarted terminal reading');
    await setLocale('zh-CN');
    await scenario.getByText('复制失败：No clipboard', { exact:true }).waitFor();
    await setLocale('en');
    await scenario.evaluate(async () => {
      const { useFeedbackStore } = await import('/src/app/state/stores/feedbackStore.ts');
      useFeedbackStore.getState().setError('');
      const { useNavigationStore } = await import('/src/app/state/tabsStore.tsx');
      useNavigationStore.getState().openHistory();
    });
    await scenario.getByRole('button', { name:'Export redacted bundle', exact:true }).click();
    let reportDialog = scenario.getByRole('dialog');
    await reportDialog.getByRole('button', { name:/Select first/ }).click();
    await reportDialog.getByRole('button', { name:'Generate preview', exact:true }).click();
    await reportDialog.getByRole('button', { name:'Save Markdown...', exact:true }).click();
    assert.equal(await reportDialog.getByRole('alert').innerText(), 'Diagnostics bundle exceeds the save size limit.');
    await setLocale('zh-CN');
    assert.equal(await reportDialog.getByRole('alert').innerText(), '排障包超过保存上限');
    await reportDialog.getByRole('button', { name:'关闭', exact:true }).click();

    // 20. Native failures are visible and recover through an explicit retry.
    await scenario.evaluate(() => { window.workflowFixture.rejectLanguage = true; });
    await setLocale('en');
    const syncFailure = scenario.getByRole('alert').filter({ hasText:'Native menu language sync failed.' });
    await syncFailure.waitFor();
    assert.equal(await scenario.evaluate(() => window.workflowFixture.nativeLanguage), 'zh-CN');
    await scenario.evaluate(() => { window.workflowFixture.rejectLanguage = false; });
    await syncFailure.getByRole('button', { name:'Retry language sync', exact:true }).click();
    await scenario.waitForFunction(() => window.workflowFixture.nativeLanguage === 'en');
    assert.equal(await syncFailure.count(), 0);

    // 21. Delayed old sync cannot overtake the latest request or surface a stale error.
    await scenario.evaluate(() => { window.workflowFixture.holdLanguage = 'zh-CN'; });
    await setLocale('zh-CN');
    await scenario.waitForFunction(() => typeof window.workflowFixture.releaseLanguage === 'function');
    const syncCalls = await scenario.evaluate(() => window.workflowFixture.calls.filter(c => c.method === 'SetLanguage').length);
    await setLocale('en');
    await scenario.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    assert.equal(await scenario.evaluate(() => window.workflowFixture.calls.filter(c => c.method === 'SetLanguage').length), syncCalls, 'overlapping native language IPC requests');
    await scenario.evaluate(() => window.workflowFixture.rejectHeldLanguage(Error('Stale language failure')));
    await scenario.waitForFunction(target => window.workflowFixture.calls.filter(c => c.method === 'SetLanguage').length > target && window.workflowFixture.nativeLanguage === 'en', syncCalls);
    assert.equal(await scenario.getByText(/Stale language failure/).count(), 0);
    await i18n.dispose();
    await scenario.reload();
    await scenario.waitForFunction(() => document.documentElement.lang === 'en' && window.workflowFixture.nativeLanguage === 'en');
    await scenario.close();

    assert.deepEqual(errors, []);
    console.log('PASS: connect consent + delayed authentication + cancelled waiter, terminal collaboration, history search, draft cancellation, alias exceptions, remember defaults + private-key wording + temporary use, visible storage failure + safe retry, update/forget, rejected-credential opt-out; live i18n feedback + native sync failure/retry + serialized sync');
  } finally {
    if (browser) await browser.close();
    server.kill();
    fs.writeFileSync(path.join(output, 'server.log'), serverLog);
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
