// Isolated regressions for connection state and keyboard/modal event handling.
const assert = require('node:assert/strict');
const path = require('node:path');
const fs = require('node:fs');
const {spawn} = require('node:child_process');
const {chromium} = require(process.env.WINGSH_PLAYWRIGHT_MODULE || 'playwright');
const root=path.resolve(__dirname,'../../..');
const output=path.join(root,'.cache/audit-ui');fs.mkdirSync(output,{recursive:true});
const runtime=`
const hosts=[{id:'h1',name:'审查主机一',address:'192.0.2.1',port:22,user:'tester',policy:'confirm',auth_method:'password'},{id:'h2',name:'审查主机二',address:'192.0.2.2',port:22,user:'tester',policy:'confirm',auth_method:'password'}];
const f={hosts,connections:[],terminals:[],jobs:[],calls:[],listeners:[],credential:false,stored:false,privacyResolve:null,fileText:'before\\n',earlyReadyHost:'',earlyReadyResolve:null};window.auditFixture=f;
f.emit=()=>f.listeners.slice().forEach(fn=>fn());
const clone=structuredClone;
export const Events={On:(_,fn)=>{f.listeners.push(fn);return()=>{f.listeners=f.listeners.filter(x=>x!==fn)}}};
export const Call={ByName:async(full,...args)=>{
 const method=full.split('.').at(-1);f.calls.push({method,args});
 if (method === 'SetLanguage') return;
 if(method==='Snapshot')return {snapshot:{hosts:clone(hosts),connections:clone(f.connections),jobs:clone(f.jobs),pending_approvals:clone(f.jobs.filter(j=>j.state==='pending_approval')),terminals:clone(f.terminals),workspaces:[],deleted_hosts:[],approval_grants:[],trust:[],authentication:[],sleep_held:false,privacy:{mode:'off',scope:'all',revision:1}},notification_notice:''};
 if(method==='Terminals')return {items:clone(f.terminals)};
 if(method==='Connect'){
  f.connections=f.connections.filter(c=>c.host_id!==args[0]);
  if(f.earlyReadyHost===args[0]){
   const readyConn={id:'c-early-'+args[0],host_id:args[0],state:'ready'};
   f.connections.push(readyConn);
   f.emit();
   await new Promise(resolve=>{f.earlyReadyResolve=()=>{f.earlyReadyResolve=null;resolve()}});
   return {id:readyConn.id,host_id:args[0],state:'connecting'};
  }
  const c={id:'c-'+args[0],host_id:args[0],state:f.credential&&!f.stored?'awaiting_user_action':'connecting'};
  if(c.state==='awaiting_user_action')c.error={code:'AUTH_USER_ACTION_REQUIRED',message:'请输入密码',details:{host_id:args[0],reason:'missing'}};
  f.connections.push(c);return clone(c);
 }
 if(method==='CloseConnection'){const c=f.connections.find(c=>c.id===args[0]);c.state='closed';return;}
 if(method==='StoreAuthenticationSecret'){f.stored=true;return;}
 if(method==='TerminalOpen'){const term={id:'t-'+args[0].connection_id,host_id:f.connections.find(c=>c.id===args[0].connection_id).host_id,connection_id:args[0].connection_id,state:'ready',input_owner:'human',read_allowed:false,created_by_ai:false,created_at:new Date().toISOString()};f.terminals.push(term);return clone(term);}
 if(method==='TerminalRead'){if(args[0].format!=='screen')return new Promise(()=>{});return {terminal:clone(f.terminals.find(t=>t.id===args[0].id)),screen:{columns:100,rows:30,lines:['fixture output'],ansi:'fixture output',applied_through_seq:0,screen_epoch:1,cursor_x:0,cursor_y:0}};}
 if(method==='TerminalResize')return;
 if(method==='Details' && args[0]==='j-sudo'){
   const sudo={user:'root',argv:['/usr/bin/systemctl','restart','demo']};
   return {job:clone(f.jobs.find(j=>j.job_id==='j-sudo')),execution:{sudo_secret:'OPS_PASSWORD',sudo_environment:'test',sudo,exec_protocol:'sudo_v2',env:[]},script:'sudo/v2 '+JSON.stringify(sudo),secret_review:{new_scope:true,missing:[{key:'OPS_PASSWORD',type:'password',purpose:'service restart'}]}};
 }
 if(method==='DecideProjectSecrets'){
   const d=args[0];
   if(d.id!=='j-sudo'||d.action!=='job_remember'||d.digest!=='sudo-digest'||d.values.OPS_PASSWORD!=='synthetic-sudo')throw Error('invalid use decision');
   f.jobs.find(j=>j.job_id===d.id).state='queued';return;
 }
 if(method==='Details'){return {job:clone(f.jobs.find(j=>j.job_id===args[0])),script:'printf fixture',execution:{cwd:'/tmp',interpreter:'/bin/sh',env:[],run_timeout_ms:10000,},delivered_through_seq:0};}
 if(method==='Output')return {events:[],next_after:0,has_more:false};
 if(method==='Approve'){f.jobs.find(j=>j.job_id===args[0]).state='queued';return;}
 if(method==='ConnectionSummaries')return f.connections.filter(c=>c.host_id===args[0]).map(c=>({...c,jobs:0,terminals:0}));
 if(method==='SFTPTransfers')return [];
 if(method==='SFTPList')return {path:'/tmp',home:'/tmp',entries:[{name:'fixture.conf',path:'/tmp/fixture.conf',type:'file',size:16,mode:420,mode_text:'0644',perm_text:'-rw-r--r--',mod_time:'2026-11-27T08:00:00Z'}],total_seen:1};
 if (method === 'FileBackupUsage') return {count: 1, used_bytes: 1024, max_bytes: 2147483648};
 if(method==='FileBackups')return {items:[{spec:{change_id:'chg-1',path:'/tmp/fixture.conf',mode:420,size:16,binary:false,delete:false,before_sha256:'a'.repeat(64),after_sha256:'b'.repeat(64)},host_id:'h1',created_at:'2026-11-27T08:00:00Z'}],total:1};
 if(method==='HostPulse'||method==='Pulse')return {state:'skipped',message:'fixture'};
 if(method==='FileRead')return {text:f.fileText,sha256:'a'.repeat(64)};
 if(method==='FileCreate'||method==='FileRollback'){if(method==='FileCreate')f.fileText=args[0].text;const j={job_id:method==='FileRollback'?'j-rollback':'j-file',host_id:'h1',state:'succeeded',file_apply:{change_id:'chg-1',path:args[0].path||'/tmp/fixture.conf',mode:420,size:6,binary:false,delete:false,before_sha256:'a'.repeat(64),after_sha256:'b'.repeat(64)},execution_digest:'file-digest',created_at:new Date().toISOString(),updated_at:new Date().toISOString()};f.jobs.push(j);return clone(j);}
 if(method==='Job')return clone(f.jobs.find(j=>j.job_id===args[0]));
 if(method==='AppPrivacy')return new Promise(resolve=>{f.privacyResolve=()=>resolve({mode:'off',scope:'all',host_ids:[],redact_secrets:true,redact_network:false,redact_pii:false,model_score:.8,allow_terms:[],hide_host_meta:false,custom_terms:[],revision:1})});
 if(method==='PrivacyStats')return {stats_generation:1,mapping_epoch:1,dedup_scope:'session',window:'7d',process_id:'p1',generated_at:new Date().toISOString(),timezone:'UTC',window_includes:'7d',retention_days:90,protected_hosts:0,total_hits:0,rule_hits:0,model_hits:0,joint_hits:0,model_only_hits:0,custom_hits:0,total_restored:0,total_blocked:0,previous_status:'no_data',previous_hits:0,health:{incomplete:false,status:'ok',pending_rows:0},mapper:{entries:0,limit:10000,bytes:0,max_bytes:4194304},categories:[],series:[],hosts:[],channels:[],guard_events:[],live_oldest_seq:0,live_latest_seq:0,live_events:[]};
 if(method==='PrivacyModelStatus')return {state:'not_installed'};
 if(method==='SetApprovalGrant')return;
 throw Error('Unexpected audit RPC: '+method);
}};
`;
const server=spawn(process.execPath,[path.join(root,'frontend/node_modules/vite/bin/vite.js'),'--config',path.join(__dirname,'../fixtures/privacy-vite.config.mts'),'--port','5199'],{cwd:root,stdio:['ignore','pipe','pipe']});
let log='',ready=false;server.stdout.on('data',b=>{log+=b;ready ||= b.toString().includes('http://127.0.0.1:5199/')});server.stderr.on('data',b=>{log+=b});
(async()=>{let browser,page;try{
 for(let i=0;!ready&&i<100;i++)await new Promise(r=>setTimeout(r,100));assert.ok(ready,log);
 browser=await chromium.launch({headless:true,executablePath:process.env.WINGSH_CHROME});
 page=await browser.newPage({ locale: 'zh-CN', viewport:{width:1280,height:900}});page.setDefaultTimeout(7000);const errors=[];page.on('pageerror',e=>errors.push(e.message));
 await page.route('**/tests/fixtures/privacy-runtime.ts*',route=>route.fulfill({contentType:'application/javascript',body:runtime}));await page.goto('http://127.0.0.1:5199');
 const host=n=>page.locator('.sb-list .srow').filter({has:page.getByText(n,{exact:true})});
 const session=()=>page.locator('.host-session-wrap:not([hidden])');
 await host('审查主机一').click();
 await session().getByRole('button',{name:'取消连接',exact:true}).waitFor();
 await host('审查主机二').click();
 await page.evaluate(()=>{for(const c of window.auditFixture.connections)c.state='ready';window.auditFixture.emit()});
 await page.waitForFunction(()=>window.auditFixture.calls.filter(c=>c.method==='TerminalOpen').length===2);
 assert.deepEqual(await page.evaluate(()=>window.auditFixture.calls.filter(c=>c.method==='TerminalOpen').map(c=>c.args[0].connection_id).sort()),['c-h1','c-h2']);
 // Out-of-order ready snapshot arriving BEFORE Connect resolves must still open the terminal idempotently once.
 await page.reload();
 await page.evaluate(()=>{window.auditFixture.earlyReadyHost='h2'});
 const snapsBeforeEarly=await page.evaluate(()=>window.auditFixture.calls.filter(c=>c.method==='Snapshot').length);
 await host('审查主机二').click();
 await page.waitForFunction(target=>Boolean(window.auditFixture.earlyReadyResolve)&&window.auditFixture.calls.filter(c=>c.method==='Snapshot').length>=target,snapsBeforeEarly+1);
 await page.evaluate(()=>window.auditFixture.earlyReadyResolve());
 await page.waitForFunction(()=>window.auditFixture.calls.some(c=>c.method==='TerminalOpen'&&c.args[0].connection_id==='c-early-h2'));
 await page.evaluate(()=>window.auditFixture.emit());
 await new Promise(r=>setTimeout(r,120));
 assert.equal(await page.evaluate(()=>window.auditFixture.calls.filter(c=>c.method==='TerminalOpen'&&c.args[0].connection_id==='c-early-h2').length),1,'early-ready continuation did not open terminal exactly once');
 // A failed async connection must surface the actual reason.
 await page.reload();await host('审查主机一').click();
 await session().getByRole('button',{name:'取消连接',exact:true}).waitFor();
 await page.evaluate(()=>{const c=window.auditFixture.connections[0];c.state='failed';c.error={code:'IO_ERROR',message:'隔离测试连接拒绝'};window.auditFixture.emit()});
 await session().getByRole('alert').filter({hasText:'隔离测试连接拒绝'}).waitFor();
 // Canceling the credential modal closes the backing connection.
 await page.evaluate(()=>{window.auditFixture.credential=true;window.auditFixture.stored=false});
 await session().getByRole('button',{name:'连接并打开终端',exact:true}).click();
 let credential=page.getByRole('dialog',{name:'连接 审查主机一',exact:true});await credential.waitFor();await page.keyboard.press('Escape');
 await credential.waitFor({state:'detached'});assert.equal(await page.evaluate(()=>window.auditFixture.connections.find(c=>c.host_id==='h1').state),'closed');
 // Failed password retry preserves remember checkbox, then allows cancel.
 await session().getByRole('button',{name:'连接并打开终端',exact:true}).click();await credential.waitFor();
 const remember=credential.getByRole('checkbox');await remember.check();await credential.locator('input[type=password]').fill('fictional-password');
 await credential.getByRole('button',{name:'连接',exact:true}).click();
 await page.waitForFunction(()=>window.auditFixture.stored);
 await page.evaluate(()=>{const c=window.auditFixture.connections.find(c=>c.host_id==='h1');c.state='awaiting_user_action';c.error={code:'AUTH_USER_ACTION_REQUIRED',message:'隔离测试密码错误',details:{host_id:'h1',reason:'rejected'}};window.auditFixture.emit()});
 await credential.getByRole('alert').filter({hasText:'隔离测试密码错误'}).waitFor();assert.equal(await remember.isChecked(),true);await page.keyboard.press('Escape');await credential.waitFor({state:'detached'});
 // IME Enter and Escape do not execute or dismiss the command palette.
 await page.keyboard.press('Meta+k');const palette=page.getByRole('dialog',{name:'全局快速切换'});await palette.waitFor();
 const search=palette.getByRole('combobox');await search.fill('审查主机二');
 for(const key of ['Enter','Escape'])await search.dispatchEvent('keydown',{key,isComposing:true,keyCode:229,bubbles:true,cancelable:true});
 assert.equal(await palette.isVisible(),true);await page.keyboard.press('Escape');await palette.waitFor({state:'detached'});
 // Reopening immediately must not leave a fading copy of the previous menu.
 const footer=page.locator('.status-footer');
 const connButton=footer.getByRole('button',{name:/^[0-9]+ SSH 连接$/});
 const connMenu=page.getByRole('menu',{name:'活跃 SSH 连接',exact:true});
 for(const close of ['toggle','escape']){
  await connButton.click();
  await connMenu.waitFor();
  assert.equal(await connButton.getAttribute('aria-expanded'),'true');
  assert.equal(await connMenu.evaluate(el=>getComputedStyle(el).transform),'none');
  if(close==='toggle')await connButton.click();
  else await page.keyboard.press('Escape');
  assert.equal(await connButton.getAttribute('aria-expanded'),'false');
  assert.equal(await page.locator('.popover-menu').count(),0);
 }
 // Global shortcut listener stays bound once across repeated snapshot refreshes and sidebar toggles.
 await page.evaluate(()=>{
  const stats={add:0,remove:0};window.__keydownChurn=stats;
  const origAdd=window.addEventListener.bind(window);const origRem=window.removeEventListener.bind(window);
  window.addEventListener=(type,fn,opts)=>{if(type==='keydown')stats.add++;return origAdd(type,fn,opts)};
  window.removeEventListener=(type,fn,opts)=>{if(type==='keydown')stats.remove++;return origRem(type,fn,opts)};
 });
 const snapsBefore=await page.evaluate(()=>window.auditFixture.calls.filter(c=>c.method==='Snapshot').length);
 for(let i=0;i<3;i++){
  await page.evaluate(n=>{window.auditFixture.connections=[{id:'c-poll-'+n,host_id:'h1',state:'closed'}];window.auditFixture.emit()},i);
  await page.waitForFunction(target=>window.auditFixture.calls.filter(c=>c.method==='Snapshot').length>=target,snapsBefore+i+1);
 }
 await page.keyboard.press('Meta+b');await page.keyboard.press('Meta+b');
 assert.deepEqual(await page.evaluate(()=>window.__keydownChurn),{add:0,remove:0});
 // New pending approval auto-opens the approval drawer; non-prod low-risk command approves directly without checkbox friction.
 await page.evaluate(()=>{const f=window.auditFixture;f.jobs=[{job_id:'j-approve',host_id:'h1',connection_id:'c-h1',name:'审查审批任务',state:'pending_approval',execution_digest:'fixture-digest',created_at:new Date().toISOString(),updated_at:new Date().toISOString(),approval_expires_at:new Date(Date.now()+600000).toISOString()}];f.emit()});
 const dock=page.getByRole('complementary',{name:'AI 审批抽屉'});
 await dock.getByRole('button',{name:'审阅命令'}).waitFor();
 await page.keyboard.press('Meta+Enter');
 assert.equal(await page.evaluate(()=>window.auditFixture.calls.filter(c=>c.method==='Approve').length),0,'inbox shortcut approved without review');
 await dock.getByRole('button',{name:'审阅命令'}).click();
 await page.getByRole('dialog',{name:'任务审批'}).getByRole('button',{name:/批准执行/,disabled:false}).waitFor();
 await page.keyboard.press('Meta+Enter');
 await page.waitForFunction(()=>window.auditFixture.calls.filter(c=>c.method==='Approve').length===1);
 // Missing credentials and a scoped command share one review. Neither
 // saving nor a repeat grant is implied by simply opening the dialog.
 await page.evaluate(()=>{const f=window.auditFixture;f.jobs.push({...f.jobs[0],job_id:'j-sudo',name:'sudo · OPS_PASSWORD',state:'pending_approval',execution_digest:'sudo-digest'});f.emit()});
 await dock.getByRole('button',{name:'审阅命令'}).click();
 const sudo=page.getByRole('dialog',{name:'任务审批'});
 await sudo.getByRole('button',{name:'仅保存'}).waitFor();
 const scopeChoice=sudo.getByLabel(/记住此使用范围/);
 assert.equal(await scopeChoice.isChecked(),false);
 assert.equal(await sudo.getByRole('button',{name:/批准执行/}).isDisabled(),true);
 await sudo.getByLabel('OPS_PASSWORD',{exact:true}).fill('synthetic-sudo');
 await scopeChoice.check();
 await sudo.getByLabel('我已审阅此项请求的目标和完整内容').check();
 await sudo.getByRole('button',{name:/批准执行/}).click();
 await sudo.waitFor({state:'detached'});
 assert.equal(await page.evaluate(()=>window.auditFixture.calls.filter(c=>c.method==='DecideProjectSecrets').length),1);
 // Unified task center owns the shortcut when approving on the script tab.
 await page.getByRole('button',{name:/^(?:收起|关闭)审批面板$/}).click();
 await page.evaluate(()=>{const f=window.auditFixture;f.jobs.push({...f.jobs[0],job_id:'j-stream',name:'任务流审批',state:'pending_approval',execution_digest:'stream-digest'});f.emit()});
 await page.getByRole('button',{name:/^(?:收起|关闭)审批面板$/}).click();
 await session().locator('.session-task-pill').filter({hasText:/AI 任务/}).click();
 const stream=page.locator('[aria-label="任务与回放"]:not([hidden])');await stream.locator('.feed-item').filter({hasText:'任务流审批'}).click();
 await stream.getByRole('button',{name:/批准执行/}).waitFor();
 await stream.getByRole('button',{name:/批准执行/}).focus();await page.keyboard.press('Meta+Enter');
 await page.waitForFunction(()=>window.auditFixture.calls.filter(c=>c.method==='Approve').length===2);
 // Connection & grant controls live directly inside the right Inspector dock.
 await page.evaluate(()=>{window.auditFixture.connections=[{id:'c-h1',host_id:'h1',state:'ready'}];window.auditFixture.emit()});
 await page.getByRole('button',{name:'连接库',exact:true}).click();
 await page.locator('[aria-label="连接库"]').getByRole('button',{name:'审查主机一 更多操作',exact:true}).click();
 await page.locator('.popover-menu').getByRole('button',{name:'连接与授权',exact:true}).click();
 const insp=page.getByRole('complementary',{name:'主机与会话检查器'});await insp.waitFor();
 await insp.getByText('限时免确认',{exact:true}).click();
 await insp.getByRole('button',{name:'确认授予 15 分钟',exact:true}).click();
 const toast=page.locator('.toast-stack');await toast.getByText('已授予 15 分钟临时免确认',{exact:true}).waitFor();
 // Toast renders above native modal dialogs without stealing modal focus.
 await insp.getByRole('button',{name:'关闭检查器',exact:true}).click();
 await page.locator('[aria-label="连接库"]').getByRole('button',{name:'审查主机一 更多操作',exact:true}).click();
 await page.locator('.popover-menu').getByRole('button',{name:'文件管理 (SFTP)',exact:true}).click();
 const filesTab=session().locator('[aria-label="审查主机一 文件"]');
 await filesTab.getByText('fixture.conf',{exact:true}).waitFor();
 await filesTab.getByRole('button',{name:'安全编辑 fixture.conf',exact:true}).click();
 const safeEdit=page.getByRole('dialog',{name:'安全编辑'});await safeEdit.waitFor();
 await safeEdit.getByLabel('安全编辑文件内容',{exact:true}).fill('after\n');
 await safeEdit.getByRole('button',{name:'安全保存到服务器',exact:true}).click();
 await safeEdit.getByRole('status').filter({hasText:'已保存到服务器'}).waitFor();
 await safeEdit.getByRole('button',{name:'关闭',exact:true}).click();await safeEdit.waitFor({state:'detached'});
 await filesTab.getByRole('button',{name:'修改备份',exact:true}).click();
 const backupsDlg=page.getByRole('dialog',{name:'文件修改备份 · 审查主机一'});await backupsDlg.waitFor();
 await backupsDlg.getByRole('button',{name:'回滚此变更',exact:true}).click();
 await backupsDlg.getByRole('button',{name:'确认回滚此文件',exact:true}).click();
 await backupsDlg.getByRole('status').filter({hasText:'文件回滚已完成'}).waitFor();
 assert.equal(await backupsDlg.evaluate(el=>el.contains(document.activeElement)),true);
 await page.screenshot({path:path.join(output,'modal-toast.png')});
 await backupsDlg.getByRole('button',{name:'查看任务记录',exact:true}).click();
 await page.locator('[aria-label="任务与回放"]:not([hidden])').locator('.feed-item').filter({hasText:'修改文件 · fixture.conf'}).first().waitFor();
 // While the first privacy load is pending, only the loading state is shown.
 await page.getByRole('button',{name:'隐私防护',exact:true}).click();
 const privacy=page.locator('.pv-cockpit:not([hidden])');
 await privacy.getByRole('tab',{name:'规则与模型',exact:true}).click();
 await page.waitForFunction(()=>Boolean(window.auditFixture.privacyResolve));
 assert.equal(await privacy.getByText(/读取全局隐私设置失败/).count(),0);
 await page.evaluate(()=>window.auditFixture.privacyResolve());await privacy.getByRole('button',{name:'保存更改',exact:true}).waitFor();
 // Static architecture guardrail: forbid broad un-selected store subscriptions in components.
 const srcRoot=path.join(root,'frontend/src');
 const walk=dir=>fs.readdirSync(dir,{withFileTypes:true}).flatMap(e=>e.isDirectory()?walk(path.join(dir,e.name)):(/\.(ts|tsx)$/.test(e.name)?[path.join(dir,e.name)]:[]));
 const violations=[];
 for(const file of walk(srcRoot)){
  const rel=path.relative(srcRoot,file);
  const text=fs.readFileSync(file,'utf8');
  if(/\b(useCore|useTabs)\s*\(/.test(text))violations.push(`${rel}: broad useCore/useTabs call`);
  if(/\buse(CoreData|Feedback|Navigation|Sessions|Overlay|Preferences|TerminalNames|TerminalRuntime|Airlock)Store\s*\(\s*\)/.test(text))violations.push(`${rel}: un-selected Zustand store call`);
 }
 assert.deepEqual(violations,[],'Store selector guardrail violations');
 assert.deepEqual(errors,[]);await page.screenshot({path:path.join(output,'verified.png')});console.log('PASS: concurrent connects, visible failures, credential cancel, remember retry, IME, footer toggle, approval shortcuts, modal toast, file submission navigation, privacy loading, shortcut listener stability, selector guardrail');
 }catch(err){if(page){await page.screenshot({path:path.join(output,'failure.png')});fs.writeFileSync(path.join(output,'failure.txt'),await page.locator('body').innerText());}throw err;}finally{if(browser)await browser.close();server.kill();fs.writeFileSync(path.join(output,'server.log'),log)}})().catch(e=>{console.error(e);process.exitCode=1});
