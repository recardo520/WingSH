// Real React/UI interactions, isolated desktop responses: no hosts, secrets or connections are created.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { spawn } = require('node:child_process');
const { chromium } = require(process.env.WINGSH_PLAYWRIGHT_MODULE || 'playwright');
const root = path.resolve(__dirname, '../../..');
const output = path.join(root, '.cache/onboarding-ui'); fs.mkdirSync(output, { recursive: true });
const runtime = `
const cfg=JSON.parse(sessionStorage.getItem('tour-fixture')||'{}');
const f={calls:[],attention:!!cfg.attention,listeners:[],...cfg};window.tourFixture=f;
const seen=JSON.parse(localStorage.getItem('fixture-seen')||'[]');
const host={id:'host1',name:'Demo server',address:'192.0.2.1',port:22,user:'tester',policy:'confirm',production:false,fingerprint:''};
const privacy={mode:'off',scope:'all',host_ids:[],redact_secrets:true,redact_network:false,redact_pii:false,model_score:0.8,allow_terms:[],hide_host_meta:false,custom_terms:[],revision:1};
export const Events={On:(name,fn)=>{f.listeners.push(fn);return()=>{f.listeners=f.listeners.filter(x=>x!==fn)}}};
f.refresh=()=>f.listeners.forEach(fn=>fn());
export const Call={ByName:async(full,...args)=>{
 const method=full.split('.').at(-1);f.calls.push({method,args});
 switch(method){
 case 'SetLanguage':return;
 case 'GetOnboardingStatus':
  if(f.hold)await new Promise(resolve=>{f.release=resolve});
  if(f.readFail)throw Error('fixture preference read failed');
  return {version:f.version||'1.0.2',seen:!!f.seen||seen.includes(f.version||'1.0.2'),first_use:f.first!==false&&!seen.length,automatic:f.automatic!==false};
 case 'MarkOnboardingSeen':
  if(f.writeFail)throw Error('fixture read only');
  if(!seen.includes(args[0]))seen.push(args[0]);localStorage.setItem('fixture-seen',JSON.stringify(seen));return;
 case 'Terminals':case 'SFTPTransfers':return {items:[]};
 case 'Snapshot':case 'SnapshotDomains':return {snapshot:{hosts:f.empty?[]:[host],workspaces:[],connections:[],jobs:[],pending_approvals:[],pending_workspace_requests:[],pending_connect_requests:f.attention?[{id:'request1',host_id:'host1',caller:'fixture',session_id:'session1'}]:[],pending_terminal_requests:[],approval_grants:[],trust:[],authentication:[],deleted_hosts:[],privacy,sleep_held:false},notification_notice:''};
 case 'Diagnostics':return {desktop:{app_version:'1.0.2',build_id:'fixture',protocol_version:'1'},cli:{app_version:'1.0.2',build_id:'fixture',protocol_version:'1'},cli_path:'',cli_source:'',match:false,skills:{}};
 case 'AppPrivacy':return privacy;
 case 'PrivacyModelStatus':return {state:'not_installed',error:'',downloaded_bytes:0,download_bytes:0,installed_bytes:0};
 case 'PrivacyStats':return {stats_generation:1,mapping_epoch:1,dedup_scope:'session',window:'7d',process_id:'test',generated_at:new Date().toISOString(),timezone:'UTC',window_includes:'7d',retention_days:90,protected_hosts:0,total_hits:0,rule_hits:0,model_hits:0,joint_hits:0,model_only_hits:0,custom_hits:0,total_restored:0,total_blocked:0,previous_status:'no_data',previous_hits:0,health:{incomplete:false,status:'ok',pending_rows:0},mapper:{entries:0,limit:10000,bytes:0,max_bytes:4194304},categories:[],series:[],hosts:[],channels:[],guard_events:[],live_oldest_seq:0,live_latest_seq:0,live_events:[]};
 case 'Jobs':return {items:[]};
 case 'OutputLogPolicy':return {retention_days:30,max_bytes:10000,max_record_bytes:1000};
 case 'CheckForUpdate':return {version:'',packages:[]};
 default:throw Error('Unexpected tour RPC: '+method);
 }
}};
`;
const url='http://127.0.0.1:5202';
const server=spawn(process.execPath,[path.join(root,'frontend/node_modules/vite/bin/vite.js'),'--config',path.join(__dirname,'../fixtures/privacy-vite.config.mts'),'--port','5202'],{cwd:root,stdio:['ignore','pipe','pipe']});
let serverLog='',serverFailure;server.stdout.on('data',x=>serverLog+=x);server.stderr.on('data',x=>serverLog+=x);server.on('error',e=>serverFailure=e);
(async()=>{let browser,page;try{
 for(let i=0;i<100&&!serverLog.includes(url);i++){if(serverFailure)throw serverFailure;await new Promise(r=>setTimeout(r,100))}
 assert.ok(serverLog.includes(url),serverLog);
 browser=await chromium.launch({headless:true,...(process.env.WINGSH_CHROME?{executablePath:process.env.WINGSH_CHROME}:{})});
 async function open(cfg={},en=false){
  page=await browser.newPage({locale:en?'en':'zh-CN',viewport:{width:1280,height:900}});page.setDefaultTimeout(8000);
  page.errors=[];page.on('pageerror',e=>page.errors.push(e.message));
  await page.addInitScript(({cfg,en})=>{sessionStorage.setItem('tour-fixture',JSON.stringify(cfg));localStorage.setItem('wingsh.language',en?'en':'zh-CN');localStorage.setItem('wingsh.themeMode',en?'dark':'light');}, {cfg,en});
  await page.route('**/tests/fixtures/privacy-runtime.ts*',r=>r.fulfill({contentType:'application/javascript',body:runtime}));
  await page.goto(url);return page.locator('.tour-card');
 }
 async function assertNoMutations(){
  const invalid=await page.evaluate(()=>window.tourFixture.calls.filter(c=>!/^(GetOnboardingStatus|MarkOnboardingSeen|Snapshot|SnapshotDomains|Terminals|SFTPTransfers|SetLanguage|Diagnostics|AppPrivacy|PrivacyStats|PrivacyModelStatus|Jobs|OutputLogPolicy|CheckForUpdate)$/.test(c.method)));
  assert.deepEqual(invalid,[]);assert.deepEqual(page.errors,[]);
 }
 for(const en of [false,true]){
  const tour=await open({empty:true},en);await tour.waitFor();
  await tour.getByRole('heading',{name:en?'Add hosts':'添加主机'}).waitFor();
  await page.waitForFunction(()=>window.tourFixture.calls.filter(c=>c.method==='MarkOnboardingSeen').length===1);
  assert.equal(await page.getByRole('dialog').count(),1);
  await page.screenshot({path:path.join(output,en?'intro-en.png':'intro-zh.png')});
  await page.keyboard.press('ArrowRight');
  await tour.getByRole('heading',{name:en?'Project-scoped host access':'项目级主机隔离'}).waitFor();
  await page.keyboard.press('ArrowLeft');
  for(let i=0;i<5;i++)await tour.getByRole('button',{name:en?'Next':'下一步',exact:true}).click();
  await tour.getByRole('heading',{name:en?'Job history and terminal takeover':'任务记录与终端接管'}).waitFor();
  await page.setViewportSize({width:700,height:680});
  await page.screenshot({path:path.join(output,en?'tour-en.png':'tour-zh.png')});
  const rect=await tour.boundingBox();assert.ok(rect.x>=0&&rect.y>=0&&rect.x+rect.width<=700&&rect.y+rect.height<=680,'card must fit narrow viewport');
  await tour.getByRole('button',{name:en?'Get started':'开始使用',exact:true}).click();await tour.waitFor({state:'hidden'});
  await page.reload();await page.waitForFunction(()=>window.tourFixture.calls.some(c=>c.method==='GetOnboardingStatus'));
  assert.equal(await page.locator('.tour-card').count(),0,'same version must not auto-present after reload');
  await page.getByRole('button',{name:en?/^Settings/:/^设置/}).first().click();
  await page.getByRole('button',{name:en?'Replay quick tour':'重新查看使用引导',exact:true}).click();
  await tour.waitFor();await page.keyboard.press('Escape');await tour.waitFor({state:'hidden'});
  await assertNoMutations();await page.close();console.log('PASS '+(en?'en':'zh')+': complete tour, empty hosts, resize, replay, Escape, once per version, no server mutations');
 }
 let tour=await open({first:false});await tour.waitFor();
 await tour.getByRole('heading',{name:'批量导入与导出主机'}).waitFor();
 assert.equal(await tour.getByRole('button',{name:'下一步',exact:true}).count(),0,'upgrade must not repeat full tour');
 await tour.getByRole('button',{name:'完成',exact:true}).click();await tour.waitFor({state:'hidden'});await assertNoMutations();await page.close();
 tour=await open({automatic:false});
 await page.waitForFunction(()=>window.tourFixture.calls.some(c=>c.method==='GetOnboardingStatus'));
 assert.equal(await tour.count(),0,'development builds should not auto-present');await page.close();
 tour=await open({hold:true});
 await page.waitForFunction(()=>Boolean(window.tourFixture.release));
 await page.getByRole('button',{name:/^设置/}).first().click();
 await page.getByRole('button',{name:'本版本更新',exact:true}).waitFor();
 await page.evaluate(()=>window.tourFixture.release());
 await page.waitForFunction(()=>window.tourFixture.calls.some(c=>c.method==='GetOnboardingStatus'));
 assert.equal(await tour.count(),0,'do not cover settings');
 await page.getByRole('button',{name:'关闭窗口',exact:true}).click();await tour.waitFor();
 await page.evaluate(()=>{const div=document.createElement('div');div.setAttribute('role','dialog');div.setAttribute('aria-modal','true');div.id='urgent';div.textContent='Urgent';document.body.append(div)});
 await tour.waitFor({state:'hidden'});assert.equal(await page.locator('#urgent').count(),1,'new modal wins');await page.close();
 tour=await open({writeFail:true});await tour.waitFor();await tour.getByText(/无法保存引导记录/).waitFor();
 await tour.getByRole('button',{name:'跳过',exact:true}).click();await tour.waitFor({state:'hidden'});await page.close();
 tour=await open({attention:true});
 await page.waitForFunction(()=>window.tourFixture.calls.some(c=>c.method==='GetOnboardingStatus'));
 assert.equal(await tour.count(),0,'pending permission requests take priority');
 assert.equal(await page.evaluate(()=>window.tourFixture.calls.filter(c=>c.method==='MarkOnboardingSeen').length),0,'deferred tour must not be marked seen');
 await page.evaluate(()=>{window.tourFixture.attention=false;window.tourFixture.refresh()});await tour.waitFor();await tour.getByRole('button',{name:'跳过',exact:true}).click();await assertNoMutations();await page.close();
 tour=await open({readFail:true});
 await page.waitForFunction(()=>window.tourFixture.calls.some(c=>c.method==='GetOnboardingStatus'));
 await page.getByRole('button',{name:/^设置/}).first().click();
 await page.getByText(/无法读取引导记录/).waitFor();
 assert.equal(await tour.count(),0);
 await page.getByRole('button',{name:'重新查看使用引导',exact:true}).click();await tour.waitFor();
 await tour.getByRole('button',{name:'跳过',exact:true}).click();await tour.waitFor({state:'hidden'});await page.close();
 tour=await open({hold:true});
 await page.waitForFunction(()=>Boolean(window.tourFixture.release));
 await page.getByRole('button',{name:'隐私防护',exact:true}).click();
 await page.getByRole('tab',{name:'规则与模型',exact:true}).click();
 await page.getByRole('radio',{name:'内置规则',exact:true}).click();
 await page.evaluate(()=>window.tourFixture.release());
 assert.equal(await tour.count(),0,'unsaved privacy configuration blocks automatic navigation');
 await page.getByRole('button',{name:/^设置/}).first().click();
 await page.getByRole('button',{name:'重新查看使用引导',exact:true}).click();
 await page.getByText('请先保存或放弃正在编辑的内容，再打开引导。',{exact:true}).waitFor();
 assert.equal(await tour.count(),0,'manual tour also preserves unsaved edits');
 assert.equal(await page.evaluate(()=>window.tourFixture.calls.filter(c=>c.method==='MarkOnboardingSeen').length),0);
 await assertNoMutations();await page.close();
 console.log('PASS upgrades, development, deferred settings/requests, urgent-modal interruption, persistence failure');
 }catch(e){if(page){try{await page.screenshot({path:path.join(output,'failure.png')});fs.writeFileSync(path.join(output,'failure.txt'),await page.locator('body').innerText())}catch{}}throw e;
 }finally{if(browser)await browser.close();server.kill();fs.writeFileSync(path.join(output,'server.log'),serverLog)}
})().catch(e=>{console.error(e);process.exitCode=1});
