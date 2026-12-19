// Isolated browser fixture for SFTP File Manager and Safe Edit.
const assert = require('node:assert/strict');
const path = require('node:path');
const fs = require('node:fs');
const { spawn } = require('node:child_process');
const { chromium } = require(
  process.env.WINGSH_PLAYWRIGHT_MODULE || 'playwright',
);

const root = path.resolve(__dirname, '../../..');
const output = path.join(root, '.cache/sftp-ui');
fs.mkdirSync(output, { recursive: true });

const runtime = `
const hosts = [
  { id: 'h1', name: '文件测试机 A', address: '192.0.2.10', port: 22, user: 'ops', policy: 'confirm', production: false, fingerprint: '' },
];
const dirs = {
  '/home/ops': [
    { name: '.env', path: '/home/ops/.env', type: 'file', size: 32, mode: 0o600, mode_text: '0600', perm_text: '-rw-------', mod_time: '2026-11-29T10:00:00Z' },
    { name: 'configs', path: '/home/ops/configs', type: 'dir', size: 4096, mode: 0o755, mode_text: '0755', perm_text: 'drwxr-xr-x', mod_time: '2026-11-29T11:00:00Z' },
    { name: 'nginx.conf', path: '/home/ops/nginx.conf', type: 'file', size: 128, mode: 0o644, mode_text: '0644', perm_text: '-rw-r--r--', mod_time: '2026-11-29T12:00:00Z' },
    { name: 'archive.tar.gz', path: '/home/ops/archive.tar.gz', type: 'file', size: 13367656, mode: 0o644, mode_text: '0644', perm_text: '-rw-r--r--', mod_time: '2026-11-28T20:05:18Z' },
    { name: 'broken-link', path: '/home/ops/broken-link', type: 'symlink', target: '/nonexistent', target_type: 'broken', size: 0, mode: 0o777, mode_text: '0777', perm_text: 'lrwxrwxrwx', mod_time: '2026-11-29T09:00:00Z' },
  ],
  '/home/ops/configs': [
    { name: 'app.yaml', path: '/home/ops/configs/app.yaml', type: 'file', size: 64, mode: 0o644, mode_text: '0644', perm_text: '-rw-r--r--', mod_time: '2026-11-29T12:30:00Z' },
  ],
};
const jobs = [];
const transfers = new Map();
let seq = 0;
const listeners = new Map();

const f = {
  calls: [],
  listeners,
  hosts,
  dirs,
  transfers,
  fileText: 'worker_processes 1;\\n',
  fileHash: 'a'.repeat(64),
  emit(name, data) {
    const fns = listeners.get(name) || [];
    for (const fn of fns.slice()) fn({ name, data });
  },
  pushTransfer(tr) {
    seq++;
    transfers.set(tr.id, structuredClone(tr));
    f.emit('wingsh:sftp:transfer', { seq, transfer: structuredClone(tr) });
  },
};
window.sftpFixture = f;

Object.defineProperty(navigator, 'clipboard', {
  configurable: true,
  value: { writeText: async (text) => { f.clipboard = text; } },
});

export const Events = {
  On: (name, fn) => {
    const arr = listeners.get(name) || [];
    arr.push(fn);
    listeners.set(name, arr);
    return () => {
      listeners.set(name, (listeners.get(name) || []).filter((x) => x !== fn));
    };
  },
};

export const Call = {
  ByName: async (full, ...args) => {
    const method = full.split('.').at(-1);
 if (method === 'SetLanguage') return;
    f.calls.push({ method, args });
    if (method === 'SnapshotDomains') {
      if (args[0].privacy) return { snapshot: { privacy: { mode: 'off', scope: 'all', revision: 2 }, sleep_held: false } };
      if (args[0].terminals) return { snapshot: { sleep_held: false } };
      throw new Error('unexpected domain: ' + JSON.stringify(args));
    }
    if (method === 'Snapshot') {
      return {
        snapshot: {
          hosts: structuredClone(hosts),
          workspaces: [],
          connections: f.disconnected ? [] : [{ id: f.connectionID || 'c1', host_id: 'h1', state: 'ready', platform: 'linux/amd64' }],
          jobs: structuredClone(jobs),
          pending_approvals: [],
          approval_grants: [],
          trust: [],
          authentication: [],
          deleted_hosts: [],
          privacy: { mode: 'off', scope: 'all', revision: 1 },
          sleep_held: false,
        },
        notification_notice: '',
      };
    }
    if (method === 'Terminals') return f.terminalPages?.shift() || { items: [] };
    if (method === 'FileBackupUsage') return {count: 0, used_bytes: 0, max_bytes: 2147483648};
 if (method === 'FileBackups') return {items:[],total:0};
    if (method === 'Pulse') {
      return {
        state: 'ok',
        sampled_at: '2026-11-30T10:00:00Z',
        text: JSON.stringify({
          kind: 'pulse',
          state: 'ok',
          sampled_at: '2026-11-30T10:00:00Z',
          data: {
            cpu: { usage_percent: 18.5, interval_ms: 100 },
            memory: { total_bytes: 8 * 1024 ** 3, available_bytes: 4 * 1024 ** 3 },
            disk: { mount: '/', total_bytes: 100 * 1024 ** 3, available_bytes: 68 * 1024 ** 3 },
          },
        }),
      };
    }
    if (method === 'OutputLogPolicy') return { retention_days: 30, max_bytes: 2147483648, max_record_bytes: 104857600 };
    if (method === 'SFTPList') {
      if (f.holdDirectory === args[0]?.path) {
        await new Promise((resolve) => { f.releaseDirectory = resolve; });
      }
      if (args[0]?.connection_id === 'c-race') {
        if (args[0]?.path === '/home/ops/configs') {
          throw { cause: { code: 'PERMISSION_DENIED', message: '旧目录权限不足' } };
        }
        if (args[0]?.path === '') {
          await new Promise((resolve, reject) => {
            f.rejectHome = () => reject({ cause: { code: 'CONNECTION_UNAVAILABLE', message: '回退连接中断' } });
          });
        }
      }
      const target = args[0]?.path || f.home || '/home/ops';
      if (target === '/restricted' || target === '/restricted/config.conf') {
        throw { cause: { code: 'PERMISSION_DENIED', message: '目录不允许列举' } };
      }
      if (target === '/home') {
        throw { cause: { code: 'PERMISSION_DENIED', message: '远端权限不足' } };
      }
      return { path: target, home: f.home || '/home/ops', entries: structuredClone(dirs[target] || []), total_seen: (dirs[target] || []).length };
    }
    if (method === 'SFTPMkdir') {
      const p = args[0].path;
      const name = p.split('/').at(-1);
      dirs['/home/ops'].push({ name, path: p, type: 'dir', size: 4096, mode: 0o755, mode_text: '0755', perm_text: 'drwxr-xr-x', mod_time: '2026-11-30T10:00:00Z' });
      dirs[p] = [];
      return;
    }
    if (method === 'SFTPRemove') {
      const p = args[0].path;
      dirs['/home/ops'] = dirs['/home/ops'].filter((e) => e.path !== p);
      return;
    }
    if (method === 'SFTPPickUploadFiles') {
      if (f.deferPicker) return new Promise((resolve, reject) => {
        f.resolvePicker = resolve;
        f.rejectPicker = reject;
      });
      return ['/Users/tester/nginx.conf'];
    }
    if (method === 'SFTPPickUploadDir') return ['/Users/tester/site-dist'][0];
    if (method === 'SFTPPickDownloadDir') return '/Users/tester/Downloads';
    if (method === 'SFTPUploadDir') {
      const tr = {
        id: 'xfer-dir-1',
        version: 2,
        seq: ++seq,
        host_id: 'h1',
        connection_id: 'c1',
        direction: 'upload',
        scope: 'directory',
        local_path: args[0].local_path,
        remote_path: '/home/ops/site-dist',
        file_name: 'site-dist',
        state: 'failed',
        transferred_bytes: 512,
        total_bytes: 512,
        speed_bps: 0,
        total_files: 2,
        completed_files: 1,
        skipped_files: 1,
        failed_files: 1,
        skipped_entries: ['跳过本地符号链接: bad-link'],
        failed_entries: [{ path: 'trap.fifo', code: 'UNSUPPORTED_FILE_TYPE', message: '拒绝上传特殊文件（FIFO/Socket/设备）' }],
        error: { code: 'SFTP_PARTIAL_FAILURE', message: '目录上传部分失败：已完成 1 个，跳过 1 个，失败 1 个' },
        created_at: '2026-11-30T10:05:00Z',
        updated_at: '2026-11-30T10:05:02Z',
      };
      transfers.set(tr.id, structuredClone(tr));
      return structuredClone(tr);
    }
    if (method === 'SFTPDownloadDir') {
      const tr = {
        id: 'xfer-dldir-1',
        version: 2,
        seq: ++seq,
        host_id: 'h1',
        connection_id: 'c1',
        direction: 'download',
        scope: 'directory',
        local_path: '/Users/tester/Downloads/configs',
        remote_path: args[0].remote_path,
        file_name: 'configs',
        state: 'completed',
        transferred_bytes: 64,
        total_bytes: 64,
        speed_bps: 0,
        total_files: 1,
        completed_files: 1,
        created_at: '2026-11-30T10:06:00Z',
        updated_at: '2026-11-30T10:06:01Z',
      };
      transfers.set(tr.id, structuredClone(tr));
      return structuredClone(tr);
    }
    if (method === 'SFTPCommitDrop') {
      const tr = {
        id: 'xfer-drop-1',
        version: 2,
        seq: ++seq,
        host_id: 'h1',
        connection_id: 'c1',
        direction: 'upload',
        scope: 'file',
        local_path: '/Users/tester/dropped.bin',
        remote_path: '/home/ops/dropped.bin',
        file_name: 'dropped.bin',
        state: 'completed',
        transferred_bytes: 1024,
        total_bytes: 1024,
        speed_bps: 0,
        created_at: '2026-11-30T10:07:00Z',
        updated_at: '2026-11-30T10:07:01Z',
      };
      transfers.set(tr.id, structuredClone(tr));
      return { transfers: [structuredClone(tr)], errors: [] };
    }
    if (method === 'SFTPDismissDrop') return;
    if (method === 'SFTPUpload') {
      const tr = {
        id: 'xfer-1',
        version: 2,
        host_id: 'h1',
        connection_id: 'c1',
        direction: 'upload',
        scope: 'file',
        local_path: args[0].local_path,
        remote_path: '/home/ops/nginx.conf',
        file_name: 'nginx.conf',
        state: 'awaiting_conflict',
        transferred_bytes: 0,
        total_bytes: 2048,
        speed_bps: 0,
        conflict: {
          kind: 'exists',
          target_path: '/home/ops/nginx.conf',
          existing_size: 128,
          existing_mode: '0644',
          existing_type: 'file',
          existing_mod_time: '2026-11-29T12:00:00Z',
          supports_posix_rename: true,
        },
        created_at: '2026-11-30T10:01:00Z',
        updated_at: '2026-11-30T10:01:00Z',
      };
      transfers.set(tr.id, structuredClone(tr));
      return structuredClone(tr);
    }
    if (method === 'SFTPResolveConflict') {
      const cur = transfers.get(args[0].transfer_id);
      if (args[0].version !== cur.version) throw Error('version mismatch');
      if (args[0].action === 'overwrite') {
        const next = {
          ...cur,
          version: cur.version + 1,
          state: 'completed',
          conflict: undefined,
          transferred_bytes: cur.total_bytes,
          updated_at: '2026-11-30T10:01:05Z',
        };
        f.pushTransfer(next);
        return structuredClone(next);
      }
      if (args[0].action === 'skip') {
        const next = { ...cur, version: cur.version + 1, state: 'skipped', conflict: undefined };
        f.pushTransfer(next);
        return structuredClone(next);
      }
    }
    if (method === 'SFTPTransfers') {
      if (f.controlTransfers) return f.controlTransfers(args[0]);
      if (f.nextSnapshot) {
        const snap = f.nextSnapshot;
        f.nextSnapshot = null;
        if (snap.seq > seq) seq = snap.seq;
        return structuredClone(snap);
      }
      return { seq, items: Array.from(transfers.values()).map((x) => structuredClone(x)) };
    }
    if (method === 'SFTPClearTransfers') {
      seq++;
      for (const [k, v] of transfers.entries()) {
        if (['completed', 'skipped', 'failed', 'canceled'].includes(v.state)) transfers.delete(k);
      }
      return 1;
    }
    if (method === 'FileRead') {
      if (args[0]?.path === '/restricted/missing.conf') {
        throw { cause: { code: 'NOT_FOUND', message: '文件不存在' } };
      }
      if (args[0]?.path === '/restricted/link.conf') {
        throw { cause: { code: 'PERMISSION_DENIED', message: '拒绝读取符号链接' } };
      }
      return { text: f.fileText, sha256: f.fileHash };
    }
    if (method === 'FileCreate') {
      const job = {
        job_id: 'job-safe-' + (jobs.length + 1),
        name: '安全保存 nginx.conf',
        state: 'succeeded',
        host_id: 'h1',
        connection_id: 'c1',
        caller: 'desktop',
        idempotency_key: args[0].idempotency_key,
        mode: 'exec',
        created_at: '2026-11-30T10:02:00Z',
        updated_at: '2026-11-30T10:02:01Z',
        file_apply: { change_id: 'chg-1', path: args[0].path, size: args[0].text.length, mode: 0o644 },
      };
      f.fileText = args[0].text;
      f.fileHash = 'b'.repeat(64);
      jobs.push(job);
      return structuredClone(job);
    }
    if (method === 'Job') return structuredClone(jobs.find((j) => j.job_id === args[0]));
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
    '5204',
  ],
  { cwd: root, stdio: ['ignore', 'pipe', 'pipe'] },
);

let ready = false;
let failure;
let log = '';
server.stdout.on('data', (d) => {
  log += d;
  if (d.toString().includes('http://127.0.0.1:5204/')) ready = true;
});
server.stderr.on('data', (d) => (log += d));
server.on('error', (e) => (failure = e));
server.on('exit', (c) => (failure = Error('Vite exited ' + c)));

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
    const page = await browser.newPage({ locale: 'zh-CN', viewport: { width: 1280, height: 900 } });
    page.setDefaultTimeout(8000);
    const errors = [];
    page.on('pageerror', (e) => errors.push(e.message));
    await page.route('**/tests/fixtures/privacy-runtime.ts*', (r) =>
      r.fulfill({ contentType: 'application/javascript', body: runtime }),
    );
    await page.goto('http://127.0.0.1:5204');

    // Open host status and verify structured resource metrics.
    await page.getByRole('button', { name: '连接库', exact: true }).click();
    const lib = page.locator('[aria-label="连接库"]:not([hidden])');
    await lib.getByRole('button', { name: '文件测试机 A 更多操作', exact: true }).click();
    await page.locator('.popover-menu').getByRole('button', { name: '服务器状态', exact: true }).click();
    const opsView = page.locator('.host-session-wrap:visible .session-strip');
    await opsView.waitFor();
    // HostPulse must auto-sample on open and render structured CPU / Memory / Disk metrics directly!
    await opsView.getByLabel('服务器资源指标', { exact: true }).waitFor();
    await opsView.getByText('18.5%', { exact: true }).waitFor();
    await opsView.getByText('50.0%', { exact: true }).waitFor();
    await opsView.getByText('32.0%', { exact: true }).waitFor();

    // Switch to the independent 文件 (SFTP) tab.
    await page.locator('.host-session-wrap:not([hidden])').getByRole('tab', { name: '文件', exact: true }).click();
    const filesView = page.locator('[aria-label="文件测试机 A 文件"]');
    await filesView.waitFor();
    await opsView.getByText('18.5%', { exact: true }).waitFor();

    // Permission-denied directory navigation must show target path, login user, and a dismiss button.
    await filesView.getByText('nginx.conf', { exact: true }).waitFor();
    await filesView.getByRole('button', { name: '上级目录', exact: true }).click();
    const errBanner = filesView.getByRole('alert').filter({ hasText: '无法打开 /home：远端权限不足（当前登录账号：ops）' });
    await errBanner.waitFor();
    await errBanner.getByRole('button', { name: '关闭错误提示', exact: true }).click();
    await errBanner.waitFor({ state: 'detached' });

    // File backups modal opens directly from the SFTP toolbar.
    await filesView.getByRole('button', { name: '修改备份', exact: true }).click();
    const backupsModal = page.getByRole('dialog', { name: '文件修改备份 · 文件测试机 A' });
    await backupsModal.getByText('暂无文件备份', { exact: true }).waitFor();
    await backupsModal.getByRole('button', { name: '关闭', exact: true }).click();
    await backupsModal.waitFor({ state: 'detached' });

    // Hidden file .env is hidden by default, shown when toggled.
    assert.equal(await filesView.getByText('.env', { exact: true }).count(), 0);
    await filesView.getByRole('button', { name: '隐藏文件', exact: true }).click();
    await filesView.getByText('.env', { exact: true }).waitFor();

    // Removing the selected row from view must also remove the operation target.
    for (const language of ['zh-CN', 'en']) {
      await page.evaluate(async (mode) => {
        const {useI18nStore} = await import('/src/shared/i18n/store.ts');
        useI18nStore.getState().setLanguageMode(mode);
      }, language);
      const en = language === 'en';
      const selectionView = page.locator('.sftp-shell:visible');
      const actions = selectionView.locator('.sftp-actionbar');
      const filter = selectionView.getByRole('searchbox', {name: en ? 'Filter current directory' : '过滤当前目录'});
      const hidden = selectionView.getByRole('button', {name: en ? 'Hidden files' : '隐藏文件', exact: true});
      const assertNoTarget = async () => {
        for (const name of en ? ['Download', 'Safe edit', 'Delete'] : ['下载', '安全编辑', '删除']) {
          assert.equal(await actions.getByRole('button', {name, exact: true}).isDisabled(), true, name + ' retained a hidden target');
        }
        assert.equal(await selectionView.locator('.sftp-row.selected').count(), 0);
      };
      await selectionView.getByRole('row').filter({has: page.getByText('.env', {exact: true})}).click();
      assert.equal(await actions.getByRole('button', {name: en ? 'Delete' : '删除', exact: true}).isEnabled(), true);
      await hidden.click();
      await assertNoTarget();
      await hidden.click();
      await assertNoTarget();
      await selectionView.getByRole('row').filter({has: page.getByText('nginx.conf', {exact: true})}).click();
      await filter.fill('archive');
      await assertNoTarget();
      await filter.fill('');
      await assertNoTarget();
    }
    await page.evaluate(async () => {
      const {useI18nStore} = await import('/src/shared/i18n/store.ts');
      useI18nStore.getState().setLanguageMode('zh-CN');
    });

    // >256 KiB archive.tar.gz must have safe edit button disabled.
    const bigEditBtn = filesView.getByRole('button', { name: '安全编辑 archive.tar.gz', exact: true });
    assert.equal(await bigEditBtn.isDisabled(), true, '>256 KiB file must not allow safe edit');

    // Selection must preserve row geometry so the second click stays on the same entry.
    const stableBrowser = page.locator('.sftp-shell:visible');
    const fileRow = stableBrowser.getByRole('row').filter({has: page.getByText('nginx.conf', {exact:true})});
    const archiveRow = stableBrowser.getByRole('row').filter({has: page.getByText('archive.tar.gz', {exact:true})});
    for (const language of ['zh-CN', 'en']) {
      await page.evaluate(async (mode) => {
        const {useI18nStore} = await import('/src/shared/i18n/store.ts');
        useI18nStore.getState().setLanguageMode(mode);
      }, language);
      for (const width of [1280, 1000, 860]) {
        await page.setViewportSize({width, height:900});
        if (width < 960) {
          await page.waitForFunction(() => document.querySelector('.sidebar')?.getBoundingClientRect().width === 0);
        }
        await archiveRow.click();
        const before = await fileRow.boundingBox();
        await fileRow.click();
        const after = await fileRow.boundingBox();
        assert.equal(after.y, before.y, `Selection moved rows at ${width}px (${language})`);
        assert.equal(await stableBrowser.evaluate(el => el.scrollWidth <= el.clientWidth + 1), true);
        await stableBrowser.getByRole('row').filter({has: page.getByText('broken-link', {exact:true})}).click();
        await fileRow.getByText('nginx.conf', {exact:true}).dblclick();
        const dialog = page.getByRole('dialog', {name:language === 'en' ? 'Safe edit' : '安全编辑', exact:true});
        await dialog.getByRole('textbox', {name:language === 'en' ? 'Safe edit file content' : '安全编辑文件内容', exact:true}).waitFor();
        if (width === 860) await page.screenshot({path:path.join(output, `sftp-safe-edit-${language}-860.png`)});
        await dialog.getByRole('button', {name:language === 'en' ? 'Close' : '关闭', exact:true}).click();
        await dialog.waitFor({state:'detached'});
        await stableBrowser.getByText('configs', {exact:true}).dblclick();
        await stableBrowser.getByText('app.yaml', {exact:true}).waitFor();
        await stableBrowser.getByRole('button', {name:language === 'en' ? 'Parent directory' : '上级目录', exact:true}).click();
        await fileRow.waitFor();
      }
    }
    await page.evaluate(async () => {
      const {useI18nStore} = await import('/src/shared/i18n/store.ts');
      useI18nStore.getState().setLanguageMode('zh-CN');
    });
    await page.setViewportSize({width:1280, height:900});
    assert.equal(await filesView.locator('.sftp-actionbar').getByRole('button', {name:'删除', exact:true}).isDisabled(), true);

    // Double-click nginx.conf opens Safe Edit modal, protects unsaved draft, and saves with diff.
    await filesView.getByText('nginx.conf', { exact: true }).dblclick();
    const safeModal = page.getByRole('dialog', { name: '安全编辑' });
    await safeModal.waitFor();
    const editor = safeModal.getByLabel('安全编辑文件内容', { exact: true });
    assert.equal(await editor.inputValue(), 'worker_processes 1;\n');
    await editor.fill('worker_processes auto;\n');
    await safeModal.getByLabel('安全编辑修改对比', { exact: true }).waitFor();

    // Attempting to close with unsaved draft prompts discard confirmation instead of closing.
    await safeModal.getByRole('button', { name: '关闭', exact: true }).click();
    await safeModal.getByText(/确定要放弃草稿并关闭/).waitFor();
    await safeModal.getByRole('button', { name: '继续编辑', exact: true }).click();
    assert.equal(await editor.inputValue(), 'worker_processes auto;\n');

    // Save safely through FileCreate.
    await safeModal.getByRole('button', { name: '安全保存到服务器', exact: true }).click();
    await safeModal.getByText(/自动留存本地加密备份/).waitFor();
    await safeModal.getByRole('button', { name: '关闭', exact: true }).click();
    await safeModal.waitFor({ state: 'detached' });

    // Safe edit consistently shows SFTP hash verification and local backup guidance.
    await filesView.getByText('nginx.conf', { exact: true }).dblclick();
    await safeModal.waitFor();
    await safeModal.getByText(/保存前会自动校验远端文件是否有改动/).waitFor();
    await editor.fill('worker_processes 4;\n');
    assert.equal(await editor.evaluate(el => el.readOnly), false);
    const safeSave = safeModal.getByRole('button', { name: '安全保存到服务器', exact: true });
    assert.equal(await safeSave.isDisabled(), false);
    await page.screenshot({ path: path.join(output, 'sftp-safe-edit.png') });
    await safeSave.click();
    await safeModal.getByText(/自动留存本地加密备份/).waitFor();
    assert.equal(await editor.inputValue(), 'worker_processes 4;\n');
    await safeModal.getByRole('button', { name: '关闭', exact: true }).click();
    await safeModal.waitFor({ state: 'detached' });

    // Create a new folder via Mkdir modal.
    await filesView.getByRole('button', { name: '新建文件夹', exact: true }).click();
    const mkdirModal = page.getByRole('dialog', { name: '新建远端文件夹' });
    await mkdirModal.getByLabel('文件夹名称', { exact: true }).fill('releases');
    await mkdirModal.getByRole('button', { name: '创建', exact: true }).click();
    await mkdirModal.waitFor({ state: 'detached' });
    await filesView.getByText('releases', { exact: true }).waitFor();

    // Pending native picker prevents duplicate dialogs; cancellation does not enqueue uploads.
    await page.evaluate(() => { window.sftpFixture.deferPicker = true; });
    const upload = filesView.getByRole('button', { name: '上传文件', exact: true });
    const beforePick = await page.evaluate(() => window.sftpFixture.calls.length);
    await upload.click();
    await filesView.getByText('正在选择文件…', { exact: true }).waitFor();
    assert.equal(await upload.isDisabled(), true);
    assert.equal(await filesView.getByRole('button', { name: '上传文件夹', exact: true }).isDisabled(), true);
    await upload.evaluate(el => el.click());
    assert.equal(await page.evaluate(start => window.sftpFixture.calls.slice(start).filter(c => c.method === 'SFTPPickUploadFiles').length, beforePick), 1);
    await page.evaluate(() => window.sftpFixture.resolvePicker([]));
    await filesView.getByText('上传文件', { exact: true }).waitFor();
    assert.equal(await upload.isEnabled(), true);
    assert.equal(await page.evaluate(start => window.sftpFixture.calls.slice(start).filter(c => c.method === 'SFTPUpload').length, beforePick), 0);

    // Picker failures restore the action and surface the actual error.
    await upload.click();
    await filesView.getByText('正在选择文件…', { exact: true }).waitFor();
    await page.evaluate(() => window.sftpFixture.rejectPicker(new Error('native picker failed')));
    await page.getByText('选择上传文件失败：native picker failed', { exact: true }).waitFor();
    assert.equal(await upload.isEnabled(), true);
    await page.evaluate(() => { window.sftpFixture.deferPicker = false; });

    // Trigger upload -> opens Conflict modal with explicit no-backup warning -> resolve overwrite.
    await filesView.getByRole('button', { name: '上传文件', exact: true }).click();
    const conflictModal = page.getByRole('dialog', { name: '目标文件已存在' });
    await conflictModal.waitFor();
    const counts = filesView.locator('.sftp-drawer-counts');
    await counts.getByText('1 待确认', { exact: true }).waitFor();
    assert.equal(await counts.getByText(/进行中/).count(), 0, 'a conflict cannot count as an active transfer');
    await conflictModal.getByText(/不会写入本地加密备份/).waitFor();
    await conflictModal.getByRole('button', { name: '覆盖原文件', exact: true }).click();
    await conflictModal.waitFor({ state: 'detached' });

    // Transfer drawer shows completed transfer; stale lower-version event must be ignored!
    const drawer = filesView.getByLabel('SFTP 传输队列', { exact: true });
    await drawer.getByText('已完成', { exact: true }).waitFor();
    await page.evaluate(() => {
      window.sftpFixture.emit('wingsh:sftp:transfer', {
        seq: 5,
        transfer: {
          id: 'xfer-1',
          version: 1, // stale lower version!
          host_id: 'h1',
          connection_id: 'c1',
          direction: 'upload',
          scope: 'file',
          local_path: '/Users/tester/nginx.conf',
          remote_path: '/home/ops/nginx.conf',
          file_name: 'nginx.conf',
          state: 'running',
          transferred_bytes: 100,
          total_bytes: 2048,
          speed_bps: 100,
          created_at: '2026-11-30T10:01:00Z',
          updated_at: '2026-11-30T10:01:00Z',
        },
      });
    });
    await delay(100);
    assert.equal(await drawer.getByText('已完成', { exact: true }).count(), 1, 'stale lower-version event must not overwrite completed state');

    // Verify failed event never displays completed badge and offers retry.
    await page.evaluate(() => {
      window.sftpFixture.pushTransfer({
        id: 'xfer-fail',
        version: 1,
        host_id: 'h1',
        connection_id: 'c1',
        direction: 'download',
        scope: 'file',
        local_path: '/tmp/a.bin',
        remote_path: '/home/ops/archive.tar.gz',
        file_name: 'archive.tar.gz',
        state: 'failed',
        transferred_bytes: 1024,
        total_bytes: 13367656,
        speed_bps: 0,
        error: { code: 'CHANNEL_QUEUE_TIMEOUT', message: '等待 SSH 通道超时' },
        created_at: '2026-11-30T10:03:00Z',
        updated_at: '2026-11-30T10:03:05Z',
      });
    });
    await drawer.getByText('等待 SSH 通道超时', { exact: true }).waitFor();
    await drawer.getByRole('group', {name:'archive.tar.gz 传输操作'}).getByRole('button', { name: '重试', exact: true }).waitFor();

    // Verify stale snapshot (seq=10) does NOT delete a newer event task (seq=11).
    await page.evaluate(() => {
      window.sftpFixture.emit('wingsh:sftp:transfer', {
        seq: 11,
        transfer: {
          id: 'xfer-new-seq11',
          version: 1,
          seq: 11,
          host_id: 'h1',
          connection_id: 'c1',
          direction: 'upload',
          scope: 'file',
          local_path: '/tmp/fresh.txt',
          remote_path: '/home/ops/fresh.txt',
          file_name: 'fresh.txt',
          state: 'running',
          transferred_bytes: 512,
          total_bytes: 1024,
          speed_bps: 512,
          created_at: '2026-11-30T10:04:00Z',
          updated_at: '2026-11-30T10:04:00Z',
        },
      });
      window.sftpFixture.nextSnapshot = { seq: 10, items: [] };
    });
    await drawer.getByText('fresh.txt', { exact: true }).waitFor();
    await drawer.getByRole('button', { name: '刷新状态', exact: true }).click();
    await delay(100);
    assert.equal(
      await drawer.getByText('fresh.txt', { exact: true }).count(),
      1,
      'stale seq=10 snapshot must NOT delete newer seq=11 transfer',
    );

    // Verify cleared record (snapshot seq=12) is NOT resurrected by late seq=11 event or stale seq=11 snapshot.
    await page.evaluate(() => {
      window.sftpFixture.nextSnapshot = { seq: 12, items: [] };
    });
    await drawer.getByRole('button', { name: '刷新状态', exact: true }).click();
    await page.waitForFunction(() => !document.body.innerText.includes('fresh.txt'));
    await page.evaluate(() => {
      window.sftpFixture.emit('wingsh:sftp:transfer', {
        seq: 11,
        transfer: {
          id: 'xfer-new-seq11',
          version: 2,
          seq: 11,
          host_id: 'h1',
          connection_id: 'c1',
          direction: 'upload',
          scope: 'file',
          local_path: '/tmp/fresh.txt',
          remote_path: '/home/ops/fresh.txt',
          file_name: 'fresh.txt',
          state: 'completed',
          transferred_bytes: 1024,
          total_bytes: 1024,
          speed_bps: 0,
          created_at: '2026-11-30T10:04:00Z',
          updated_at: '2026-11-30T10:04:01Z',
        },
      });
    });
    await delay(100);
    assert.equal(
      await filesView.getByText('fresh.txt', { exact: true }).count(),
      0,
      'late seq=11 event must NOT resurrect record cleared at seq=12',
    );

    // Verify data-file-drop-target attributes exist ONLY on active SFTP table and carry frozen target metadata.
    const dropTarget = filesView.locator('[data-file-drop-target="sftp-dir"]');
    assert.equal(await dropTarget.count(), 1, 'visible SFTP file table must declare data-file-drop-target');
    assert.equal(await dropTarget.getAttribute('data-sftp-host-id'), 'h1');
    assert.equal(await dropTarget.getAttribute('data-sftp-connection-id'), 'c1');
    assert.equal(await dropTarget.getAttribute('data-sftp-remote-dir'), '/home/ops');

    // Directory upload shows partial-failure skipped/failed details drawer.
    await filesView.getByRole('button', { name: '上传文件夹', exact: true }).click();
    await drawer.getByText('site-dist', { exact: true }).waitFor();
    await drawer.getByRole('button', { name: /查看跳过与失败明细/ }).click();
    await drawer.getByText(/trap\.fifo/).waitFor();
    const detailsEnd=drawer.getByText(/bad-link/);
    await detailsEnd.waitFor();
    assert.equal(await drawer.getByRole('button',{name:/收起明细/}).getAttribute('aria-expanded'),'true');
    await detailsEnd.scrollIntoViewIfNeeded();
    await drawer.screenshot({path:path.join(output,'transfer-details.png'),animations:'disabled'});
    assert.ok(await drawer.locator('.sftp-drawer-list').evaluate(el=>el.scrollWidth<=el.clientWidth));

    // Directory download from row action.
    await filesView.getByRole('button', { name: '下载 configs', exact: true }).click();
    await drawer.getByText('configs', { exact: true }).waitFor();

    // Recursive delete confirmation checkbox passes recursive: true.
    await filesView.getByText('releases', { exact: true }).click();
    await filesView.getByRole('button', { name: '删除', exact: true }).click();
    const delModal = page.getByRole('dialog', { name: '确认删除远端条目' });
    await delModal.waitFor();
    // While modal is open, drop target must be stripped so drops onto modals cannot trigger uploads!
    assert.equal(
      await filesView.locator('[data-file-drop-target="sftp-dir"]').count(),
      0,
      'drop target must be removed while a modal dialog is open',
    );
    await delModal.getByLabel(/递归删除整个目录/).check();
    await delModal.getByRole('button', { name: '确认删除', exact: true }).click();
    await delModal.waitFor({ state: 'detached' });
    const removeCall = await page.evaluate(() =>
      window.sftpFixture.calls.filter((c) => c.method === 'SFTPRemove').at(-1),
    );
    assert.equal(removeCall.args[0].recursive, true, 'recursive delete checkbox must send recursive=true');

    // Native drop strips drop target while confirmation modal is open, and dismiss calls SFTPDismissDrop.
    await page.evaluate(() => {
      window.sftpFixture.emit('wingsh:sftp:dropped', {
        drop_id: 'drop-dismiss-1',
        window_name: 'main',
        host_id: 'h1',
        connection_id: 'c1',
        remote_dir: '/home/ops',
        items: [
          { local_path: '/Users/tester/cancel-me.bin', name: 'cancel-me.bin', kind: 'file', size: 128, supported: true },
        ],
        created_at: '2026-11-30T10:06:30Z',
      });
    });
    const dismissModal = page.getByRole('dialog', { name: '确认拖放上传' });
    await dismissModal.waitFor();
    assert.equal(
      await filesView.locator('[data-file-drop-target="sftp-dir"]').count(),
      0,
      'drop target must be removed while drop confirmation modal is open',
    );
    await dismissModal.getByRole('button', { name: '取消', exact: true }).click();
    await dismissModal.waitFor({ state: 'detached' });

    // Navigate completely away to Connection Library (outside the host session!) before the frozen drop event arrives:
    // the global SFTPDropConfirmModal must still display and commit strictly to frozen Host A /home/ops!
    await page.getByRole('button', { name: '连接库', exact: true }).click();
    await page.locator('div[aria-label="连接库"]:not([hidden])').waitFor();
    assert.equal(
      await page.locator('[data-file-drop-target="sftp-dir"]').count(),
      0,
      'hidden SFTP view must NOT keep data-file-drop-target active when Connection Library is shown',
    );
    await page.evaluate(() => {
      window.sftpFixture.emit('wingsh:sftp:dropped', {
        drop_id: 'drop-frozen-1',
        window_name: 'main',
        host_id: 'h1',
        connection_id: 'c1',
        remote_dir: '/home/ops',
        items: [
          { local_path: '/Users/tester/dropped.bin', name: 'dropped.bin', kind: 'file', size: 1024, supported: true },
          { local_path: '/Users/tester/skip-sym', name: 'skip-sym', kind: 'symlink', size: 0, supported: false, reason: '跳过符号链接（不跟随上传）' },
        ],
        created_at: '2026-11-30T10:07:00Z',
      });
    });
    const dropModal = page.getByRole('dialog', { name: '确认拖放上传' });
    await dropModal.waitFor();
    await dropModal.getByText('文件测试机 A').first().waitFor();
    await dropModal.getByText('/home/ops', { exact: true }).waitFor();
    await dropModal.getByText('跳过符号链接（不跟随上传）').waitFor();
    await dropModal.getByRole('button', { name: '上传到「文件测试机 A」', exact: true }).click();
    await dropModal.waitFor({ state: 'detached' });
    const commitDropCall = await page.evaluate(() =>
      window.sftpFixture.calls.filter((c) => c.method === 'SFTPCommitDrop').at(-1),
    );
    assert.equal(commitDropCall.args[0], 'drop-frozen-1');
    // Switch back to the host session Files tab so the screenshot captures the full SFTP workspace.
    await page.getByRole('tab', { name: /文件测试机 A/ }).click();
    await filesView.waitFor();
    await drawer.getByText('dropped.bin', { exact: true }).waitFor();

    // A known file remains editable even when its parent directory cannot be listed.
    const navigate = async (target) => {
      await filesView.getByRole('button', { name: '手动输入路径', exact: true }).click();
      await filesView.getByLabel('远端目录路径', { exact: true }).fill(target);
      await filesView.getByLabel('远端目录路径', { exact: true }).press('Enter');
    };
    await navigate('/restricted');
    await filesView.getByRole('alert').filter({ hasText: '无法打开 /restricted' }).waitFor();
    await filesView.getByRole('button', { name: '按路径打开', exact: true }).click();
    const openPath = page.getByRole('dialog', { name: '按路径打开文件', exact: true });
    const filePathInput = openPath.getByLabel('远端文件绝对路径', { exact: true });
    await filePathInput.fill('relative.conf');
    await openPath.getByRole('button', { name: '打开文件', exact: true }).click();
    await openPath.getByRole('alert').filter({ hasText: '绝对路径' }).waitFor();
    const knownPath = '/restricted/config with spaces.conf ';
    const listCount = await page.evaluate(() => window.sftpFixture.calls.filter(c => c.method === 'SFTPList').length);
    await filePathInput.fill(knownPath);
    await page.screenshot({ path: path.join(output, 'sftp-open-path.png') });
    await page.setViewportSize({ width: 1024, height: 768 });
    await page.screenshot({ path: path.join(output, 'sftp-open-path-1024.png') });
    await page.setViewportSize({ width: 1280, height: 900 });
    await filePathInput.press('Enter');
    await safeModal.waitFor();
    await editor.waitFor();
    assert.equal(await page.evaluate(() => window.sftpFixture.calls.filter(c => c.method === 'SFTPList').length), listCount, 'opening a file must not require listing its parent');
    assert.equal(await page.evaluate(() => window.sftpFixture.calls.filter(c => c.method === 'FileRead').at(-1).args[0].path), knownPath);
    await editor.fill('known_path=true\n');
    await safeModal.getByRole('button', { name: '安全保存到服务器', exact: true }).click();
    await safeModal.getByText('已保存到服务器，并自动留存本地加密备份。', { exact: true }).waitFor();
    assert.equal(await page.evaluate(() => window.sftpFixture.calls.filter(c => c.method === 'FileCreate').at(-1).args[0].path), knownPath);
    await safeModal.getByRole('button', { name: '关闭', exact: true }).click();
    await safeModal.waitFor({ state: 'detached' });
    // Backend read failures remain visible; the path entry does not bypass safe reading.
    for (const [remotePath, message] of [['/restricted/missing.conf', '文件不存在'], ['/restricted/link.conf', '拒绝读取符号链接']]) {
      await filesView.getByRole('button', { name: '按路径打开', exact: true }).click();
      await filePathInput.fill(remotePath);
      await filePathInput.press('Enter');
      await safeModal.getByRole('alert').filter({ hasText: message }).waitFor();
      assert.equal(await editor.count(), 0);
      await safeModal.getByRole('button', { name: '关闭', exact: true }).click();
      await safeModal.waitFor({ state: 'detached' });
    }

    // An old home fallback failure must not overwrite a newer successful navigation.
    await navigate('/home/ops/configs');
    await filesView.getByText('app.yaml', { exact: true }).waitFor();
    await page.evaluate(() => {
      const f = window.sftpFixture;
      f.connectionID = 'c-race';
      f.emit('wingsh:changed', {});
    });
    await page.waitForFunction(() => Boolean(window.sftpFixture.rejectHome));
    await navigate('/safe');
    await filesView.getByRole('navigation', { name: '远端路径面包屑' }).getByRole('button', { name: 'safe', exact: true }).waitFor();
    await page.evaluate(async () => {
      window.sftpFixture.rejectHome();
      await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
    });
    assert.equal(await filesView.locator('.sftp-error-banner').count(), 0, 'late fallback error replaced successful navigation');

    // Updating user and ready connection in one snapshot must request the new home.
    await page.evaluate(() => {
      const f = window.sftpFixture;
      f.hosts[0].user = 'newops';
      f.home = '/home/newops';
      f.connectionID = 'c-new';
      f.emit('wingsh:changed', {});
    });
    await filesView.getByRole('navigation', { name: '远端路径面包屑' }).getByRole('button', { name: 'newops', exact: true }).waitFor();
    const accountCalls = await page.evaluate(() => window.sftpFixture.calls.filter(c => c.method === 'SFTPList' && c.args[0].connection_id === 'c-new'));
    assert.equal(accountCalls[0].args[0].path, '', 'new account reused previous path');
    assert.equal(await filesView.getByRole('button', { name: '后退', exact: true }).isDisabled(), true, 'new account kept previous directory history');

    // A hidden/disconnected account change also invalidates an outstanding old read.
    await page.evaluate(() => { window.sftpFixture.holdDirectory = '/late-old'; });
    await navigate('/late-old');
    await page.waitForFunction(() => Boolean(window.sftpFixture.releaseDirectory));
    await page.getByRole('button', { name: '连接库', exact: true }).click();
    await filesView.waitFor({ state: 'hidden' });
    await page.evaluate(() => {
      const f = window.sftpFixture;
      f.disconnected = true;
      f.hosts[0].user = 'third';
      f.home = '/home/third';
      f.emit('wingsh:changed', {});
    });
    await page.waitForFunction(async () => {
      const { useCoreDataStore } = await import('/src/app/state/coreStore.tsx');
      return useCoreDataStore.getState().snapshot?.hosts[0]?.user === 'third';
    });
    await page.evaluate(async () => {
      window.sftpFixture.releaseDirectory();
      await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
    });
    await page.evaluate(() => {
      const f = window.sftpFixture;
      f.disconnected = false;
      f.connectionID = 'c-third';
      f.emit('wingsh:changed', {});
    });
    await page.getByRole('button', { name: '会话', exact: true }).click();
    await filesView.getByRole('navigation', { name: '远端路径面包屑' }).getByRole('button', { name: 'third', exact: true }).waitFor();
    const hiddenAccountCalls = await page.evaluate(() => window.sftpFixture.calls.filter(c => c.method === 'SFTPList' && c.args[0].connection_id === 'c-third'));
    assert.equal(hiddenAccountCalls[0].args[0].path, '', 'late hidden request restored the old account path');
    assert.equal(await filesView.getByRole('button', { name: '后退', exact: true }).isDisabled(), true);

    await page.screenshot({ path: path.join(output, 'sftp-file-browser.png') });
    // F04: a second gap opens before the first repair has returned.
    const repair = await page.evaluate(async () => {
      const { useSFTPTransferStore: store } = await import('/src/features/sftp/sftpStore.ts');
      const f = window.sftpFixture;
      const tick = () => new Promise(resolve => setTimeout(resolve, 0));
      store.getState().resetForTests();
      const transfer = (seq, id, state = 'running') => ({ seq, id, version: seq, host_id: 'other',
        direction: 'upload', scope: 'file', state, file_name: id });
      const emit = (seq, id) => f.emit('wingsh:sftp:transfer', { seq, transfer: transfer(seq, id) });
      const requests = [];
      f.controlTransfers = () => new Promise((resolve, reject) => requests.push({ resolve, reject }));
      emit(1, 'missed'); emit(3, 'live'); emit(5, 'live');
      await tick();
      if (requests.length !== 1) throw Error('concurrent repair');
      requests[0].resolve({ seq: 3, items: [transfer(1, 'missed'), transfer(3, 'live')] });
      await tick();
      emit(6, 'live');
      await tick();
      requests[1]?.resolve({ seq: 5, items: [transfer(4, 'missed', 'completed'), transfer(5, 'live')] });
      await tick();
      const state = store.getState();
      return { requests: requests.length, state: state.itemsById.missed?.state, latest: state.itemsById.live?.seq };
    });
    assert.deepEqual(repair, { requests: 2, state: 'completed', latest: 6 });
    const recovery = await page.evaluate(async () => {
      const { useSFTPTransferStore: store } = await import('/src/features/sftp/sftpStore.ts');
      const f = window.sftpFixture;
      const tick = () => new Promise(resolve => setTimeout(resolve, 0));
      const scopes = [];
      const emit = seq => f.emit('wingsh:sftp:transfer', { seq, transfer: { id: 'live', seq, version: seq,
        direction: 'upload', scope: 'file', state: 'running', host_id: 'other' } });
      store.getState().applySnapshot('h1', { seq: 9, items: [] });
      store.getState().upsertItem({ id: 'rpc', seq: 10, version: 1, host_id: 'h1' });
      if (store.getState().lastSeq !== 6 || !store.getState().itemsById.missed) throw Error('scoped read changed global sequence or another host');
      f.controlTransfers = async host => { scopes.push(host); throw new Error('offline'); };
      emit(9);
      await tick();
      emit(11);
      await tick();
      const failed = store.getState();
      if (scopes.length !== 1 || failed.syncError !== 'offline' || failed.repairThrough !== 10) throw Error('unbounded failure retry or lost gap');
      f.controlTransfers = async host => { scopes.push(host); return { seq: 7, items: [] }; };
      await failed.reconcile('h1');
      if (!store.getState().syncError || scopes.length !== 3) throw Error('stale reads did not stop after two attempts');
      f.controlTransfers = async host => { scopes.push(host); return { seq: 11, items: [] }; };
      window.dispatchEvent(new Event('online'));
      await tick();
      const current = store.getState();
      delete f.controlTransfers;
      return { scopes, failed: Boolean(current.syncError), gap: current.repairThrough, remaining: current.order };
    });
    assert.deepEqual(recovery, { scopes: ['', '', '', ''], failed: false, gap: 0, remaining: [] });

    // Drive the production event subscribers, including a lost final change.
    const refresh = await page.evaluate(async () => {
      const { useCoreDataStore: store } = await import('/src/app/state/coreStore.tsx');
      const f = window.sftpFixture;
      const emit = (seq, domains, progress) => f.emit('wingsh:changed', [{ seq, domains, progress }]);
      const settle = async () => { for (let n = 0; n < 24; n++) await Promise.resolve(); };
      await settle();
      const log = () => f.calls.slice(start).map(c => c.method).filter(m => ['Snapshot', 'SnapshotDomains', 'Terminals', 'Job'].includes(m));
      const before = store.getState();
      const running = { ...before.snapshot.jobs[0], job_id: 'progress', state: 'running' };
      const finished = { ...running, job_id: 'done', state: 'succeeded' };
      before.applyRefreshSuccess({ ...before.snapshot, jobs: [running, finished] }, { items: [{ id: 'old', host_id: 'h1' }], complete: true });
      let start = f.calls.length;
      for (let i = 1; i <= 30; i++) {
        const evidence = { change_id: 'c', state: 'not_applied', transferred_bytes: i };
        emit(i, {}, { progress: evidence, done: evidence });
        await settle();
      }
      const after = store.getState();
      if (after.snapshot.jobs[0].file_evidence?.transferred_bytes !== 30 || after.snapshot.jobs[1] !== finished) throw Error('wrong job updated');
      const progress = log();
      emit(31, { privacy: true });
      await settle();
      const privacy = log();
      if (store.getState().snapshot.privacy.revision !== 2 || !store.getState().terminalsComplete || store.getState().hostMap !== before.hostMap) throw Error('privacy refresh invalidated unrelated domains');
      start = f.calls.length;
      f.terminalPages = [{ items: [{ id: 'new', host_id: 'h1' }], next_page_token: 'duplicate' }, { items: [], next_page_token: 'duplicate' }];
      emit(32, { terminals: true });
      await settle();
      const incomplete = store.getState();
      if (incomplete.terminalsComplete || !incomplete.terminalListError || incomplete.terminals.length !== 2) throw Error('incomplete pagination removed sessions');
      const pages = log();
      start = f.calls.length;
      emit(34, { privacy: true });
      await settle();
      const gap = log();
      const complete = store.getState().terminalsComplete;
      start = f.calls.length;
      for (let i = 0; i < 12; i++) {
        f.emit('wingsh:checkpoint', [34]);
        await settle();
      }
      const idle = log();
      f.emit('wingsh:checkpoint', [35]);
      await settle();
      emit(35, { privacy: true });
      f.emit('wingsh:checkpoint', [34]);
      await settle();
      return { progress, privacy, pages, gap, complete, idle, missed: log(),
        listeners: ['wingsh:changed', 'wingsh:checkpoint', 'wingsh:sftp:transfer', 'wingsh:sftp:dropped'].map(k => f.listeners.get(k).length) };
    });
    assert.deepEqual(refresh, { progress: [], privacy: ['SnapshotDomains'], pages: ['SnapshotDomains', 'Terminals', 'Terminals'],
      gap: ['Snapshot', 'Terminals'], complete: true, idle: [], missed: ['Snapshot', 'Terminals'], listeners: [1, 1, 1, 1] });
    assert.deepEqual(errors, [], 'unexpected browser page errors: ' + errors.join('; '));
    console.log('sftp-ui PASS');
  } finally {
    if (browser) await browser.close();
    server.kill('SIGTERM');
  }
})().catch((e) => {
  console.error(e);
  process.exit(1);
});
