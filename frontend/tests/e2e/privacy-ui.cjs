// Run from any directory. Uses an available Playwright installation; installs nothing.
// WINGSH_PLAYWRIGHT_MODULE may point to an existing module, WINGSH_CHROME to Chrome.
const assert = require('node:assert/strict');
const path = require('node:path');
const fs = require('node:fs');
const { spawn } = require('node:child_process');
const { chromium } = require(process.env.WINGSH_PLAYWRIGHT_MODULE || 'playwright');
const root = path.resolve(__dirname, '../../..');
const output = path.join(root, '.cache/privacy');
fs.mkdirSync(output, { recursive: true });
const log = fs.openSync(path.join(output, 'global-web-server.log'), 'w');
const server = spawn(process.execPath, [path.join(root, 'frontend/node_modules/vite/bin/vite.js'), '--config', path.join(__dirname, '../fixtures/privacy-vite.config.mts')], { cwd: root, stdio: ['ignore', 'pipe', log] });
let serverFailure;
let serverReady = false;
server.stdout.on('data', (chunk) => { fs.writeSync(log, chunk); if (chunk.toString().includes('http://127.0.0.1:5194/')) serverReady = true; });
server.on('error', (error) => { serverFailure = error; });
server.on('exit', (code) => { serverFailure = new Error(`Fixture server exited: ${code}`); });
const delay = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
(async () => {
  let browser;
  try {
    let ready = false;
    for (let attempt = 0; attempt < 100; attempt++) {
      if (serverFailure) throw serverFailure;
      try { ready = serverReady && (await fetch('http://127.0.0.1:5194')).ok; } catch { /* Wait only for the isolated server to start. */ }
      if (ready) break;
      await delay(100);
    }
    assert.ok(ready, 'Fixture server did not start');
    browser = await chromium.launch({ headless: true, ...(process.env.WINGSH_CHROME ? { executablePath: process.env.WINGSH_CHROME } : {}) });
    const page = await browser.newPage({ locale: 'zh-CN', colorScheme: 'dark', viewport: { width: 1280, height: 900 } });
    page.setDefaultTimeout(10000);
    const errors = [];
    page.on('pageerror', (error) => errors.push(error.message));
    const failures = (value) => page.evaluate((privacyFailures) => window.postMessage({ privacyFailures }, location.origin), value);
    const dialog = () => page.locator('.pv-cockpit:not([hidden])');
    const modeGroup = () => dialog().getByRole('radiogroup', { name: '脱敏模式', exact: true });
    const scopeGroup = () => dialog().getByRole('radiogroup', { name: '生效范围', exact: true });
    const save = async (_revision) => {
      await dialog().getByRole('button', { name: '保存更改', exact: true }).click();
      await dialog().getByRole('status').filter({ hasText: '已保存' }).waitFor();
    };
    const openPrivacyDialog = async () => {
      await page.getByRole('button', { name: '隐私防护', exact: true }).click();
      await dialog().getByRole('tab', { name: '规则与模型', exact: true }).click();
    };
    await page.goto('http://127.0.0.1:5194');
    // Verify workspace grouping is active in the sidebar, while global privacy still shows all hosts across workspaces.
    await page.getByRole('button', { name: /^开发项目/ }).waitFor();
    // Open privacy protection from the primary rail.
    await page.getByRole('button', { name: '设置', exact: true }).click();
    const settingsDlg = page.getByRole('dialog', { name: '设置', exact: true });
    await settingsDlg.waitFor();
    const sheetColor = await settingsDlg.evaluate(el => getComputedStyle(el).backgroundColor);
    assert.equal(await settingsDlg.getByRole('button', { name: '隐私防护', exact: true }).count(), 0);
    await settingsDlg.getByRole('button', { name: '关闭窗口', exact: true }).click();
    await settingsDlg.waitFor({ state: 'hidden' });
    await openPrivacyDialog();
    await modeGroup().waitFor();
    assert.equal(await modeGroup().getByRole('radio', { name: '关闭', exact: true }).getAttribute('aria-checked'), 'true');
    const modeColor = await modeGroup().evaluate(el => getComputedStyle(el.closest('.inset-group')).backgroundColor);
    assert.equal(modeColor, sheetColor, 'Privacy groups should use the same dark panel color as Settings');
    assert.equal(await scopeGroup().evaluate(el => {
      for (let node = el; node && node.tagName !== 'FIELDSET'; node = node.parentElement) {
        if (getComputedStyle(node).opacity !== '1') return false;
      }
      return true;
    }), true, 'Editable scope controls should remain legible while redaction is off');
    assert.equal(await dialog().getByRole('button', { name: '保存更改', exact: true }).isDisabled(), true);
    await dialog().getByRole('button', { name: '下载并校验本地模型', exact: true }).waitFor();
    await scopeGroup().getByRole('radio', { name: '指定主机', exact: true }).click();
    await modeGroup().getByRole('radio', { name: '内置规则', exact: true }).click();
    await dialog().getByText('尚未选择主机，保存后暂不保护任何主机。', { exact: true }).waitFor();
    await dialog().getByRole('checkbox', { name: '生产环境 · 生产', exact: true }).check();
    const terms = dialog().getByRole('group', { name: '自定义敏感词', exact: true });
    const termInput = terms.getByLabel('自定义敏感词', { exact: true });
    const termButton = (name) => terms.getByRole('button', { name, exact: true });
    await termInput.fill('project-old');
    assert.equal(await dialog().getByRole('button', { name: '保存更改', exact: true }).isDisabled(), true);
    await termInput.press('Enter');
    assert.equal(await terms.getByText('project-old').count(), 0);
    await termButton('编辑敏感词 1').click();
    const edit = terms.locator('input[aria-label="编辑敏感词 1"]');
    assert.equal(await edit.getAttribute('type'), 'password');
    await edit.fill('project-orchid');
    await termButton('确认修改').click();
    await termInput.evaluate((input) => {
      const clipboardData = new DataTransfer();
      clipboardData.setData('text/plain', 'project-orchid\r\n内网\r\n内网\r\n');
      input.dispatchEvent(new ClipboardEvent('paste', { clipboardData, bubbles: true, cancelable: true }));
    });
    await terms.getByText('已跳过 2 个重复项').waitFor();
    await termButton('编辑敏感词 1').click();
    await edit.fill('内网');
    await edit.press('Enter');
    await terms.getByRole('alert').filter({ hasText: '已存在' }).waitFor();
    await edit.press('Escape');
    await termButton('批量添加').click();
    const bulk = terms.getByLabel('批量输入敏感词');
    await bulk.fill('other\n' + '密'.repeat(86));
    await termButton('添加').click();
    await terms.getByRole('alert').filter({ hasText: '256 字节' }).waitFor();
    await terms.getByText('已添加 2 个').waitFor();
    await bulk.fill(' alpha \nAlpha\nBeta\nGamma\nDelta\nEpsilon\nZeta');
    await termButton('添加').click();
    await termButton('展开全部 9 个').click();
    await termButton('显示原文').click();
    await terms.getByText('project-orchid', { exact: true }).waitFor();
    assert.equal(await termButton('编辑敏感词 3').textContent(), ' alpha ');
    await terms.getByLabel('搜索敏感词').fill('Zeta');
    await termButton('删除敏感词 9').click();
    await terms.getByText('没有匹配的敏感词').waitFor();
    await termButton('隐藏原文').click();
    for (let i = 8; i >= 2; i--) await termButton(`删除敏感词 ${i}`).click();
    await terms.getByText('已添加 1 个').waitFor();
    await dialog().getByText('测试脱敏效果', { exact: true }).click();
    await dialog().getByLabel('测试文本（最多 64 KiB）', { exact: true }).fill('project-orchid PASSWORD=fixture-password');
    await page.waitForFunction(() => document.querySelector('textarea[readonly]')?.value === 'sx-sec-nmkck54utszq PASSWORD=sx-sec-qhchz2wjwadb');
    await dialog().getByText(/仅在本机加密保存。防护生效时，发送给 AI 前自动脱敏/).waitFor();
    await save(2);
    const saved = await page.evaluate(() => window.privacyFixture.calls.filter((call) => call.method === 'SaveAppPrivacy').at(-1));
    assert.deepEqual(saved.args[0].custom_terms, ['project-orchid']);
    assert.deepEqual(saved.args[0].host_ids, ['host-prod'], 'Workspace filtering affected privacy scope');
    assert.equal(await page.evaluate(() => window.privacyFixture.calls.filter((call) => call.method === 'SaveHost').length), 0);
    await failures({ save: true });
    await dialog().getByRole('checkbox', { name: /隐藏主机元信息/ }).check();
    await dialog().getByRole('button', { name: '保存更改', exact: true }).click();
    await dialog().getByRole('alert').filter({ hasText: '写盘失败' }).waitFor();
    assert.equal(await dialog().getByRole('checkbox', { name: /隐藏主机元信息/ }).isChecked(), true);
    await termButton('显示原文').click();
    await terms.getByText('project-orchid', { exact: true }).waitFor();
    await termButton('隐藏原文').click();
    await failures({ save: false }); await save(3);
    await scopeGroup().getByRole('radio', { name: '仅生产主机', exact: true }).click(); await save(4);
    await scopeGroup().getByRole('radio', { name: '全部主机', exact: true }).click(); await save(5);
    // Model management remains available even when mode is off.
    await modeGroup().getByRole('radio', { name: '关闭', exact: true }).click();
    await dialog().getByRole('button', { name: '下载并校验本地模型', exact: true }).click();
    await dialog().getByRole('progressbar').waitFor();
    await dialog().getByRole('status').filter({ hasText: 'HTTP 503' }).waitFor();
    await page.setViewportSize({ width: 860, height: 900 });
    assert.equal(await dialog().evaluate((element) => element.scrollWidth <= element.clientWidth), true, 'Download details overflowed the dialog');
    assert.equal(await dialog().getByRole('status').filter({ hasText: 'HTTP 503' }).evaluate((element) => element.scrollWidth <= element.clientWidth), true, 'Long download path overflowed the status text');
    await page.screenshot({ path: path.join(output, 'download-status.png') });
    await page.setViewportSize({ width: 1280, height: 900 });
    await dialog().getByRole('status').filter({ hasText: '模型已就绪' }).waitFor();
    await dialog().getByText('运行方式：硬件加速（CoreML）', { exact: true }).waitFor();
    await page.evaluate(() => window.postMessage({ privacyBackend: { backend: 'Go CPU', backend_detail: 'Core ML cache integrity failed' } }, location.origin));
    await dialog().getByRole('button', { name: '刷新', exact: true }).click();
    await dialog().getByRole('status').filter({ hasText: '硬件加速不可用，已切换为 CPU 模式（Core ML cache integrity failed）' }).waitFor();
    await page.screenshot({ path: path.join(output, 'native-backend.png') });
    await page.evaluate(() => window.postMessage({ privacyBackend: { backend: 'CoreML (automatic compute units)', backend_detail: '' } }, location.origin));
    await dialog().getByRole('button', { name: '刷新', exact: true }).click();
    await modeGroup().getByRole('radio', { name: '规则 + 本地模型', exact: true }).click();
    await dialog().getByLabel('测试文本（最多 64 KiB）', { exact: true }).fill('联系人：张三 PASSWORD=fixture-password');
    await page.waitForFunction(() => document.querySelector('textarea[readonly]')?.value === '联系人：sx-person-visfz7dohz6f PASSWORD=sx-sec-qhchz2wjwadb');
    await failures({ install: true });
    await dialog().getByRole('button', { name: '重新下载', exact: true }).click();
    await dialog().getByRole('button', { name: '确认重新下载', exact: true }).click();
    await dialog().getByRole('alert').filter({ hasText: '模型校验失败' }).waitFor();
    await failures({ install: false });
    await dialog().getByRole('button', { name: '重新下载并修复', exact: true }).click();
    await dialog().getByRole('status').filter({ hasText: '模型已就绪' }).waitFor();
    await failures({ status: true });
    await dialog().getByRole('button', { name: '刷新', exact: true }).click();
    await dialog().getByRole('alert').filter({ hasText: '模型状态读取失败' }).waitFor();
    await failures({ status: false });
    await dialog().getByRole('button', { name: '刷新', exact: true }).click();
    await dialog().getByRole('status').filter({ hasText: '模型已就绪' }).waitFor();
    await modeGroup().getByRole('radio', { name: '内置规则', exact: true }).click();
    assert.equal(await dialog().getByRole('button', { name: '保存更改', exact: true }).isDisabled(), true, 'Returning to the saved settings should clear the draft changes');
    await page.waitForFunction(() => document.querySelector('textarea[readonly]')?.getAttribute('aria-busy') === 'false');
    await termButton('显示原文').click();
    await page.getByRole('button', { name: '会话', exact: true }).click();
    await dialog().waitFor({ state: 'hidden' });
    await openPrivacyDialog();
    await termButton('显示原文').waitFor();
    assert.equal(await terms.getByText('project-orchid', { exact: true }).count(), 0);
    await termInput.fill('pending');
    await dialog().getByRole('tab', { name: '防护总览', exact: true }).click();
    await dialog().getByRole('button', { name: '继续编辑', exact: true }).click();
    await termInput.press('Escape');
    await dialog().getByRole('tab', { name: '防护总览', exact: true }).click();
    // Read failure is visible and retryable, with model state fetched independently.
    await failures({ load: true });
    await openPrivacyDialog();
    await dialog().getByRole('alert').filter({ hasText: '设置读取失败' }).waitFor();
    await failures({ load: false });
    await dialog().getByRole('button', { name: '重试读取隐私设置', exact: true }).click();
    await scopeGroup().waitFor();
    assert.deepEqual(errors, []);
    console.log('PASS: redesigned privacy dialog');
  } finally {
    await browser?.close();
    server.kill('SIGTERM');
    fs.closeSync(log);
  }
})().catch((error) => { console.error(error); process.exitCode = 1; });
