// Isolated browser fixture for Privacy Cockpit, Mappings, Airlock & Footer Popover.
const assert = require('node:assert/strict');
const path = require('node:path');
const fs = require('node:fs');
const { spawn } = require('node:child_process');
const { chromium } = require(
  process.env.WINGSH_PLAYWRIGHT_MODULE || 'playwright',
);
const root = path.resolve(__dirname, '../../..');
const output = path.join(root, '.cache/privacy-dashboard');
fs.mkdirSync(output, { recursive: true });

const runtime = `
const hosts = [
  { id: 'h1', name: '生产网关-01', address: '192.0.2.11', port: 22, user: 'ops', policy: 'confirm', production: true, fingerprint: 'SHA256:p1', privacy_enabled: true, privacy_mode: 'rules+model' },
  { id: 'h2', name: '交易库-主', address: '192.0.2.12', port: 22, user: 'ops', policy: 'auto', production: true, fingerprint: 'SHA256:p2', privacy_enabled: true, privacy_mode: 'rules+model' },
];
const state = {
  processId: 'proc-a',
  generation: 2,
  eventSeq: 5,
  sessionHits: 128,
  sessionRestore: 31,
  sessionBlocked: 2,
  activeEntities: 27,
  mappingRows: null,
  modelState: 'ready',
  incomplete: false,
  modelBackend: 'CoreML (automatic compute units)',
  staleGate: null,
  cleared: false,
  calls: [],
  listeners: [],
};
window.privacyDashFixture = state;
state.emit = () => state.listeners.slice().forEach((fn) => fn());

const makeMappings = () => Array.from({ length: 27 }, (_, i) => ({
  alias: 'sx-' + (i === 3 ? 'meta' : i % 3 === 0 ? 'sec' : i % 3 === 1 ? 'ip4p' : 'email') + '-' + 'abcdefghijklmnopqrstuvwxyz234567'[i + 1].padStart(12, 'a'),
  category: i === 3 ? 'host' : i % 3 === 0 ? 'secret' : i % 3 === 1 ? 'network' : 'pii',
  origin_engine: i % 3 === 2 ? 'model' : 'rule',
  hit_count: 10 + i,
  restore_count: i % 2 === 0 ? 3 : 0,
  restricted: i % 3 !== 1,
  hosts: i % 2 === 0 ? ['生产网关-01'] : ['生产网关-01', '交易库-主'],
  host_ids: i % 2 === 0 ? ['h1'] : ['h1', 'h2'],
  ...(i < 3 ? {
    context: {
      before: 'output line ' + (i + 1) + ' starts before ',
      after: ' and ends after sensitive value ' + (i + 1),
      host_id: 'h1',
      channel: 'job_output',
      source_id: i < 2 ? 'job-same-output' : 'job-other-output',
    },
  } : {}),
  hosts_truncated: i === 0,
  last_seen_at: '2026-11-27T08:15:00Z',
}));

function buildDashboard(win) {
  const zero = state.cleared;
  const rule = zero ? 0 : win === 'session' ? 100 : win === '7d' ? 1114 : 80;
  const model = zero ? 0 : win === 'session' ? 24 : win === '7d' ? 322 : 320;
  const joint = zero || win === 'session' ? 0 : win === '7d' ? 198 : 214;
  const custom = zero ? 0 : win === 'session' ? 4 : win === '7d' ? 46 : 7600;
  const total = zero ? 0 : win === 'session' ? state.sessionHits : rule + model + custom;
  const restored = zero ? 0 : win === 'session' ? state.sessionRestore : win === '7d' ? 318 : 1294;
  const blocked = zero ? 0 : win === 'session' ? state.sessionBlocked : win === '7d' ? 9 : 27;
  return {
    stats_generation: state.generation,
    dedup_scope: '仅限本次进程内去重',
    window: win,
    process_id: state.processId,
    generated_at: '2026-11-27T09:00:00Z',
    timezone: 'Asia/Shanghai',
    window_includes: win === 'session' ? '本次启动以来' : win === '7d' ? '含今日，共 7 个本地自然日' : '含今日，共 30 个本地自然日',
    retention_days: 90,
    protected_hosts: 2,
    model_backend: state.modelBackend,
    model_state: state.modelState,
    model_error: state.modelState === 'error' ? '模型检测失败' : '',
    total_hits: total,
    rule_hits: rule,
    model_hits: model - joint,
    model_only_hits: model - joint,
    joint_hits: joint,
    custom_hits: custom,
    total_restored: restored,
    total_blocked: blocked,
    previous_status: win === 'session' ? 'not_applicable' : win === '7d' ? 'available' : 'no_data',
    previous_hits: win === '7d' ? 1256 : 0,
    health: {
      incomplete: state.incomplete,
      status: state.incomplete ? 'degraded' : 'ok',
      last_flush_at: '2026-11-27T08:59:50Z',
      pending_rows: state.incomplete ? 12 : 0,
      error: state.incomplete ? 'sqlite disk busy' : '',
    },
    mapper: { entries: state.activeEntities, limit: 10000, bytes: 18432, max_bytes: 4194304 },
    categories: zero ? [] : [
      { category: 'secret', rule_hits: Math.round(rule * 0.45), model_hits: Math.round(model * 0.23), custom_hits: 0, total_hits: Math.round(rule * 0.45) + Math.round(model * 0.23) },
      { category: 'network', rule_hits: Math.round(rule * 0.45), model_hits: Math.round(model * 0.1), custom_hits: 0, total_hits: Math.round(rule * 0.45) + Math.round(model * 0.1) },
      { category: 'pii', rule_hits: rule - Math.round(rule * 0.9), model_hits: model - Math.round(model * 0.33), custom_hits: 0, total_hits: (rule - Math.round(rule * 0.9)) + (model - Math.round(model * 0.33)) },
      { category: 'custom', rule_hits: 0, model_hits: 0, custom_hits: custom, total_hits: custom },
    ],
    series: zero ? [] : [
      { bucket_start: '2026-11-21T00:00:00+08:00', rule_hits: 140, model_hits: 34, custom_hits: 6, restored: 38, blocked: 1 },
      { bucket_start: '2026-11-22T00:00:00+08:00', rule_hits: 98, model_hits: 26, custom_hits: 4, restored: 24, blocked: 0 },
      { bucket_start: '2026-11-23T00:00:00+08:00', rule_hits: 184, model_hits: 52, custom_hits: 8, restored: 49, blocked: 2 },
      { bucket_start: '2026-11-24T00:00:00+08:00', rule_hits: 226, model_hits: 68, custom_hits: 8, restored: 61, blocked: 1 },
      { bucket_start: '2026-11-25T00:00:00+08:00', rule_hits: 165, model_hits: 41, custom_hits: 6, restored: 42, blocked: 2 },
      { bucket_start: '2026-11-26T00:00:00+08:00', rule_hits: 201, model_hits: 77, custom_hits: 10, restored: 73, blocked: 1 },
      { bucket_start: '2026-11-27T00:00:00+08:00', rule_hits: 100, model_hits: 24, custom_hits: 4, restored: 31, blocked: 2 },
    ],
    hosts: zero ? [] : [
      { host_id: 'h1', host_name: '生产网关-01', deleted: false, hits: Math.round(total * 0.55), restored: Math.round(restored * 0.6), blocked: 5 },
      { host_id: 'h2', host_name: '交易库-主', deleted: false, hits: Math.round(total * 0.35), restored: Math.round(restored * 0.35), blocked: 4 },
      { host_id: 'h-old', host_name: '旧压测机', deleted: true, hits: Math.round(total * 0.1), restored: Math.round(restored * 0.05), blocked: 0 },
    ],
    channels: zero ? [] : [
      { channel: 'job_output', hits: Math.round(total * 0.52) },
      { channel: 'terminal', hits: Math.round(total * 0.24) },
      { channel: 'file_read', hits: Math.round(total * 0.14) },
      { channel: 'report', hits: Math.round(total * 0.06) },
      { channel: 'metadata', hits: Math.round(total * 0.04) },
    ],
    guard_events: zero ? [] : [
      { id: 1, created_at: '2026-11-27T08:42:00Z', host_id: 'h1', host_name: '生产网关-01', reason: 'unsafe_shell_context', channel: 'job_start' },
      { id: 2, created_at: '2026-11-27T08:19:00Z', host_id: 'h2', host_name: '交易库-主', reason: 'cross_host_denied', channel: 'terminal_write' },
    ],
    live_oldest_seq: 1,
    live_latest_seq: state.eventSeq,
    live_events: [
      { seq: state.eventSeq, at: '2026-11-27T08:59:45Z', host_id: 'h1', host_name: '生产网关-01', direction: state.direction ?? 'out', reason: state.direction === 'reject' ? 'cross_host_denied' : '', category: 'secret', engine: 'rule', channel: 'job_output', count: 2 },
    ],
  };
}

export const Events = {
  On: (_, fn) => {
    state.listeners.push(fn);
    return () => { state.listeners = state.listeners.filter((x) => x !== fn); };
  },
};
export const Call = {
  ByName: async (full, ...args) => {
    const method = full.split('.').at(-1);
 if (method === 'SetLanguage') return;
    if (method === 'DecideProjectSecrets') {
      state.decisionCount = (state.decisionCount ?? 0) + 1;
      const { id, action, values, credentials, files, environment, key, type, purpose, version } = args[0];
      if (action === 'create' && type === 'account_password') {
        if (id !== 'w1' || key !== 'BUSINESS_ACCOUNT' || environment !== 'stage-1' || purpose !== '账号认证' || values || files ||
            credentials?.[key]?.username !== 'synthetic-operator' || credentials?.[key]?.password !== 'synthetic-password') throw Error('invalid account create');
        if (state.failAccountSave) throw Error('账号保存失败');
        if (state.deferAccountSave) await new Promise(resolve => { state.finishAccountSave = resolve; });
        state.projectSecrets.entries.push({id:'entryAccount',workspace:id,environment,key,type,purpose,version:1});
        return;
      }
      if (id === 'entryAccount') {
        const entry = state.projectSecrets.entries.find(e => e.id === id);
        if (version !== entry.version || values || files) throw Error('invalid account decision');
        if (action === 'replace' && credentials?.BUSINESS_ACCOUNT?.username === 'synthetic-next-operator' && credentials?.BUSINESS_ACCOUNT?.password === 'synthetic-next-password') entry.version++;
        else if (action === 'policy' && !credentials) entry.policy = args[0].policy;
        else if (action === 'delete' && !credentials) state.projectSecrets.entries = state.projectSecrets.entries.filter(e => e.id !== id);
        else throw Error('invalid account edit');
        return;
      }
      if (id === 'local-only') {
        if (action !== 'save' || values.OPS_PASS !== 'synthetic-local' || files[0] !== 'OPS_CERT' || values.OPS_ACCOUNT ||
            credentials?.OPS_ACCOUNT?.username !== 'synthetic-local-operator' || credentials?.OPS_ACCOUNT?.password !== 'synthetic-local-password') throw Error('invalid local save');
        state.projectSecrets.requests = [];
        return;
      }
      if (action === 'create') {
        if (id !== 'w1' || key !== 'STAGE_KEY' || environment !== 'stage-1' || purpose !== '测试用途') throw Error('invalid create');
        if (type === 'file' && !values && files?.[0] === key) throw Error('未选择文件');
        if (type !== 'text' || files || values?.[key] !== 'synthetic-stage') throw Error('invalid text');
        state.projectSecrets.entries.push({id:'entry2',workspace:id,environment,key,type,purpose,version:1});
        return;
      }
      if (id === 'entry2') {
        const entry = state.projectSecrets.entries.find(e => e.id === id);
        if (version !== entry.version || files || (action !== 'replace' && values)) throw Error('invalid decision');
        if (action === 'replace' && values?.STAGE_KEY === 'synthetic-new') entry.version++;
        else if (action === 'policy') entry.policy = args[0].policy;
        else if (action === 'revoke') entry.locations = [];
        else if (action === 'delete') state.projectSecrets.entries = state.projectSecrets.entries.filter(e => e.id !== id);
        else throw Error('invalid edit');
        return;
      }
      if (id !== 'sreq-test' || action !== 'allow' || values.SHOP_KEY !== 'synthetic-example' || files[0] !== 'SHOP_CERT') throw Error('invalid secret decision');
      if (state.failApproval) throw Error('授权失败');
      state.projectSecrets = {locked: false, entries: [{id:'entry1',workspace:'w1',environment:'production',key:'SHOP_KEY',type:'text',purpose:'测试',version:1}]};
      return;
    }
    if (method === 'PickSSHFile' && args[0] === 'secret_bundle') return '/tmp/synthetic.wingsh';
    if (method === 'ExportSecretBundle') {
      const [workspace, env, selected, password] = args;
      if (workspace !== 'w1' || env !== 'production' || selected.length !== 1 || selected[0].id !== 'entry1' || selected[0].version !== 1 || password !== 'test-passphrase') throw Error('invalid export');
      return selected.length;
    }
    if (method === 'PreviewSecretBundle') {
      if (args[0] !== '/tmp/synthetic.wingsh' || args[1] !== 'test-passphrase') throw Error('invalid preview');
      return {digest:'sealed-id',workspace:'源项目',environment:'production',items:[
        {key:'SHOP_KEY',type:'text',purpose:'测试'},
        {key:'SHOP_CERT',type:'file',purpose:'证书'},
      ]};
    }
    if (method === 'ImportSecretBundle') {
      const [path, password, digest, workspace, env, selected] = args;
      if (path !== '/tmp/synthetic.wingsh' || password !== 'test-passphrase' || digest !== 'sealed-id' || workspace !== 'w1' || env !== 'production' || selected.length !== 2 || selected[0].id !== 'entry1' || selected[0].version !== 1 || selected[1].key !== 'SHOP_CERT' || selected[1].id) throw Error('invalid import');
      return selected.length;
    }
    state.calls.push({ method, args });
    if (method === 'Snapshot') {
      return {
        snapshot: {
          project_secrets: structuredClone(state.projectSecrets),
          pending_workspace_requests: structuredClone(state.workspaceRequests),
          privacy: {
            mode: state.mode ?? 'rules+model',
            scope: 'production',
            alias_ttl_hours: state.aliasTTLHours ?? 12,
            revision: state.privacyRevision ?? 3,
            process_id: state.processId,
            stats_generation: state.generation,
            session_hits: state.cleared ? 0 : state.sessionHits,
            session_restore: state.cleared ? 0 : state.sessionRestore,
            session_blocked: state.cleared ? 0 : state.sessionBlocked,
            active_entities: state.activeEntities,
            event_seq: state.eventSeq,
          },
          hosts,
          workspaces: [{ id: 'w1', name: '核心生产', host_ids: ['h1', 'h2'] }],
          connections: [{ id: 'c1', host_id: 'h1', state: 'ready' }],
          jobs: [],
          pending_approvals: [],
          approval_grants: [],
          trust: [],
          authentication: [],
          deleted_hosts: [],
          sleep_held: false,
        },
        notification_notice: '',
      };
    }
    if (method === 'Terminals') return { items: [] };
    if (method === 'PrivacyStats') {
      if (state.statsError) throw {cause:{code:'TEST_STATS_ERROR', message:'统计读取失败测试'}};
      const win = args[0];
      if (state.staleGate && win === '30d') {
        const snapshotGen = state.generation - 1;
        await state.staleGate;
        const stale = buildDashboard('30d');
        stale.stats_generation = snapshotGen;
        stale.total_hits = 99999;
        return stale;
      }
      return buildDashboard(win);
    }
    if (method === 'ClearPrivacyStats') {
      state.generation++;
      state.cleared = true;
      return;
    }
    if (method === 'AddPrivacyAllowFromAlias') {
      await new Promise(resolve => { state.finishAllow = resolve; });
      return;
    }
    if (method === 'PrivacyMappings') {
      const q = args[0] || { offset: 0, limit: 25 };
      if (state.mappingGates) {
        await new Promise(release => state.mappingGates.push({ offset: q.offset, release }));
      }
      if (q.offset && state.pageGate) await state.pageGate;
      if (q.offset && state.failPage) throw new Error('分页失败');
      let rows = state.mappingRows ?? makeMappings();
      if (q.category) rows = rows.filter((r) => r.category === q.category);
      if (q.host_id === 'h2') rows = rows.filter((r) => r.hosts.includes('交易库-主'));
      const slice = rows.slice(q.offset, q.offset + q.limit);
      return {
        stats_generation: state.generation,
        pagination: 'offset_live',
        process_id: state.processId,
        total: rows.length,
        has_more: q.offset + slice.length < rows.length,
        items: slice,
      };
    }
    if (method === 'RevealPrivacyMapping') {
      return {
        process_id: state.processId,
        stats_generation: state.generation,
        alias: args[0],
        value: 'sk-live-secret-fixture-value-0001',
        length: 33,
        truncated: false,
      };
    }
    if (method === 'AppPrivacy') {
      return { mode: 'rules+model', scope: 'production', host_ids: [], redact_secrets: true, redact_network: true, redact_pii: true, model_score: 0.8, alias_ttl_hours: state.aliasTTLHours ?? 12, allow_terms: [], hide_host_meta: false, custom_terms: ['acme-internal'], revision: state.privacyRevision ?? 3 };
    }
    if (method === 'SaveAppPrivacy') {
      const next = args[0] || {};
      state.aliasTTLHours = next.alias_ttl_hours || 12;
      state.privacyRevision = (state.privacyRevision ?? 3) + 1;
      return { ...next, alias_ttl_hours: state.aliasTTLHours, revision: state.privacyRevision, custom_terms: next.custom_terms || [] };
    }
    if (method === 'PrivacyModelStatus') {
      return { state: 'ready', version: 'v1', download_bytes: 100, installed_bytes: 100, downloaded_bytes: 100, backend: state.modelBackend, cache_bytes: 100 };
    }
    if (method === 'ConnectionSummaries') return [];
    throw Error('Unexpected fixture RPC: ' + method);
  },
};
`;

