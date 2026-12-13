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
    state.calls.push({ method, args });
    if (method === 'Snapshot') {
      return {
        snapshot: {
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
    if (method === 'PrivacyMappings') {
      const q = args[0] || { offset: 0, limit: 25 };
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
    const page = await browser.newPage({ locale: 'zh-CN', viewport: { width: 1280, height: 860 } });
    page.setDefaultTimeout(8000);
    const errors = [];
    page.on('pageerror', (e) => errors.push(e.message));
    await page.route('**/tests/fixtures/privacy-runtime.ts*', (r) =>
      r.fulfill({ contentType: 'application/javascript', body: runtime }),
    );
    await page.goto('http://127.0.0.1:5198');

    // 1. Bottom footer privacy popover
    const footerBtn = page.getByRole('button', { name: '隐私防护速览', exact: true });
    await footerBtn.waitFor();
    assert.match(await footerBtn.textContent(), /已替换 128/);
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
    await cockpit.getByRole('button', { name: '下一页', exact: true }).click();
    await cockpit.getByText('sx-email-aaaaaaaaaaa3').waitFor();
    assert.equal(await cockpit.getByText('sk-live-secret-fixture-value-0001').count(), 0);

    // Published hits can change while the number of committed aliases stays fixed.
    await cockpit.getByRole('button', { name: '上一页', exact: true }).click();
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
      document.documentElement.dataset.theme = 'light';
    });
    await cockpit.getByText('1,482').waitFor();
    // The current mode must not erase model contributions from earlier in the window.
    await statsDetails.getByText('仅使用规则，模型未启用').waitFor();
    await statsDetails.getByText('模型参与 322 次，其中额外检出 124 次').waitFor();
    await statsDetails.screenshot({path:path.join(output, 'detection-details-light.png')});
    await page.screenshot({ path: path.join(output, '04-cockpit-light-1280.png') });

    await page.setViewportSize({ width: 860, height: 780 });
    await page.evaluate(() => { document.documentElement.dataset.theme = 'dark'; });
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
