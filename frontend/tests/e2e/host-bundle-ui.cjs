// Isolated desktop fixture: no real SSH, credentials, native dialogs, or host-file writes.
// Run with WINGSH_CHROME pointing to an installed Chrome when Playwright has no browser.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { spawn } = require('node:child_process');
const { chromium } = require(process.env.WINGSH_PLAYWRIGHT_MODULE || 'playwright');
const root = path.resolve(__dirname, '../../..');
const output = path.join(root, '.cache/host-bundle-ui');
fs.mkdirSync(output, { recursive: true });

const runtime = `
const hosts = [
  {id:'h-password',name:'Password host',auth_method:'password'},
  {id:'h-key',name:'Key host',auth_method:'private_key'},
  {id:'h-agent',name:'Agent host',auth_method:'agent'},
  {id:'h-mfa',name:'MFA host',auth_method:'keyboard_interactive'},
  {id:'h-git',name:'Git host',auth_method:'private_key',address:'github.com',user:'git',jump_host_id:'h-key'},
].map((host,index)=>({address:'192.0.2.'+(index+1),port:22,user:'tester',policy:'confirm',production:false,fingerprint:'',...host}));
const candidates = [
  {id:'p-password',name:'Password: preview',auth_method:'password',warnings:['Password: preview: no saved password; enter it when connecting.']},
  {id:'p-key',name:'Key preview',auth_method:'private_key',warnings:['Key preview: no private key is available; import a key before connecting.']},
  {id:'p-agent',name:'Agent preview',auth_method:'agent',warnings:['Agent preview: SSH Agent or hardware key must be available on the destination; reselect its socket if needed.']},
  {id:'p-mfa',name:'MFA preview',auth_method:'keyboard_interactive',warnings:['MFA preview: MFA challenges still require an interactive response.']},
  {id:'p-git',name:'Git preview',auth_method:'private_key',jump_host_id:'p-key',address:'github.com',user:'git'},
].map((host,index)=>({address:'192.0.2.'+(index+20),port:22,user:'tester',jump_host_id:'',warnings:[],...host}));
const autoJump = 'Required jump hosts were included automatically.';
const f = {calls:[],chosen:'/fixture/host archive.wingsh',exportCancel:false,exportHold:false,exportFail:false,previewFail:false,importHold:false,importFail:false,refreshHold:false,refreshFail:false,importDone:false};
window.hostBundleFixture = f;
export const Events = {On:()=>()=>{}};
export const Call = {ByName:async(full,...args)=>{
  const method = full.split('.').at(-1);
  f.calls.push({method,args});
  switch(method){
    case 'SetLanguage': return;
    case 'CheckForUpdate': return {version:'',notes:'',ready:'',packages:null};
    case 'Terminals': return {items:[]};
    case 'Snapshot':
      if(f.importDone && f.refreshHold)await new Promise(resolve=>{f.refreshRelease=resolve});
      if(f.importDone && f.refreshFail)throw Error('fixture refresh failed');
      return {snapshot:{hosts:structuredClone(hosts),workspaces:[{id:'w-current',name:'Current project',host_ids:['h-password']},{id:'w-target',name:'Target project',host_ids:[]}],connections:[],jobs:[],pending_approvals:[],pending_workspace_requests:[],approval_grants:[],trust:[],authentication:[],deleted_hosts:[],privacy:{mode:'off',scope:'all',revision:1},sleep_held:false},notification_notice:''};
    case 'PickSSHFile':
      if(args[0]!=='host_bundle')throw Error('Unexpected file purpose: '+args[0]);
      return f.chosen;
    case 'ExportHostBundle':
      if(f.exportHold)await new Promise(resolve=>{f.exportRelease=resolve});
      if(f.exportFail)throw Error("Cannot read a selected host's private key; no bundle was exported");
      return {path:f.exportCancel?'':'/fixture/export.wingsh',count:args[0].length,warnings:candidates.flatMap(host=>host.warnings)};
    case 'PreviewHostBundle':
      if(f.previewError)throw Error(f.previewError);
      if(f.previewFail)throw Error('hostbundle: invalid bundle or password');
      return {path:'/canonical/hosts.wingsh',digest:'reviewed-digest',hosts:structuredClone(candidates),secret:'NEVER_RENDER_THIS_SECRET'};
    case 'ImportHostBundle': {
      if(f.importHold)await new Promise(resolve=>{f.importRelease=resolve});
      if(f.importFail)throw Error('Target workspace no longer exists');
      f.importDone=true;
      const includesJump=args[3].includes('p-git')&&!args[3].includes('p-key');
      return {path:'',count:args[3].length+Number(includesJump),warnings:includesJump?[autoJump]:[]};
    }
    default: throw Error('Unexpected fixture RPC: '+method);
  }
}};
`;

