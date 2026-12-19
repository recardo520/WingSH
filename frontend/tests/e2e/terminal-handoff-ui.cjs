// Isolated Wails fixture: exercises the real UI without SSH or real application data.
const assert = require('node:assert/strict');
const path = require('node:path');
const fs = require('node:fs');
const { spawn } = require('node:child_process');
const { chromium } = require(process.env.WINGSH_PLAYWRIGHT_MODULE || 'playwright');
const root = path.resolve(__dirname, '../../..');
const output = path.join(root, '.cache/terminal-handoff');
fs.mkdirSync(output, { recursive: true });
const runtime = `
const host = {id:'h1',name:'移交测试主机',address:'192.0.2.11',port:22,user:'tester',policy:'auto',production:false};
const terminal = {id:'t1',number:5,control_mode:'ai_active',ai_authorized:true,ai_access:'default',ai_read_paused:false,bound_caller:'codex',bound_session:'conversation-one',write_epoch:1,host_id:'h1',connection_id:'c1',state:'ready',input_owner:'ai',created_by_ai:true,read_allowed:true,input_lease:'lease-initial',created_at:'2026-11-26T08:00:00Z'};
const f = {calls:[],listeners:[],host,terminal,lease:0,fail:false,copied:''};
window.handoffFixture = f;
Object.defineProperty(navigator, 'clipboard', {configurable:true,value:{writeText:async text=>{f.copied=text}}});
f.emit = () => f.listeners.slice().forEach(fn=>fn());
export const Events = {On:(_,fn)=>{f.listeners.push(fn);return()=>{f.listeners=f.listeners.filter(x=>x!==fn)}}};
export const Call = {ByName:async(full,...args)=>{
 const method=full.split('.').at(-1);f.calls.push({method,args});
 if (method === 'SetLanguage') return;
 if(method==='Snapshot')return {snapshot:{hosts:[structuredClone(host)],workspaces:[],connections:[{id:'c1',host_id:'h1',state:'ready'}],jobs:[],pending_approvals:[],approval_grants:[],trust:[],authentication:[],deleted_hosts:[],privacy:{mode:'off',scope:'all',revision:1},sleep_held:false},notification_notice:''};
 if(method==='Terminals')return {items:[structuredClone(terminal)]};
 if(method==='Pulse')return {state:'ok',text:JSON.stringify({data:{cpu:{usage_percent:8.5}}})};
 if(method==='TerminalRead'){
   if(args[0].format!=='screen')return new Promise(()=>{});
   return {terminal:structuredClone(terminal),screen:{columns:100,rows:30,lines:['isolated terminal'],ansi:'isolated terminal',applied_through_seq:0,screen_epoch:1,cursor_x:0,cursor_y:0}};
 }
 if(method==='TerminalResize')return;
 if(['TerminalHumanTakeover','TerminalResumeAI','TerminalRevokeAI','TerminalSetAIAccess'].includes(method)){
   assertTarget(args[0]);
   if(f.fail)throw {cause:{code:'IO_ERROR',message:'隔离测试：交还失败'}};
   if(method==='TerminalHumanTakeover')Object.assign(terminal,{control_mode:'human_assisting',input_owner:'human',ai_read_paused:true,write_epoch:terminal.write_epoch+1});
   if(method==='TerminalResumeAI')Object.assign(terminal,{control_mode:'ai_active',input_owner:'ai',ai_read_paused:false,write_epoch:terminal.write_epoch+1});
   if(method==='TerminalRevokeAI')Object.assign(terminal,{control_mode:'human',input_owner:'human',ai_read_paused:false,ai_access:'locked',ai_authorized:false,read_allowed:false,input_lease:'',bound_caller:'',bound_session:'',write_epoch:terminal.write_epoch+1});
   if(method==='TerminalSetAIAccess')Object.assign(terminal,{ai_access:args[1],read_allowed:args[1]!=='locked'});
   return structuredClone(terminal);
 }
 if(method==='ConnectionSummaries')return [];
 throw Error('Unexpected fixture RPC: '+method);
}};
function assertTarget(id){if(id!==terminal.id)throw Error('Wrong terminal target: '+id)}
`;
const server = spawn(process.execPath, [path.join(root, 'frontend/node_modules/vite/bin/vite.js'), '--config', path.join(__dirname, '../fixtures/privacy-vite.config.mts'), '--port', '5197'], {cwd:root,stdio:['ignore','pipe','pipe']});
let serverFailure;
let serverReady = false;
let serverLog = '';
server.stdout.on('data', chunk => { serverLog += chunk; if (chunk.toString().includes('http://127.0.0.1:5197/')) serverReady = true; });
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
    browser = await chromium.launch({headless:true,...(process.env.WINGSH_CHROME ? {executablePath:process.env.WINGSH_CHROME} : {})});
    const page = await browser.newPage({ locale: 'zh-CN', viewport:{width:1280,height:900}});
    page.setDefaultTimeout(10000);
    const errors = [];
    page.on('pageerror', error => errors.push(error.message));
    await page.route('**/tests/fixtures/privacy-runtime.ts*', route => route.fulfill({contentType:'application/javascript',body:runtime}));
    await page.goto('http://127.0.0.1:5197');
    await page.locator('.sb-host-terms button').first().click();
    const session = page.locator('.host-session-wrap:not([hidden])');
    const resume = () => session.getByRole('button',{name:'让 AI 继续',exact:true}).first();
    const assertControlStatus = async (label, description) => {
      const row = page.locator('.sb-host-terms button').first();
      await row.getByText(label === 'AI 输入' ? 'AI输入' : label,{exact:true}).waitFor();
      if (description) assert.ok((await row.getAttribute('title')).includes(description));
      const sbTabs = page.getByRole('tablist', { name: '侧栏视图切换', exact: true });
      await sbTabs.getByRole('tab', { name: /^待办/ }).click();
      if(label === '人工协助') await page.locator('.sb-attention-list').getByText('人工处理中 · 完成后交还 AI',{exact:true}).waitFor();
      else assert.equal(await page.locator('.sb-attention-list .feed-item').count(),0,'a terminal that needs no human action entered the inbox');
      await sbTabs.getByRole('tab', { name: '项目', exact: true }).click();
      if (label !== 'AI 只读') assert.ok(!(await row.innerText()).includes('只读'));
      await page.getByRole('button',{name:'1 SSH 终端',exact:true}).click();
      const menu = page.getByRole('menu',{name:'活跃交互终端',exact:true});
      await menu.getByText(label,{exact:true}).waitFor();
      if (label !== 'AI 只读') assert.equal(await menu.getByText('AI 只读',{exact:true}).count(),0);
      await page.keyboard.press('Escape');
      await menu.waitFor({state:'detached'});
      await page.getByRole('button',{name:'打开全局快速切换',exact:true}).click();
      const palette = page.getByRole('dialog',{name:'全局快速切换',exact:true});
      const option = palette.getByRole('option').filter({hasText:'AI 终端 #5'});
      await option.getByText(label,{exact:true}).waitFor();
      if (description) assert.ok((await option.innerText()).includes(description));
      if (label !== 'AI 只读') assert.equal(await option.getByText('AI 只读',{exact:true}).count(),0);
      await option.click();
      await palette.waitFor({state:'detached'});
    };
    const takeBack = async () => {
      await session.getByRole('button',{name:'我来处理',exact:true}).click();
      await resume().waitFor();
      await page.waitForFunction(()=>window.handoffFixture.terminal.ai_read_paused===true);
    };
    await assertControlStatus('AI 输入');
    // Primary collab strip and footer must not expose raw session or terminal IDs.
    await session.getByText('Codex 正在操作此终端 · 键盘已锁定',{exact:true}).waitFor();
    assert.equal(await session.getByText(/conversation-one/).count(),0,'raw session ID leaked in terminal strip');
    assert.equal(await page.locator('footer.status-footer').getByText('#t1').count(),0,'raw terminal ID leaked in status footer');
    await takeBack();
    await assertControlStatus('人工协助','人工协助中，AI 输入、读屏与历史补读已暂停');
    assert.equal(await page.evaluate(()=>window.handoffFixture.terminal.input_lease),'lease-initial');
    assert.equal(await session.getByRole('button',{name:/AI 只读：/}).count(),0);
    await page.screenshot({path:path.join(output,'handoff-button.png')});
    await page.evaluate(()=>{window.handoffFixture.terminal.ai_read_paused=false;window.handoffFixture.emit()});
    await assertControlStatus('人工协助','人工协助中，AI 输入已暂停');
    await resume().click();
    await session.getByRole('button',{name:'我来处理',exact:true}).waitFor();
    assert.equal(await page.getByRole('dialog',{name:'移交终端输入权给 AI',exact:true}).count(),0);
    assert.equal(await page.evaluate(()=>window.handoffFixture.terminal.input_lease),'lease-initial');
    assert.equal(await session.getByRole('button',{name:'复制接管命令',exact:true}).count(),0);
    await assertControlStatus('AI 输入');

    await takeBack();
    await page.evaluate(()=>window.handoffFixture.fail=true);
    await resume().click();
    await page.getByText('隔离测试：交还失败',{exact:false}).first().waitFor();
    assert.equal(await page.evaluate(()=>window.handoffFixture.terminal.control_mode),'human_assisting');
    await page.evaluate(()=>window.handoffFixture.fail=false);
    await resume().click();
    await session.getByRole('button',{name:'我来处理',exact:true}).waitFor();

    await page.getByRole('button',{name:'主机与会话检查器',exact:true}).click();
    assert.equal(await page.getByRole('switch',{name:'允许 AI 只读屏幕',exact:true}).count(),0);
    assert.equal(await page.locator('.dock-pane').getByText(/写入版本/).count(),0,'internal write_epoch leaked in inspector');
    assert.equal(await page.locator('.dock-pane').getByText('协作方：Codex',{exact:true}).count(),1);
    assert.equal(await page.locator('.dock-pane').getByText('终端协作控制',{exact:true}).count(),0);
    assert.equal(await page.locator('.dock-pane').getByText(/在终端协作栏/).count(),0);
    assert.equal(await page.getByRole('button',{name:'我来处理',exact:true}).count(),1);
    await session.getByRole('button',{name:'我来处理',exact:true}).click();
    assert.equal(await page.getByRole('button',{name:'让 AI 继续',exact:true}).count(),1);
    await resume().click();
    await page.waitForFunction(()=>window.handoffFixture.terminal.control_mode==='ai_active');
    await page.getByRole('button',{name:'主机与会话检查器',exact:true}).click();
    await session.getByRole('button',{name:'收回并锁定',exact:true}).click();
    // A saved read grant must never override a lock in secondary UI surfaces.
    await page.evaluate(()=>{window.handoffFixture.terminal.read_allowed=true;window.handoffFixture.emit()});
    await assertControlStatus('AI 已锁定','终端已锁定，禁止 AI 读屏与接管');
    await session.getByRole('button',{name:'已禁止 · 允许',exact:true}).click();
    await session.getByRole('button',{name:'禁止 AI',exact:true}).waitFor();
    await assertControlStatus('AI 只读');
    await page.evaluate(()=>{window.handoffFixture.host.policy='deny';window.handoffFixture.emit()});
    await assertControlStatus('禁止 AI','主机禁止 AI 读屏与操作');
    await page.evaluate(()=>{window.handoffFixture.host.policy='auto';window.handoffFixture.emit()});
    assert.equal(await page.evaluate(()=>window.handoffFixture.terminal.input_lease),'');
    assert.equal(await page.evaluate(()=>window.handoffFixture.calls.filter(c=>c.method==='TerminalAccess'||c.method==='TerminalSetReadAllowed').length),0);
    await page.setViewportSize({width:1000,height:750});
    await page.screenshot({path:path.join(output,'handoff-confirmation.png')});
    await page.evaluate(()=>{window.handoffFixture.terminal.state='closed';window.handoffFixture.emit()});
    await session.getByRole('button',{name:'禁止 AI',exact:true}).waitFor({state:'detached'});
    assert.deepEqual(errors,[]);
    console.log('PASS: protected assistance/resume without copying leases, consistent sidebar/footer/palette status for assistance/resume/lock/deny, error/retry, inspector controls, revoke/unlock, closed terminal, no read configuration or browser exceptions');
  } finally {
    if (browser) await browser.close();
    server.kill();
    fs.writeFileSync(path.join(output,'server.log'),serverLog);
  }
})().catch(error=>{console.error(error);process.exitCode=1});