const server = spawn(
  process.execPath,
  [
    path.join(root, 'frontend/node_modules/vite/bin/vite.js'),
    '--config',
    path.join(__dirname, '../fixtures/privacy-vite.config.mts'),
    '--port',
    '5198',
  ],
  { cwd: root, stdio: ['ignore', 'pipe', 'pipe'] },
);
let ready = false;
let failure;
let log = '';
server.stdout.on('data', (d) => {
  log += d;
  if (d.toString().includes('http://127.0.0.1:5198/')) ready = true;
});
server.stderr.on('data', (d) => { log += d; });
server.on('error', (e) => { failure = e; });
server.on('exit', (c) => { failure = Error('Vite exited ' + c); });
const delay = (ms) => new Promise((r) => setTimeout(r, ms));

(async () => {
  let browser;
  try {
    for (let n = 0; !ready && n < 100; n++) {
      if (failure) throw failure;
      await delay(100);
    }
    assert.ok(ready, log);
    browser = await chromium.launch({
      headless: true,
      args: ['--disable-gpu'],
      ...(process.env.WINGSH_CHROME
        ? { executablePath: process.env.WINGSH_CHROME }
        : {}),
    });
    const page = await browser.newPage({ locale: 'zh-CN', colorScheme: 'dark', viewport: { width: 1280, height: 860 } });
    page.setDefaultTimeout(8000);
    const errors = [];
    page.on('pageerror', (e) => errors.push(e.message));
    await page.route('**/tests/fixtures/privacy-runtime.ts*', (r) =>
      r.fulfill({ contentType: 'application/javascript', body: runtime }),
    );
    await page.goto('http://127.0.0.1:5198');

    // 1. Bottom footer privacy popover
    const footerBtn = page.getByRole('button', { name: /^隐私：.* · 隐私防护速览$/ });
    await footerBtn.waitFor();
    assert.match(await footerBtn.textContent(), /已替换 128/);
    assert.equal(await footerBtn.getAttribute('aria-label'), '隐私：已开启 · 已替换 128 · 隐私防护速览');
    await footerBtn.click();
    const pop = page.getByRole('dialog', { name: '隐私防护速览', exact: true });
    await pop.waitFor();
    await pop.getByText('隐私防护已开启', { exact: true }).waitFor();
    await pop.locator('.pv-pop-big').filter({hasText: /^128$/}).waitFor();
    assert.equal(await pop.getByRole('button').count(), 1);
    await page.screenshot({ path: path.join(output, '01-footer-popover-dark.png') });
    await page.keyboard.press('Escape');
    await page.evaluate(() => {window.privacyDashFixture.statsError = true;});
    await footerBtn.click();
    await pop.getByRole('alert').filter({hasText:'统计读取失败测试'}).waitFor();
    await page.evaluate(() => {window.privacyDashFixture.statsError = false;});
    await pop.getByRole('button', {name:'重试', exact:true}).click();
    await pop.getByRole('alert').waitFor({state:'detached'});
    await page.keyboard.press('Escape');
    await page.evaluate(() => {window.privacyDashFixture.modelState = 'error';});
    await footerBtn.click();
    await pop.getByRole('alert').filter({hasText:'本地模型暂不可用，AI 输出读取受阻'}).waitFor();
    await pop.getByRole('button', {name:'防护设置', exact:true}).waitFor();
    await page.keyboard.press('Escape');
    await page.evaluate(() => {window.privacyDashFixture.modelState = 'ready';});
    await footerBtn.click();
    await pop.getByRole('alert').waitFor({state:'detached'});
    await pop.getByRole('button', { name: '替换明细', exact: true }).click();
    await page.getByRole('tab', { name: '防护总览', exact: true }).click();
    const cockpit = page.locator('.pv-cockpit:not([hidden])');
    await cockpit.waitFor();
    await page.evaluate(() => {
      const fixture = window.privacyDashFixture;
      fixture.failApproval = true;
      fixture.projectSecrets = {locked: false, requests: [{
        id:'sreq-test', caller:'codex', workspace:'w1', environment:'production', host:'h1',
        items:[
          {key:'SHOP_KEY',type:'text',purpose:'接口密钥',target:{kind:'env',path:'/srv/shop/.env',field:'TOKEN'}},
          {key:'SHOP_CERT',type:'file',purpose:'支付证书',target:{kind:'file',path:'/srv/shop/pay.pem'}},
        ],
      }]};
      fixture.emit();
    });
    const approvals = page.getByRole('complementary', {name: 'AI 审批抽屉'});
    const secretDialog = page.getByRole('dialog',{name:'机密写入审批',exact:true});
    const secretInput = secretDialog.getByLabel('SHOP_KEY', {exact:true});
    const secretReview = approvals.getByRole('button',{name:'填写并审阅'});
    await secretReview.waitFor();
    assert.equal(await page.locator('.project-secret-card').count(),0,'incoming secret request opened a form');
    await page.getByRole('button',{name:'AI 待审批（1）',exact:true}).waitFor();
    await page.getByRole('tab', {name:'项目保险库'}).click();
    assert.equal(await page.locator('.project-secrets .project-secret-card, .project-secrets input[type=password]').count(), 0);
    await secretReview.click();
    await secretInput.waitFor();
    const applicant = page.locator('.project-secret-card .ai-caller');
    await page.locator('.project-secret-card').getByText('生产主机', {exact:false}).waitFor();
    assert.equal(await applicant.textContent(), 'Codex');
    await applicant.locator('img').waitFor();
    assert.equal(await applicant.locator('img').evaluate(img => img.decode().then(() => img.naturalWidth > 0)), true);
    for (const [caller, label] of [['unspecified', '未知调用方'], ['claude-code', 'Claude Code'], ['cursor', 'Cursor'], ['opencode', 'OpenCode'], ['antigravity', 'Antigravity'], ['codex', 'Codex']]) {
      await page.evaluate(caller => {
        const fixture = window.privacyDashFixture;
        fixture.projectSecrets.requests[0].caller = caller;
        fixture.emit();
      }, caller);
      await applicant.filter({ hasText: label }).waitFor();
    }
    assert.equal(await secretInput.getAttribute('type'), 'password');
    await secretInput.fill('discard-on-switch');
    await page.evaluate(() => {
      const f = window.privacyDashFixture;
      f.workspaceRequests = [{id:'sreq-test',session_id:'test-session',caller:'codex',directory:'/projects/shop',expires_at:new Date(Date.now()+120000).toISOString()}];
      f.emit();
    });
    await page.locator('[aria-label="AI 待审批（2）"]').waitFor({state:'attached'});
    assert.equal(await secretInput.inputValue(),'discard-on-switch','arrival interrupted an open form');
    await secretInput.press('Control+Enter');
    await secretInput.press('Enter');
    assert.equal(await page.evaluate(()=>window.privacyDashFixture.decisionCount ?? 0),0);
    await page.keyboard.press('Escape');
    await secretDialog.waitFor({state:'detached'});
    assert.equal(await secretInput.count(),0);
    assert.ok(await secretReview.evaluate(el=>el===document.activeElement),'Escape should return focus to the review button');
    await approvals.screenshot({path:path.join(output,'approval-inbox.png')});
    await approvals.getByRole('button',{name:'选择项目'}).click();
    await page.getByRole('dialog',{name:'会话授权'}).getByRole('combobox').waitFor();
    await page.keyboard.press('Escape');
    await secretReview.click();
    assert.equal(await secretInput.inputValue(),'','switching requests retained secret input');
    await page.evaluate(()=>{const f=window.privacyDashFixture; f.workspaceRequests=[]; f.emit()});
    await page.locator('[aria-label="AI 待审批（1）"]').waitFor({state:'attached'});
    assert.equal(await secretDialog.evaluate(el=>el.offsetWidth),780);
    assert.ok(await secretInput.evaluate(el=>el.offsetWidth===el.closest('.access-item').clientWidth));
    await secretDialog.screenshot({path:path.join(output,'secret-approval.png')});
    assert.equal(await secretDialog.locator('.dialog-body').evaluate(el=>el.scrollWidth<=el.clientWidth),true);
    await page.setViewportSize({width:480,height:630});
    const body = secretDialog.locator('.dialog-body');
    const secretFooter = secretDialog.locator('.dialog-foot');
    const footerY = await secretFooter.evaluate(el=>el.offsetTop);
    await body.evaluate(el=>{el.scrollTop=el.scrollHeight});
    assert.ok(await body.evaluate(el=>el.scrollTop>0 && el.scrollWidth<=el.clientWidth));
    assert.equal(await secretFooter.evaluate(el=>el.offsetTop),footerY);
    const note = secretDialog.locator('.access-note');
    assert.ok(await note.evaluate(el=>el.getBoundingClientRect().bottom<=el.closest('[role=dialog]').querySelector('.dialog-foot').getBoundingClientRect().top));
    await secretDialog.screenshot({path:path.join(output,'secret-approval-narrow.png')});
    await page.setViewportSize({width:1280,height:860});
    await secretInput.fill('synthetic-example');
    await secretDialog.getByRole('button', {name:'保存并允许写入'}).click();
    await page.getByRole('alert').filter({hasText:'授权失败'}).waitFor();
    assert.equal(await secretInput.inputValue(), 'synthetic-example');
    await page.evaluate(() => { window.privacyDashFixture.failApproval = false; });
    await page.getByRole('button', {name:'保存并允许写入'}).click();
    await approvals.getByText('没有待处理的申请').waitFor();
    await approvals.getByRole('button',{name:'已处理'}).click();
    await approvals.getByText('已允许写入').waitFor();
    assert.equal(await approvals.getByRole('listitem').count(),1);
    await approvals.getByRole('button',{name:'查看详情'}).click();
    await secretDialog.getByText(/已允许写入/).waitFor();
    assert.equal(await secretDialog.locator('input').count(),0);
    assert.equal(await page.evaluate(() => JSON.stringify(localStorage).includes('synthetic-example') || document.body.innerText.includes('synthetic-example')), false);
    await page.keyboard.press('Escape');
    await approvals.getByRole('button',{name:'收起审批面板'}).click();
    await page.getByRole('button', {name:'SHOP_KEY 的操作'}).waitFor();
    assert.equal(await page.evaluate(() => JSON.stringify(localStorage).includes('synthetic-example') || document.body.innerText.includes('synthetic-example')), false);
    await page.getByRole('button',{name:'导出',exact:true}).click();
    const exportDialog = page.getByRole('dialog',{name:'从项目保险库导出'});
    await exportDialog.getByRole('button',{name:'全选',exact:true}).click();
    await exportDialog.getByLabel('加密口令').fill('test-passphrase');
    await exportDialog.getByLabel('确认口令').fill('wrong-password');
    await exportDialog.getByRole('button',{name:'导出加密文件…'}).click();
    await exportDialog.getByText('两次输入的口令不一致。').waitFor();
    await exportDialog.getByLabel('确认口令').fill('test-passphrase');
    await exportDialog.getByRole('button',{name:'导出加密文件…'}).click();
    await page.getByText('已加密导出 1 项机密。').waitFor();
    await page.getByRole('button',{name:'导入',exact:true}).click();
    const importDialog = page.getByRole('dialog',{name:'导入到项目保险库'});
    await importDialog.getByRole('button',{name:'选择 .wingsh 文件'}).click();
    await importDialog.getByText('synthetic.wingsh').waitFor();
    await importDialog.getByLabel('解密口令').fill('test-passphrase');
    await importDialog.getByRole('button',{name:'解密预览'}).click();
    const conflict = importDialog.getByRole('checkbox',{name:'SHOP_KEY'});
    await conflict.waitFor();
    assert.equal(await conflict.isChecked(),false);
    assert.equal(await importDialog.getByRole('checkbox',{name:'SHOP_CERT'}).isChecked(),true);
    await conflict.check();
    await importDialog.getByLabel('目标环境').fill('staging');
    await importDialog.getByLabel('目标环境').fill('production');
    assert.equal(await conflict.isChecked(),false);
    await conflict.check();
    await importDialog.getByRole('button',{name:'导入并覆盖 1 项'}).click();
    await page.getByText('已导入 2 项机密。未导入使用范围，后续操作按主机和机密策略判断。').waitFor();
    assert.equal(await page.evaluate(() => JSON.stringify(localStorage).includes('test-passphrase') || document.body.innerText.includes('test-passphrase')),false);

    const secrets = page.locator('.project-secrets');
    await page.evaluate(() => {
      const f=window.privacyDashFixture;
      f.projectSecrets.requests=[{id:'local-only',caller:'codex',workspace:'w1',environment:'test',host:'',
        items:[{key:'OPS_PASS',type:'password',purpose:'local password'},{key:'OPS_CERT',type:'certificate',purpose:'certificate'},
          {key:'OPS_ACCOUNT',type:'account_password',purpose:'business account'}]}];
      f.emit();
    });
    await approvals.getByRole('button',{name:/^待处理/}).click();
    await secretReview.click();
    const localDialog=page.getByRole('dialog',{name:'创建机密',exact:true});
    await localDialog.getByLabel('OPS_PASS',{exact:true}).fill('synthetic-local');
    await localDialog.getByLabel('账号',{exact:true}).fill('synthetic-local-operator');
    await localDialog.getByLabel('密码',{exact:true}).fill('synthetic-local-password');
    assert.equal(await localDialog.getByText(/目标主机|写入文件|允许写入/).count(),0);
    await localDialog.getByRole('button',{name:'填写并保存'}).click();
    await localDialog.waitFor({state:'detached'});
    await approvals.getByRole('button',{name:'收起审批面板'}).click();
    const addSecret = secrets.getByRole('button', {name:'新增机密'});
    const editor = page.locator('.secret-editor');
    await addSecret.click();
    const environment = editor.getByLabel('环境名');
    assert.equal(await environment.inputValue(), 'production');
    await environment.fill('stage-1');
    await editor.getByLabel('键名').fill('STAGE_KEY');
    await editor.getByLabel('用途').fill('测试用途');
    const value = editor.getByLabel('机密内容');
    assert.equal(await value.getAttribute('type'), 'password');
    await value.fill('synthetic-stage');
    await page.keyboard.press('Escape');
    await editor.getByRole('button', {name:'继续编辑'}).click();
    assert.equal(await value.inputValue(), 'synthetic-stage');
    assert.equal(await value.evaluate(input => input === document.activeElement), true);
    const kind = editor.getByRole('combobox', {name:'类型'});
    await kind.selectOption('file');
    assert.equal(await value.isVisible(), false);
    await editor.getByRole('button', {name:'选择文件并保存'}).click();
    await editor.getByRole('alert').filter({hasText:'未选择文件'}).waitFor();
    await kind.selectOption('text');
    assert.equal(await value.inputValue(), 'synthetic-stage');
    await editor.getByRole('button', {name:'保存机密'}).click();
    const actions = secrets.getByRole('button', {name:'STAGE_KEY 的操作'});
    await actions.waitFor();
    assert.equal(await secrets.getByLabel('环境').inputValue(), 'stage-1');
    assert.equal(await secrets.getByText('SHOP_KEY').count(), 0);
    await page.evaluate(() => {
      const f = window.privacyDashFixture;
      f.projectSecrets.entries.find(e => e.id === 'entry2').locations = [
        {host:'h1', target:{kind:'env',path:'/srv/staging/.env',field:'TOKEN'}},
      ];
      f.emit();
    });
    await secrets.getByRole('button', {name:'已记住范围 · 1'}).click();
    await secrets.getByText('/srv/staging/.env → TOKEN').waitFor();
    await page.setViewportSize({width:600, height:560});
    assert.equal(await secrets.locator('table').evaluate(table =>
      table.scrollWidth <= table.clientWidth && table.rows[0].cells[4].getBoundingClientRect().right === table.getBoundingClientRect().right
    ), true);
    await page.setViewportSize({width:1280, height:860});
    const editSecret = async name => {
      await actions.click();
      await page.locator('.popover-menu').getByRole('button', {name, exact:true}).click();
      await editor.waitFor();
    };
    await editSecret('审批策略');
    await editor.getByLabel('AI 使用策略').selectOption('confirm');
    await editor.getByRole('button',{name:'保存策略'}).click();
    await secrets.getByRole('button',{name:'始终审批'}).waitFor();
    await editSecret('替换');
    await editor.getByLabel('新机密内容').fill('synthetic-new');
    await editor.getByRole('button', {name:'替换机密'}).click();
    await secrets.getByText('v2', {exact:true}).waitFor();
    await editSecret('撤销已记住的范围');
    await editor.getByRole('button', {name:'撤销已记住的范围'}).click();
    await secrets.getByText('未记住范围', {exact:true}).waitFor();
    await editSecret('删除');
    await editor.getByRole('button', {name:'删除机密'}).click();
    await secrets.getByRole('button', {name:'SHOP_KEY 的操作'}).waitFor();
    await addSecret.click();
    await editor.getByLabel('环境名').fill('stage-1');
    await editor.getByLabel('类型').selectOption('account_password');
    await editor.getByLabel('键名').fill('BUSINESS_ACCOUNT');
    await editor.getByLabel('用途').fill('账号认证');
    await editor.getByLabel('账号', {exact:true}).fill('synthetic-operator');
    const accountPassword = editor.getByLabel('密码', {exact:true});
    assert.equal(await accountPassword.getAttribute('type'), 'password');
    assert.equal(await editor.getByLabel('机密内容').isVisible(), false);
    const decisionsBeforeIncomplete = await page.evaluate(() => window.privacyDashFixture.decisionCount);
    await editor.getByRole('button', {name:'保存机密'}).click();
    assert.equal(await page.evaluate(() => window.privacyDashFixture.decisionCount), decisionsBeforeIncomplete);
    await accountPassword.fill('synthetic-password');
    await page.setViewportSize({width:480,height:630});
    assert.equal(await editor.locator('.dialog-body').evaluate(el => el.scrollWidth <= el.clientWidth), true);
    await editor.screenshot({path:path.join(output,'secret-account-editor.png')});
    await page.setViewportSize({width:1280,height:860});
    await page.evaluate(() => { window.privacyDashFixture.failAccountSave = true; });
    await editor.getByRole('button', {name:'保存机密'}).click();
    await editor.getByRole('alert').filter({hasText:'账号保存失败'}).waitFor();
    assert.equal(await editor.getByLabel('账号', {exact:true}).inputValue(), 'synthetic-operator');
    assert.equal(await accountPassword.inputValue(), 'synthetic-password');
    await page.evaluate(() => {
      window.privacyDashFixture.failAccountSave = false;
      window.privacyDashFixture.deferAccountSave = true;
    });
    await editor.getByRole('button', {name:'保存机密'}).click();
    await page.waitForFunction(() => !!window.privacyDashFixture.finishAccountSave);
    assert.equal(await editor.getByLabel('账号', {exact:true}).isDisabled(), true);
    assert.equal(await accountPassword.isDisabled(), true);
    await page.evaluate(() => window.privacyDashFixture.finishAccountSave());
    const accountActions = secrets.getByRole('button', {name:'BUSINESS_ACCOUNT 的操作'});
    await accountActions.waitFor();
    await secrets.getByText('账号密码', {exact:true}).first().waitFor();
    assert.equal(await page.evaluate(() => /synthetic-(operator|password)/.test(JSON.stringify(localStorage) + document.body.innerText)), false);
    await accountActions.click();
    await page.locator('.popover-menu').getByRole('button', {name:'替换',exact:true}).click();
    assert.equal(await editor.getByLabel('账号', {exact:true}).inputValue(), '');
    assert.equal(await accountPassword.inputValue(), '');
    await editor.getByLabel('账号', {exact:true}).fill('synthetic-next-operator');
    await accountPassword.fill('synthetic-next-password');
    await editor.getByRole('button', {name:'替换机密'}).click();
    await secrets.getByText('v2', {exact:true}).waitFor();
    await accountActions.click();
    await page.locator('.popover-menu').getByRole('button', {name:'审批策略',exact:true}).click();
    await editor.getByLabel('AI 使用策略').selectOption('confirm');
    await editor.getByRole('button', {name:'保存策略'}).click();
    await secrets.getByRole('button', {name:'始终审批'}).waitFor();
    await accountActions.click();
    await page.locator('.popover-menu').getByRole('button', {name:'删除',exact:true}).click();
    await editor.getByRole('button', {name:'删除机密'}).click();
    await accountActions.waitFor({state:'detached'});
    assert.equal(await page.evaluate(() => /synthetic-(next-operator|next-password)/.test(JSON.stringify(localStorage) + document.body.innerText)), false);
    await addSecret.click();
    await editor.getByLabel('键名').fill('DISCARD_ME');
    await editor.getByRole('button', {name:'取消'}).click();
    await editor.getByRole('button', {name:'放弃更改'}).click();
    await editor.waitFor({state:'detached'});
    assert.equal(await addSecret.evaluate(button => button === document.activeElement), true);
    assert.equal(await page.evaluate(() => /synthetic-(stage|new)/.test(JSON.stringify(localStorage) + document.body.innerText)), false);
    await page.getByRole('tab', {name:'防护总览',exact:true}).click();

    assert.equal(await cockpit.locator('.pv-work-status').count(),0);
    assert.equal(await cockpit.locator('.pv-engine-details').count(),0);
    assert.equal(await cockpit.locator('.pv-header').getByText(/Core ML|Go CPU/).count(), 0);
    const statsDetails = cockpit.locator('details').filter({has: page.getByText('识别与内存详情', {exact:true})});
    assert.equal(await statsDetails.getAttribute('open'), null);
    assert.equal(await cockpit.getByRole('meter', {name:'内存映射表水位'}).isVisible(), false);
    await statsDetails.locator('summary').focus();
    await page.keyboard.press('Enter');
    await cockpit.getByRole('meter', {name:'内存映射表水位'}).waitFor();
    await statsDetails.getByText('模型已就绪', {exact:true}).waitFor();
    await statsDetails.getByText('模型参与 322 次，其中额外检出 124 次', {exact:true}).waitFor();
    const labels = statsDetails.locator('.pv-engine-label');
    assert.deepEqual(await labels.locator('strong').allTextContents(), ['1,114 次', '198 次', '124 次']);
    assert.deepEqual(await labels.locator('span.num').allTextContents(), ['77.6%', '13.8%', '8.6%']);
    await statsDetails.getByText('命中 46 次 · 占全部脱敏的 3.1%', {exact:true}).waitFor();
    await statsDetails.locator('summary').click();
    await cockpit.locator('.pv-body').evaluate(el => {el.scrollTop = 0;});


    // 2. Historical data must not launch a packet. Only live events activate the prism.
    const airlock = cockpit.locator('[aria-label="本地脱敏引擎"]');
    assert.equal(await airlock.getAttribute('data-airlock-active'), 'false');
    await cockpit.getByText('1,482').waitFor();
    await cockpit.getByText('+18% 较上期').waitFor();
    await page.screenshot({ path: path.join(output, '02-cockpit-dark-1280.png') });

    assert.equal(await airlock.getByRole('button').count(), 0);
    await airlock.locator('.pv-prism').waitFor();
    assert.equal(await airlock.locator('.pv-lane').count(), 2);
    await airlock.locator('.pv-rest .pv-from-left .pv-roost').waitFor();
    assert.equal(await airlock.locator('.pv-lark animate, .pv-refraction').count(), 0);
    assert.equal(await airlock.locator('.pv-flight').evaluate(el => el.getAnimations().length), 0);
    assert.equal(await airlock.locator('.pv-node.pv-left').innerText(), 'AI Agent');
    const streams = await airlock.locator('.pv-rest .pv-stream').evaluateAll(elements => elements.map(el => {
      const flow = el.getAnimations()[0];
      const positions = [0, .25].map(phase => {
        flow.currentTime = flow.effect.getTiming().duration * phase;
        return getComputedStyle(el).maskPosition;
      });
      const lane = el.parentElement;
      return { moving: positions[0] !== positions[1], reversed: lane.querySelector('.pv-entry').getBoundingClientRect().x > lane.querySelector('.pv-exit').getBoundingClientRect().x };
    }));
    assert.deepEqual(streams, [{moving:true, reversed:false}, {moving:true, reversed:true}]);
    const [resting, stretched] = await airlock.locator('.pv-rest').evaluate(el => {
      const animations = el.querySelector('.pv-lark').getAnimations({subtree:true});
      return [0, .18].map(phase => {
        for (const animation of animations) animation.currentTime = animation.effect.getTiming().duration * phase;
        const feet = el.querySelector('.pv-feet').getBoundingClientRect();
        return { x: feet.x, y: feet.y, wingTop: el.querySelector('.pv-folded-wing').getBoundingClientRect().top };
      });
    });
    assert.ok(stretched.wingTop < resting.wingTop - 5, 'Resting lark must visibly stretch its wing');
    assert.equal(stretched.x, resting.x);
    assert.equal(stretched.y, resting.y);
    for (const direction of ['in', 'reject', 'out']) {
      await page.evaluate(dir => {
        const state = window.privacyDashFixture;
        state.direction = dir;
        state.eventSeq++;
        state.emit();
      }, direction);
      const packet = airlock.locator('.pv-packet');
      await packet.waitFor({state:'attached'});
      const start = direction === 'out' ? 'right' : 'left';
      assert.equal(await packet.locator('.pv-approach.pv-' + start).count(), 1);
      assert.equal(await packet.locator('.pv-from-' + start + ' .pv-lark').count(), 1);
      assert.equal(await packet.locator('.pv-stream:visible').count(), 1);
      const phases = await packet.evaluate(el => {
        const heading = el.querySelector('.pv-heading');
        const prism = el.querySelector('.pv-prism').getBoundingClientRect();
        const animations = el.getAnimations({subtree:true});
        const duration = el.querySelector('.pv-flight').getAnimations()[0].effect.getTiming().duration;
        const lane = el.querySelector(el.dataset.flight === 'out' ? '.pv-lane-out' : '.pv-lane-in');
        return [.26, .55, .74].map(progress => {
          for (const animation of animations) animation.currentTime = duration * progress;
          const bird = heading.getBoundingClientRect();
          const arc = lane.querySelector(progress < .5 ? '.pv-entry' : '.pv-exit');
          const path = arc.querySelector('path');
          const crest = path.getPointAtLength(path.getTotalLength() / 2).matrixTransform(path.getScreenCTM());
          return {
            onCurve: Math.hypot(bird.x + bird.width / 2 - crest.x, bird.y + bird.height / 2 - crest.y) < 1,
            upper: bird.y + bird.height / 2 < prism.y + prism.height / 2,
            lit: Number(getComputedStyle(arc).opacity) > .9,
            side: bird.right < prism.left ? 'left' : bird.left > prism.right ? 'right' : 'center',
            opacity: Number(getComputedStyle(heading).opacity),
            rays: [...el.querySelectorAll('.pv-rays path')].filter(ray => Number(getComputedStyle(ray).opacity) > 0).length,
          };
        });
      });
      assert.equal(phases[0].side, start);
      assert.equal(phases[0].opacity, 1);
      assert.ok(phases[0].onCurve && phases[0].lit, 'Bird must follow the illuminated entry arc');
      assert.equal(phases[0].upper, direction !== 'out');
      assert.equal(phases[1].opacity, 0, 'Bird dissolves at inspection');
      if (direction === 'reject') {
        assert.equal(await packet.locator('.pv-release, .pv-result, .pv-rays').count(), 0);
        assert.equal(phases[2].side, 'left');
        assert.equal(phases[2].lit, false, 'Blocked data must not light the exit');
        assert.equal(await packet.locator('.pv-stream .pv-exit:visible').count(), 0);
        assert.equal(phases[2].opacity, 0, 'Blocked data must not reappear');
      } else {
        assert.equal(phases[1].rays, 3);
        const end = direction === 'out' ? 'left' : 'right';
        assert.equal(phases[2].side, end);
        assert.ok(phases[2].onCurve && phases[2].lit, 'Bird must follow the illuminated exit arc');
        assert.equal(phases[2].upper, direction !== 'out');
        assert.equal(phases[2].opacity, 1);
        assert.equal(await packet.locator('.pv-release.pv-' + end).count(), 1);
      }
      await packet.waitFor({state:'detached'});
    }
    assert.equal(await airlock.getAttribute('data-airlock-active'), 'false');

    // 3. Switch windows: 30d shows no_data baseline honestly; session shows real-time
    await cockpit.getByRole('button', { name: '30 天', exact: true }).click();
    await cockpit.getByText('8,000').waitFor();
    await statsDetails.locator('summary').click();
    await statsDetails.getByText('模型参与 320 次，其中额外检出 106 次').waitFor();
    await statsDetails.getByText('命中 7,600 次 · 占全部脱敏的 95%').waitFor();
    assert.deepEqual(await labels.locator('span.num').allTextContents(), ['20%', '53.5%', '26.5%']);
    await statsDetails.screenshot({path:path.join(output, 'detection-details-custom.png')});
    await statsDetails.locator('summary').click();
    await cockpit.getByText('暂无上期基线').waitFor();
    await cockpit.getByRole('button', { name: '7 天', exact: true }).click();
    await cockpit.getByText('1,482').waitFor();

    // 4. Breakdown tabs: channels shows 按屏幕更新, events shows structured DenyReason labels
    await cockpit.getByRole('tab', { name: '按通道', exact: true }).click();
    await cockpit.getByText('按屏幕更新', { exact: true }).waitFor();
    await cockpit.getByRole('tab', { name: /边界拦截/ }).click();
    await cockpit.getByText('含危险字符').waitFor();
    await cockpit.getByText('跨主机拦截').waitFor();

    // 5. Degraded health.incomplete banner
    await page.evaluate(() => {
      window.privacyDashFixture.incomplete = true;
      window.privacyDashFixture.eventSeq++;
      window.privacyDashFixture.emit();
    });
    await cockpit.getByRole('alert').filter({ hasText: '历史统计写入受限' }).waitFor();
    await page.evaluate(() => {
      window.privacyDashFixture.incomplete = false;
      window.privacyDashFixture.eventSeq++;
      window.privacyDashFixture.emit();
    });
    await cockpit.getByRole('alert').filter({ hasText: '历史统计写入受限' }).waitFor({ state: 'detached' });

    // 6. Mappings tab: pagination + masked default + on-demand reveal + hide + clear on leave + automatic alias management
    await cockpit.getByRole('tab', { name: /替换明细/ }).click();
    await cockpit.getByText('sx-sec-aaaaaaaaaaab').waitFor();
    const outputGroup = cockpit.locator('.pv-map-group');
    await outputGroup.getByText('同一段文本输出', { exact: true }).waitFor();
    assert.equal(await outputGroup.count(), 1);
    assert.equal(await outputGroup.locator('.pv-map-item').count(), 2);
    assert.equal(await outputGroup.locator('.pv-ctx-code').count(), 2);
    assert.equal(await outputGroup.getByRole('button', { name: '查看来源任务', exact: true }).count(), 1);
    const metadataRow = cockpit.locator('.pv-map-item').filter({ hasText: 'sx-meta-aaaaaaaaaaae' });
    await metadataRow.getByText('主机元信息', { exact: true }).waitFor();
    assert.equal(await metadataRow.getByText('凭据与密钥', { exact: true }).count(), 0);
    await metadataRow.getByText('仅来源主机', { exact: true }).waitFor();
    assert.equal(await cockpit.getByRole('button', { name: '重置代号表', exact: true }).count(), 0);
    await cockpit.getByRole('button', { name: '调整过期时长', exact: true }).waitFor();
    assert.equal(await cockpit.getByText('sk-live-secret-fixture-value-0001').count(), 0);
    // Clipboard feedback reflects completion, rejection and API availability.
    const aliasChip = cockpit.locator('.pv-alias-chip').first();
    await page.evaluate(() => Object.defineProperty(navigator, 'clipboard', {
      configurable: true, value: { writeText: () => Promise.reject(new Error('fixture clipboard denied')) },
    }));
    await aliasChip.click();
    await page.getByRole('alert').filter({ hasText: 'fixture clipboard denied' }).waitFor();
    assert.equal(await aliasChip.getByText('已复制', { exact: true }).count(), 0);
    await page.evaluate(() => Object.defineProperty(navigator, 'clipboard', {
      configurable: true, value: { writeText: (text) => new Promise(resolve => {
        window.finishAliasCopy = () => { window.copiedAliasText = text; resolve(); };
      }) },
    }));
    await aliasChip.click();
    await page.waitForFunction(() => typeof window.finishAliasCopy === 'function');
    assert.equal(await aliasChip.getByText('已复制', { exact: true }).count(), 0);
    await page.evaluate(() => window.finishAliasCopy());
    await aliasChip.getByText('已复制', { exact: true }).waitFor();
    assert.equal(await page.evaluate(() => window.copiedAliasText), 'sx-sec-aaaaaaaaaaab');
    await page.evaluate(() => Object.defineProperty(navigator, 'clipboard', { configurable: true, value: undefined }));
    await aliasChip.click();
    await aliasChip.getByText('已复制', { exact: true }).waitFor({ state: 'detached' });
    await cockpit.getByRole('button', { name: '查看原值', exact: true }).first().click();
    await cockpit.getByText('sk-live-secret-fixture-value-0001').waitFor();
    await page.screenshot({ path: path.join(output, '03-mappings-dark-1280.png') });
    await page.evaluate(() => {
      const state = window.privacyDashFixture;
      state.failPage = true;
      state.pageGate = new Promise(resolve => { state.releasePage = resolve; });
    });
    const nextPage = cockpit.getByRole('button', { name: '下一页', exact: true });
    await nextPage.click();
    await cockpit.locator('.pv-pagination button[aria-busy="true"]').waitFor();
    assert.equal(await nextPage.getAttribute('aria-busy'), 'true');
    assert.ok(await nextPage.isDisabled());
    assert.equal(await cockpit.locator('.pv-mappings-wrap button[aria-busy="true"]').count(), 1);
    assert.ok(await cockpit.locator('.pv-mappings-wrap').getByRole('button', {name:'刷新', exact:true}).isDisabled());
    await page.evaluate(() => window.privacyDashFixture.releasePage());
    await cockpit.locator('.pv-mappings-wrap').getByText(/分页失败/).waitFor();
    assert.match(await cockpit.locator('.pv-pagination').innerText(), /1–25/);
    await cockpit.getByText('sx-sec-aaaaaaaaaaab').waitFor();
    await page.evaluate(() => { window.privacyDashFixture.failPage = false; });
    // A live update during navigation must refresh the requested page in either response order.
    for (const first of [0, 1]) {
      await page.evaluate(() => { window.privacyDashFixture.mappingGates = []; });
      await nextPage.click();
      await page.waitForFunction(() => window.privacyDashFixture.mappingGates.length === 1);
      await page.evaluate(() => {
        const state = window.privacyDashFixture;
        state.eventSeq++;
        state.emit();
      });
      await page.waitForFunction(() => window.privacyDashFixture.mappingGates.length >= 2);
      assert.deepEqual(await page.evaluate(() => window.privacyDashFixture.mappingGates.map(g => g.offset)), [25, 25]);
      await page.evaluate(index => window.privacyDashFixture.mappingGates[index].release(), first);
      if (first === 1) await cockpit.getByText('sx-email-aaaaaaaaaaa3').waitFor();
      else assert.equal(await nextPage.getAttribute('aria-busy'), 'true');
      await page.evaluate(index => {
        const state = window.privacyDashFixture;
        state.mappingGates[index].release();
        delete state.mappingGates;
      }, 1 - first);
      await cockpit.getByText('sx-email-aaaaaaaaaaa3').waitFor();
      assert.match(await cockpit.locator('.pv-pagination').innerText(), /26–27/);
      assert.equal(await cockpit.getByText('sk-live-secret-fixture-value-0001').count(), 0);
      await cockpit.getByRole('button', { name: '上一页', exact: true }).click();
      await cockpit.getByText('sx-sec-aaaaaaaaaaab').waitFor();
    }
    const hostScope = cockpit.getByLabel('按主机筛选替换明细');
    await hostScope.selectOption('h1');
    await cockpit.getByRole('button', { name: '加入例外…', exact: true }).first().click();
    await cockpit.getByRole('button', { name: '确认加入例外', exact: true }).click();
    await page.waitForFunction(() => !!window.privacyDashFixture.finishAllow);
    await hostScope.selectOption('h2');
    await cockpit.getByText('sx-ip4p-aaaaaaaaaaac').waitFor();
    const beforeAllow = await page.evaluate(() => {
      const state = window.privacyDashFixture;
      state.finishAllow();
      return state.calls.length;
    });
    await page.waitForFunction(n => window.privacyDashFixture.calls.slice(n).some(c => c.method === 'PrivacyMappings'), beforeAllow);
    await cockpit.locator('.pv-mappings-wrap[aria-busy="false"]').waitFor();
    assert.equal(await page.evaluate(() => window.privacyDashFixture.calls.filter(c => c.method === 'PrivacyMappings').at(-1).args[0].host_id), 'h2');
    assert.equal(await cockpit.getByText('sx-sec-aaaaaaaaaaab').count(), 0);
    await hostScope.selectOption('');
    await cockpit.getByText('sx-sec-aaaaaaaaaaab').waitFor();
    const beforeMappingRefresh = await page.evaluate(() => window.privacyDashFixture.calls.filter((c) => c.method === 'PrivacyMappings').length);
    await page.evaluate(() => {
      window.privacyDashFixture.eventSeq++;
      window.privacyDashFixture.emit();
    });
    await page.waitForFunction((before) => window.privacyDashFixture.calls.filter((c) => c.method === 'PrivacyMappings').length > before, beforeMappingRefresh);

    await page.evaluate(() => {
      window.privacyDashFixture.mappingRows = [];
      window.privacyDashFixture.eventSeq++;
      window.privacyDashFixture.emit();
    });
    await cockpit.getByText('本次启动后暂无已交付给 AI 的替换明细', { exact: true }).waitFor();
    await page.evaluate(() => {
      window.privacyDashFixture.modelState = 'error';
      window.privacyDashFixture.eventSeq++;
      window.privacyDashFixture.emit();
    });
    await cockpit.getByText('本地模型暂不可用，AI 输出读取受阻', { exact: true }).waitFor();
    await cockpit.getByRole('alert').filter({ hasText: '替换明细可能尚未生成' }).waitFor();
    await page.screenshot({ path: path.join(output, 'mappings-model-unavailable.png') });
    await cockpit.getByRole('button', { name: '检查规则与模型', exact: true }).click();
    await cockpit.getByRole('radiogroup', { name: '脱敏模式', exact: true }).waitFor();
    await page.evaluate(() => {
      window.privacyDashFixture.mappingRows = null;
      window.privacyDashFixture.modelState = 'ready';
      window.privacyDashFixture.eventSeq++;
      window.privacyDashFixture.emit();
    });
    await cockpit.getByRole('tab', { name: /替换明细/ }).click();
    await cockpit.getByText('sx-sec-aaaaaaaaaaab').waitFor();

    // 7. Embedded Rules tab: alias TTL selector + dirty guard
    await cockpit.getByRole('tab', { name: '规则与模型', exact: true }).click();
    await cockpit.getByRole('radiogroup', { name: '脱敏模式', exact: true }).waitFor();
    const ttlSelect = cockpit.getByLabel('代号闲置过期时长', { exact: true });
    assert.equal(await ttlSelect.inputValue(), '12');
    await ttlSelect.selectOption('24');
    await cockpit.getByRole('button', { name: '保存更改', exact: true }).click();
    await cockpit.getByText('已保存', { exact: true }).waitFor();
    assert.equal(await page.evaluate(() => window.privacyDashFixture.calls.filter((c) => c.method === 'SaveAppPrivacy').at(-1).args[0].alias_ttl_hours), 24);
    await cockpit.getByRole('radio', { name: '关闭', exact: true }).click();
    await cockpit.getByRole('tab', { name: '防护总览', exact: true }).click();
    await cockpit.getByText('你有尚未保存的隐私设置更改').waitFor();
    await cockpit.getByRole('button', { name: '放弃并关闭', exact: true }).click();
    await cockpit.getByText('1,482').waitFor();

    // 8. Two-step ClearPrivacyStats
    await cockpit.getByRole('button', { name: '清空历史统计', exact: true }).click();
    await cockpit.getByRole('button', { name: '确认清空历史统计', exact: true }).click();
    await cockpit.locator('.pv-hero-num').filter({ hasText: /^0$/ }).waitFor();

    await statsDetails.locator('summary').click();
    await statsDetails.getByText('所选时段暂无自动识别命中').waitFor();
    assert.equal(await statsDetails.locator('.pv-engine-bar').count(), 0);
    await statsDetails.getByText('命中 0 次', {exact:true}).waitFor();

    // 9. Light theme 1280 + Dark 860 responsive overflow check
    await page.evaluate(() => {
      window.privacyDashFixture.cleared = false;
      window.privacyDashFixture.mode = 'rules';
      window.privacyDashFixture.generation++;
      window.privacyDashFixture.eventSeq++;
      window.privacyDashFixture.emit();
    });
    await page.emulateMedia({ colorScheme: 'light' });
    await page.locator('html[data-theme=light]').waitFor();
    await cockpit.getByText('1,482').waitFor();
    // The current mode must not erase model contributions from earlier in the window.
    await statsDetails.getByText('仅使用规则，模型未启用').waitFor();
    await statsDetails.getByText('模型参与 322 次，其中额外检出 124 次').waitFor();
    await statsDetails.screenshot({path:path.join(output, 'detection-details-light.png')});
    await page.screenshot({ path: path.join(output, '04-cockpit-light-1280.png') });

    await page.setViewportSize({ width: 860, height: 780 });
    await page.emulateMedia({ colorScheme: 'dark' });
    await page.locator('html[data-theme=dark]').waitFor();
    await delay(120);
    assert.equal(
      await cockpit.evaluate((el) => el.scrollWidth <= el.clientWidth + 1),
      true,
      'PrivacyCockpit horizontally overflowed at 860px',
    );
    await page.screenshot({ path: path.join(output, '05-cockpit-dark-860.png') });

    // English and reduced-motion layout retain the same hierarchy and qualified copy.
    await page.evaluate(async () => {
      const {useI18nStore} = await import('/src/shared/i18n/store.ts');
      useI18nStore.getState().setLanguageMode('en');
    });
    await page.emulateMedia({reducedMotion:'reduce'});
    await cockpit.getByRole('tab', {name:'Overview', exact:true}).waitFor();
    const englishDetails = cockpit.locator('details').filter({hasText:'Detection & memory details'});
    await englishDetails.getByText('Model matches: 322 · Additional detections: 124').waitFor();
    assert.ok(await englishDetails.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
    await englishDetails.screenshot({path:path.join(output, 'detection-details-english-860.png')});
    await cockpit.locator('[data-airlock-armed="false"]').waitFor();
    assert.equal(await cockpit.locator('.pv-packet, .pv-lark animate').count(), 0);
    assert.equal(await cockpit.locator('.pv-stage').evaluate(el => el.getAnimations({subtree:true}).length), 0);
    await cockpit.locator('.pv-body').evaluate(el => {el.scrollTop = 0;});
    assert.equal(await cockpit.evaluate(el => el.scrollWidth <= el.clientWidth + 1), true);
    await page.screenshot({path:path.join(output, '06-cockpit-english-860.png')});
    await cockpit.getByRole('tab', {name:'Rules & model', exact:true}).click();
    const confidenceNote = cockpit.getByText('Default 80%. A higher threshold yields fewer model matches, potentially reducing false positives but missing more sensitive data. Built-in rules and custom terms apply independently.', {exact:true});
    // The threshold is inside the existing advanced settings disclosure.
    const noteDetails = confidenceNote.locator('xpath=ancestor::details[1]');
    if (await noteDetails.count()) await noteDetails.locator('summary').click();
    await confidenceNote.waitFor();

    assert.deepEqual(errors, []);
    console.log('PASS: privacy cockpit, perched lark, dual curved paths and prism refraction, restore, guard and redaction flights, mappings pagination/reveal, degraded health, clear stats, popover, dark/light 1280/860 layouts');
  } finally {
    await browser?.close();
    server.kill('SIGTERM');
  }
})().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