// 5201 is intentionally separate from the operations suite's 5199.
const url = 'http://127.0.0.1:5201';
const server = spawn(process.execPath, [path.join(root, 'frontend/node_modules/vite/bin/vite.js'), '--config', path.join(__dirname, '../fixtures/privacy-vite.config.mts'), '--port', '5201'], { cwd: root, stdio: ['ignore', 'pipe', 'pipe'] });
let serverLog = '';
let serverFailure;
server.stdout.on('data', chunk => { serverLog += chunk; });
server.stderr.on('data', chunk => { serverLog += chunk; });
server.on('error', error => { serverFailure = error; });
server.on('exit', code => { serverFailure = new Error('Fixture server exited: ' + code); });

(async () => {
  let browser;
  let page;
  try {
    for (let attempt = 0; attempt < 100 && !serverLog.includes(url); attempt++) {
      if (serverFailure) throw serverFailure;
      await new Promise(resolve => setTimeout(resolve, 100));
    }
    assert.ok(serverLog.includes(url), serverLog);
    browser = await chromium.launch({ headless: true, ...(process.env.WINGSH_CHROME ? { executablePath: process.env.WINGSH_CHROME } : {}) });
    for (const en of [false, true]) {
      const errors = [];
      page = await browser.newPage({ locale: en ? 'en' : 'zh-CN', viewport: { width: 1280, height: 950 } });
      page.setDefaultTimeout(8000);
      page.on('pageerror', error => errors.push(error.message));
      await page.addInitScript(en => {
        localStorage.setItem('wingsh.language', en ? 'en' : 'zh-CN');
        localStorage.setItem('wingsh.workspaceID', 'w-current');
      }, en);
      await page.route('**/tests/fixtures/privacy-runtime.ts*', route => route.fulfill({ contentType: 'application/javascript', body: runtime }));
      await page.goto(url);
      await page.getByRole('button', { name: en ? /^Settings/ : /^设置/ }).first().click();
      const dialog = page.getByRole('dialog');
      await dialog.getByRole('button', { name: en ? 'Import & Export' : '导入与导出', exact: true }).click();
      await dialog.locator('.transfer-pane').waitFor();
      await dialog.getByRole('button', { name: en ? 'Close dialog' : '关闭窗口', exact: true }).click();
      await dialog.waitFor({ state: 'hidden' });
      await page.getByRole('button', { name: en ? 'Import & Export' : '导入与导出', exact: true }).click();
      const transfer = dialog.locator('.transfer-pane');
      const importTab = transfer.getByRole('tab', { name: en ? 'Import hosts' : '导入主机' });
      const exportTab = transfer.getByRole('tab', { name: en ? 'Export hosts' : '导出主机' });
      const sshSource = transfer.getByRole('radio', { name: /SSH/ });
      const bundleSource = transfer.getByRole('radio', { name: /WingSH/ });
      const exporter = transfer.getByRole('tabpanel', { name: en ? 'Export hosts' : '导出主机' });
      const importer = transfer.getByRole('tabpanel', { name: en ? 'Import hosts' : '导入主机' });
      const capture = name => dialog.screenshot({ path: path.join(output, `${name}-${en ? 'en' : 'zh'}.png`) });
      const calls = method => page.evaluate(method => window.hostBundleFixture.calls.filter(call => call.method === method), method);
      const configure = values => page.evaluate(values => Object.assign(window.hostBundleFixture, values), values);
      await transfer.waitFor();
      await page.setViewportSize({ width: 700, height: 900 });
      await importer.waitFor();
      assert.equal(await transfer.getByRole('tabpanel').count(), 1);
      await capture('import');
      assert.equal(await transfer.getByRole('tab').count(), 2);
      assert.equal(await bundleSource.isChecked(), true);
      await bundleSource.press('ArrowRight');
      assert.equal(await sshSource.isChecked(), true);
      await capture('ssh');
      assert.equal(await dialog.getByRole('button', { name: en ? 'Choose file…' : '选择文件…', exact: true }).count(), 1, 'legacy picker selector must stay unique');
      assert.equal((await calls('PreviewHostBundle')).length, 0, 'opening the page must not read a bundle');
      await exportTab.click();
      await capture('export');
      assert.ok(await exporter.evaluate(el => el.scrollHeight <= el.clientHeight + 1), 'initial export action should fit in the panel');
      // Export includes hosts outside the current project, Git, and every authentication type.
      assert.equal(await exporter.getByRole('checkbox').count(), 5);
      await exporter.getByRole('button', { name: en ? 'Select all (0 selected)' : '全选（已选 0）', exact: true }).click();
      const exportPassword = exporter.getByLabel(en ? 'Passphrase (at least 8 characters)' : '加密口令（至少 8 位）', { exact: true });
      const confirmation = exporter.getByLabel(en ? 'Confirm passphrase' : '确认口令', { exact: true });
      const exportButton = exporter.getByRole('button', { name: en ? 'Export encrypted file…' : '导出加密文件…', exact: true });
      await exportPassword.fill('short');
      await confirmation.fill('short');
      assert.equal(await exportButton.isDisabled(), true);
      await exportPassword.fill('🔑🔑🔑🔑');
      await confirmation.fill('🔑🔑🔑🔑');
      assert.equal(await exportButton.isDisabled(), true, 'four Unicode characters are not eight characters');
      await exportPassword.fill('        ');
      await confirmation.fill('        ');
      assert.equal(await exportButton.isDisabled(), true);
      const passwordLimitMessage = en ? 'Passphrase must not exceed 1024 bytes (UTF-8).' : '口令不能超过 1024 字节（UTF-8）。';
      const maxBytesPassword = '密'.repeat(341) + 'a';
      assert.equal(Buffer.byteLength(maxBytesPassword, 'utf8'), 1024);
      await exportPassword.fill(maxBytesPassword);
      await confirmation.fill(maxBytesPassword);
      assert.equal(await exportButton.isDisabled(), false, '1024 UTF-8 bytes must be allowed');
      await exportPassword.fill(maxBytesPassword + '密');
      await confirmation.fill(maxBytesPassword + '密');
      assert.equal(await exportButton.isDisabled(), true, 'multibyte passwords over 1024 UTF-8 bytes must be blocked');
      await exporter.getByText(passwordLimitMessage, { exact: true }).waitFor();
      assert.equal((await calls('ExportHostBundle')).length, 0);
      await exportPassword.fill(' fixture-pass ');
      await confirmation.fill('mismatch');
      assert.equal(await exportButton.isDisabled(), true);
      await confirmation.fill(' fixture-pass ');
      await configure({ exportCancel: true });
      await exportButton.click();
      await page.waitForFunction(() => window.hostBundleFixture.calls.filter(call => call.method === 'ExportHostBundle').length === 1);
      await exportButton.waitFor({ state: 'visible' });
      assert.equal(await exportPassword.inputValue(), ' fixture-pass ');
      assert.equal(await confirmation.inputValue(), ' fixture-pass ');
      assert.equal(await exporter.getByRole('checkbox', { checked: true }).count(), 5, 'save cancellation must preserve selection');
      await configure({ exportCancel: false, exportFail: true });
      await exportButton.click();
      await exporter.getByRole('alert').getByText(en ? "Cannot read a selected host's private key; no bundle was exported" : '无法读取所选主机的私钥，未导出文件。请检查私钥及访问权限。', { exact: true }).waitFor();
      await configure({ exportFail: false, exportHold: true });
      const exportCallsBefore = (await calls('ExportHostBundle')).length;
      // Two same-turn clicks exercise the synchronous duplicate-write guard.
      await exportButton.evaluate(button => { button.click(); button.click(); });
      await page.waitForFunction(() => Boolean(window.hostBundleFixture.exportRelease));
      assert.equal(await importTab.isDisabled(), true);
      assert.equal(await sshSource.count(), 0);
      assert.equal(await exporter.getByRole('checkbox').first().isDisabled(), true);
      assert.equal((await calls('ExportHostBundle')).length, exportCallsBefore + 1);
      assert.deepEqual((await calls('ExportHostBundle')).at(-1).args, [['h-password', 'h-key', 'h-agent', 'h-mfa', 'h-git'], ' fixture-pass ']);
      await page.evaluate(() => { window.hostBundleFixture.exportHold = false; window.hostBundleFixture.exportRelease(); });
      await exporter.getByText('/fixture/export.wingsh', { exact: true }).waitFor();
      await exporter.getByRole('button', { name: en ? 'Export another file' : '继续导出' }).click();
      assert.equal(await exportPassword.inputValue(), '');
      assert.equal(await confirmation.inputValue(), '');
      assert.equal(await exporter.getByRole('checkbox', { checked: true }).count(), 0);
      assert.equal(await exporter.getByRole('alert').count(), 0);

      await importTab.click();
      assert.equal(await sshSource.isChecked(), true);
      await bundleSource.check();
      const fileName = importer.locator('.bundle-file-info bdi');
      const change = importer.getByRole('button', { name: en ? 'Change file…' : '更换文件…', exact: true });
      const remove = importer.getByRole('button', { name: en ? 'Remove selected file' : '移除所选文件', exact: true });
      const password = importer.getByLabel(en ? 'Decryption passphrase' : '解密口令', { exact: true });
      const choose = importer.getByRole('button', { name: en ? 'Choose file…' : '选择文件…', exact: true });
      const previewButton = importer.getByRole('button', { name: en ? 'Decrypt & Preview' : '解密并预览', exact: true });
      const checks = importer.getByRole('checkbox');
      const workspace = importer.getByLabel(en ? 'Target project' : '目标项目', { exact: true });
      assert.deepEqual(await importer.locator('.transfer-source input').evaluateAll(inputs => inputs.map(input => input.type)), ['password']);
      assert.equal(await password.isDisabled(), true);
      await page.setViewportSize({ width: 1047, height: 774 });
      await page.mouse.move(0, 0);
      await capture('file-empty');
      await choose.click();
      assert.equal(await fileName.innerText(), 'host archive.wingsh');
      await page.mouse.move(0, 0);
      await capture('file-selected');
      await page.setViewportSize({ width: 700, height: 900 });
      assert.deepEqual((await calls('PickSSHFile')).at(-1).args, ['host_bundle', '']);
      await password.fill(maxBytesPassword + '密');
      assert.equal(await previewButton.isDisabled(), true);
      await importer.getByText(passwordLimitMessage, { exact: true }).waitFor();
      assert.equal((await calls('PreviewHostBundle')).length, 0);
      await password.fill(maxBytesPassword);
      assert.equal(await previewButton.isDisabled(), false);
      await password.fill('import-pass');
      await sshSource.check();
      await bundleSource.check();
      assert.equal(await fileName.innerText(), 'host archive.wingsh');
      assert.equal(await password.inputValue(), 'import-pass');
      assert.equal((await calls('PreviewHostBundle')).length, 0, 'file selection and password input must not read a bundle');
      for (const [backend, chinese] of [
        ['open /fixture/host archive.wingsh: no such file or directory', '文件或目录不存在，请检查路径。（/fixture/host archive.wingsh）'],
        ['open /fixture/host archive.wingsh: permission denied', '权限不足，请检查文件及目录的访问权限。（/fixture/host archive.wingsh）'],
        ['Host bundle must be a regular file of at most 32 MiB', '请选择不超过 32 MiB 的普通文件。'],
        ['Invalid or unsupported host bundle contents', '主机文件内容无效或版本不受支持。'],
        ['Host bundle changed; preview it again before importing', '文件已变化，请重新预览后再导入。'],
        ['database is locked (5) (SQLITE_BUSY)', '主机数据库正忙，请稍后重试。'],
        ['Host storage is unavailable', '主机存储不可用，请检查存储状态后重试。'],
      ]) {
        await configure({ previewError: backend });
        await previewButton.click();
        await importer.getByRole('alert').getByText(en ? backend : chinese, { exact: true }).waitFor();
        assert.equal(await checks.count(), 0);
      }
      await configure({ previewError: '' });
      const successfulPreviewCall = (await calls('PreviewHostBundle')).length + 1;
      await previewButton.click();
      await importer.getByText('Git preview', { exact: true }).waitFor();
      assert.deepEqual((await calls('PreviewHostBundle')).at(-1).args, ['/fixture/host archive.wingsh', 'import-pass']);
      assert.equal(await checks.count(), 5);
      assert.equal(await importer.getByRole('checkbox', { checked: true }).count(), 5);
      assert.equal(await workspace.inputValue(), 'w-current');
      assert.equal(await transfer.getByText('NEVER_RENDER_THIS_SECRET').count(), 0);
      for (const text of en ? [
        'Password: preview: no saved password; enter it when connecting.',
        'Key preview: no private key is available; import a key before connecting.',
        'Agent preview: SSH Agent or hardware key must be available on the destination; reselect its socket if needed.',
        'MFA preview: MFA challenges still require an interactive response.',
      ] : [
        'Password: preview：未保存密码，请在连接时输入。',
        'Key preview：缺少私钥，请先导入密钥再连接。',
        'Agent preview：目标设备需提供 SSH Agent 或硬件密钥，必要时重新选择套接字。',
        'MFA preview：MFA 验证仍需交互式响应。',
      ]) await importer.getByText(text, { exact: true }).waitFor();

      await capture('preview');
      await checks.first().uncheck();
      await exportTab.click();
      await importTab.click();
      const edit = importer.getByRole('button', { name: en ? 'Edit file or passphrase' : '修改文件或口令' });
      await configure({ chosen: '' });
      await change.click();
      assert.equal(await checks.first().isChecked(), false);
      await edit.click();
      assert.equal(await password.inputValue(), 'import-pass');
      assert.equal(await fileName.innerText(), 'host archive.wingsh');
      assert.equal((await calls('PreviewHostBundle')).length, successfulPreviewCall, 'cancel must retain preview without reading again');
      await password.fill('changed-pass');
      assert.equal(await checks.count(), 0);
      await previewButton.click();
      await importer.getByText('Git preview', { exact: true }).waitFor();
      await configure({ chosen: path.win32.join('C:', 'Users', 'tester', 'changed.wingsh') });
      await change.click();
      assert.equal(await fileName.innerText(), 'changed.wingsh');
      assert.equal(await password.inputValue(), '', 'a new file must not reuse the previous passphrase');
      await password.fill('changed-pass');
      assert.equal(await checks.count(), 0);
      await configure({ previewFail: true });
      await previewButton.click();
      await importer.getByRole('alert').getByText(en ? 'hostbundle: invalid bundle or password' : '文件无效或口令不正确。', { exact: true }).waitFor();
      await password.fill('retry-pass');
      assert.equal(await importer.getByRole('alert').count(), 0);
      await configure({ previewFail: false });
      await previewButton.click();
      await importer.getByText('Git preview', { exact: true }).waitFor();
      await workspace.selectOption('w-target');
      await importer.getByRole('button', { name: en ? 'Clear selection (5 selected)' : '取消全选（已选 5）', exact: true }).click();
      await importer.getByRole('checkbox', { name: /^Git preview/ }).check();
      const apply = () => importer.getByRole('button', { name: en ? 'Import 1 selected hosts' : '导入所选 1 台主机', exact: true });

      // Retire the preview immediately after a successful write, even while refresh is pending.
      await configure({ importHold: true, refreshHold: true });
      const importCallsBefore = (await calls('ImportHostBundle')).length;
      await apply().evaluate(button => { button.click(); button.click(); });
      await page.waitForFunction(() => Boolean(window.hostBundleFixture.importRelease));
      assert.equal((await calls('ImportHostBundle')).length, importCallsBefore + 1);
      assert.deepEqual((await calls('ImportHostBundle')).at(-1).args, ['/canonical/hosts.wingsh', 'retry-pass', 'reviewed-digest', ['p-git'], 'w-target']);
      assert.equal(await workspace.isDisabled(), true);
      assert.equal(await change.isDisabled(), true);
      assert.equal(await exportTab.isDisabled(), true);
      await page.keyboard.press('Escape');
      assert.equal(await dialog.isVisible(), true);
      await page.evaluate(() => { window.hostBundleFixture.importHold = false; window.hostBundleFixture.importRelease(); });
      await page.waitForFunction(() => Boolean(window.hostBundleFixture.refreshRelease));
      await importer.locator('.host-transfer-preview').waitFor({ state: 'detached' });
      assert.equal(await checks.count(), 0, 'successful write must retire preview before refresh completes');
      assert.equal(await apply().count(), 0);
      assert.equal(await password.count(), 0);
      assert.equal(await fileName.count(), 0);
      const orderedCalls = await page.evaluate(() => window.hostBundleFixture.calls.map(call => call.method));
      assert.ok(orderedCalls.lastIndexOf('Snapshot') > orderedCalls.lastIndexOf('ImportHostBundle'), 'successful import must refresh the store');
      await page.evaluate(() => { window.hostBundleFixture.refreshHold = false; window.hostBundleFixture.refreshRelease(); });
      await importer.getByText(en ? 'Required jump hosts were included automatically.' : '已自动包含所需的跳板机。', { exact: true }).waitFor();
      await importer.getByText(en ? 'Imported 2 hosts' : '已导入 2 台主机', { exact: true }).waitFor();
      await importer.getByText(en ? /No connections were opened/ : /未自动连接/).waitFor();
      assert.equal(await importer.getByRole('alert').count(), 0);
      assert.equal((await calls('ImportHostBundle')).length, importCallsBefore + 1);

      // A failed write remains retryable; a successful write with failed refresh does not.
      const again = importer.getByRole('button', { name: en ? 'Import another file' : '继续导入' });
      await again.click();
      assert.equal(await password.inputValue(), '');
      assert.equal(await fileName.count(), 0);
      await configure({ chosen: '/fixture/second.wingsh' });
      await choose.click();
      assert.equal(await importer.getByText(en ? 'Required jump hosts were included automatically.' : '已自动包含所需的跳板机。', { exact: true }).count(), 0);
      await password.fill('second-pass');
      await previewButton.click();
      await importer.getByText('Git preview', { exact: true }).waitFor();
      assert.equal(await workspace.inputValue(), 'w-current');
      await workspace.selectOption('');
      await configure({ importFail: true });
      const applyAll = importer.getByRole('button', { name: en ? 'Import 5 selected hosts' : '导入所选 5 台主机', exact: true });
      await applyAll.click();
      await importer.getByRole('alert').getByText(en ? 'Target workspace no longer exists' : '目标项目已不存在，请重新选择项目。', { exact: true }).waitFor();
      assert.equal(await importer.getByRole('checkbox', { checked: true }).count(), 5);
      assert.equal(await applyAll.isEnabled(), true);
      await configure({ importFail: false, refreshFail: true });
      await applyAll.click();
      await importer.getByText(en ? 'Imported 5 hosts' : '已导入 5 台主机', { exact: true }).waitFor();
      await importer.getByRole('alert').filter({ hasText: en ? 'No need to import again' : '无需再次导入' }).waitFor();
      assert.deepEqual((await calls('ImportHostBundle')).at(-1).args, ['/canonical/hosts.wingsh', 'second-pass', 'reviewed-digest', ['p-password', 'p-key', 'p-agent', 'p-mfa', 'p-git'], '']);
      assert.equal(await checks.count(), 0);
      assert.equal(await importer.getByRole('button', { name: en ? /^Import \d+ selected hosts$/ : /^导入所选 \d+ 台主机$/ }).count(), 0);
      assert.equal(await password.count(), 0);
      assert.equal(await previewButton.count(), 0);
      assert.equal(await importer.getByText(en ? 'Target workspace no longer exists' : '目标项目已不存在，请重新选择项目。', { exact: true }).count(), 0);
      assert.equal((await calls('Connect')).length, 0);
      assert.equal((await calls('ExpandTerminalConnection')).length, 0);
      await capture('result');
      await page.screenshot({ path: path.join(output, en ? 'host-bundle-en.png' : 'host-bundle-zh.png') });
      assert.equal(await transfer.evaluate(el => el.scrollWidth <= el.clientWidth + 1), true, 'transfer form must fit a narrow settings dialog');
      await page.emulateMedia({ colorScheme: 'dark' });
      await page.locator('html[data-theme=dark]').waitFor();
      await capture('result-dark');
      const writes = (await calls('ImportHostBundle')).length;
      const snapshots = (await calls('Snapshot')).length;
      const retry = importer.getByRole('button', { name: en ? 'Refresh host list' : '刷新主机列表' });
      await configure({ refreshFail: false, refreshHold: true, refreshRelease: null });
      await retry.evaluate(button => { button.click(); button.click(); });
      await page.waitForFunction(() => Boolean(window.hostBundleFixture.refreshRelease));
      assert.equal(await retry.isDisabled(), true);
      await page.evaluate(() => { window.hostBundleFixture.refreshHold = false; window.hostBundleFixture.refreshRelease(); });
      await importer.getByRole('alert').waitFor({ state: 'hidden' });
      assert.equal((await calls('Snapshot')).length, snapshots + 1);
      assert.equal((await calls('ImportHostBundle')).length, writes, 'refresh must never repeat an import');
      await capture('refreshed');
      await again.click();
      await configure({ chosen: '/fixture/new.wingsh' });
      await choose.click();
      assert.equal(await importer.getByRole('alert').count(), 0, 'file selection must clear previous results and errors');
      await password.fill('draft-pass');
      await configure({ chosen: '' });
      await change.click();
      assert.equal(await fileName.innerText(), 'new.wingsh');
      assert.equal(await password.inputValue(), 'draft-pass');
      await remove.click();
      assert.equal(await fileName.count(), 0);
      assert.equal(await password.inputValue(), '');
      assert.equal(await previewButton.isDisabled(), true);
      assert.ok(await choose.evaluate(el => el === document.activeElement));
      await configure({ chosen: '/fixture/new.wingsh' });
      await choose.click();

      const footer = dialog.locator('.sys-pane-foot');
      const close = dialog.getByRole('button', { name: en ? 'Close dialog' : '关闭窗口', exact: true });
      const discard = footer.getByRole('button', { name: en ? 'Discard & close' : '放弃并关闭', exact: true });
      const keep = footer.getByRole('button', { name: en ? 'Keep editing' : '继续编辑', exact: true });
      for (const width of [700, 1047]) {
        const colorScheme = width === 700 ? 'light' : 'dark';
        await page.emulateMedia({ colorScheme });
        await page.locator('html[data-theme=' + colorScheme + ']').waitFor();
        await page.setViewportSize({ width, height: 774 });
        const before = await transfer.boundingBox();
        await close.click();
        await discard.waitFor();
        assert.equal(await transfer.getAttribute('inert'), '');
        assert.equal(await keep.evaluate(button => button === document.activeElement), true);
        assert.deepEqual(await transfer.boundingBox(), before, 'confirming must not shift the form');
        assert.ok(await footer.evaluate(el => el.scrollWidth <= el.clientWidth));
        await capture('discard-' + width);
        await keep.click();
        assert.equal(await fileName.innerText(), 'new.wingsh');
      }
      const general = dialog.getByRole('button', { name: en ? 'General' : '通用', exact: true });
      await general.click();
      await footer.getByRole('button', { name: en ? 'Discard & switch' : '放弃并切换', exact: true }).click();
      assert.equal(await general.getAttribute('aria-current'), 'page');
      await dialog.getByRole('button', { name: en ? 'Import & Export' : '导入与导出', exact: true }).click();
      assert.equal(await fileName.count(), 0);
      await choose.click();
      await close.click();
      await discard.click();
      await dialog.waitFor({ state: 'hidden' });
      assert.equal((await calls('ImportHostBundle')).length, writes);
      assert.deepEqual(errors, []);
      await page.close();
      page = null;
      console.log('PASS host bundle ' + (en ? 'en' : 'zh') + ': both entry points, all auth types, UTF-8 limits, export validation/cancel, explicit preview, localized warnings/errors, resets, target project, busy/duplicate guard, refresh success/failure');
    }
  } catch (error) {
    if (page && !page.isClosed()) {
      fs.writeFileSync(path.join(output, 'failure.txt'), await page.locator('body').innerText());
      await page.screenshot({ path: path.join(output, 'failure.png') });
    }
    throw error;
  } finally {
    if (browser) await browser.close();
    server.kill();
    fs.writeFileSync(path.join(output, 'server.log'), serverLog);
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
