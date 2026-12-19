// Isolated Wails fixture. No SSH connections or real application databases.
const assert = require('node:assert/strict');
const path = require('node:path');
const fs = require('node:fs');
const { spawn } = require('node:child_process');
const { chromium } = require(process.env.WINGSH_PLAYWRIGHT_MODULE || 'playwright');
const root = path.resolve(__dirname, '../../..');
const output = path.join(root, '.cache/output-history');
fs.mkdirSync(output, { recursive: true });
const runtime = `
const host={id:'h1',name:'日志测试主机',address:'192.0.2.11',port:22,user:'tester',policy:'auto',production:false,fingerprint:''};
const make=(id,name,state='succeeded',host_id='h1')=>({job_id:id,name,state,host_id,connection_id:'c1',caller:'fixture',idempotency_key:id,mode:'exec',created_at:'2026-11-27T08:00:00Z',updated_at:'2026-11-27T08:00:00Z',env_overrides:[],cwd:'/tmp',interpreter:'sh',execution_digest:'fixture',target_address:'192.0.2.11',remote_user:'tester'});
const jobs=[make('complete','完整历史'),make('partial','部分历史'),make('pruned','已清理历史'),make('unretained','未保存输出'),make('live','运行任务','running'),make('deleted','已删除主机历史','succeeded','gone')];
const f={jobs,calls:[],listeners:[],fail:false,failSave:false,hold:false,releaseOutput:null,pendingReads:0,policy:{retention_days:30,max_bytes:2147483648,max_record_bytes:104857600}};
window.outputFixture=f;
f.emit=()=>f.listeners.slice().forEach(fn=>fn());
export const Events={On:(_,fn)=>{f.listeners.push(fn);return()=>{f.listeners=f.listeners.filter(x=>x!==fn)}}};
export const Call={ByName:async(full,...args)=>{
 const method=full.split('.').at(-1);f.calls.push({method,args});
 if (method === 'SetLanguage') return;
 if(method==='Snapshot')return {snapshot:{hosts:[host],workspaces:[],connections:[],jobs:structuredClone(jobs),pending_approvals:[],approval_grants:[],trust:[],authentication:[],deleted_hosts:[{id:'gone',name:'原主机',address:'192.0.2.22',port:22,user:'tester'}],privacy:{mode:'off',scope:'all',revision:1},sleep_held:false},notification_notice:''};
 if(method==='Terminals')return {items:[]};
 if(method==='ConnectionSummaries')return [];
 if(method==='ChangeHistory'){
   const failed=await new Promise(resolve=>{f.finishHistory=resolve});
   delete f.finishHistory;
   if(failed)throw new Error('旧任务清理失败');
   if(args[2])jobs.splice(jobs.findIndex(j=>j.job_id===args[0]),1);
   return;
 }
 if(method==='Jobs')return {items:structuredClone(jobs)};
 if(method==='Details'){
   const found=jobs.find(j=>j.job_id===args[0]);
   // Background refreshes of the previous selection must not trigger the deliberate render failure.
   const script=f.badDetail && args[0]==='complete'?{invalid:'controlled render failure'}:found?.file_apply?JSON.stringify({metadata:{uid:0,gid:0},path:found.file_apply.path,size:found.file_apply.size}):found?.inspection?JSON.stringify(found.inspection):'printf fixture';
   return {job:structuredClone(found),script,risks:args[0]==='partial'?[]:args[0]==='unretained'?undefined:null,execution:{env:null,interpreter:'sh',cwd:'/tmp',schema_version:1,run_timeout_ms:600000},delivered_through_seq:0};
 }
 if(method==='OutputLogPolicy')return structuredClone(f.policy);
 if(method==='SaveOutputLogPolicy'){
   if(f.failSave)throw {cause:{code:'IO_ERROR',message:'隔离测试：保存失败'}};
   f.policy=structuredClone(args[0]);return;
 }
 if(method==='ResolveUnresolvedJob'){
   const found=jobs.find(j=>j.job_id===args[0]);
   if(found){found.resolved_manually=true;found.resolution_note=args[1]||'已人工核实远端状态';found.updated_at='2026-11-28T10:00:00Z';f.emit();}
   return structuredClone(found);
 }
 if(method==='Output'){
   const [id,after]=args;
   if(f.hold&&id==='complete')await new Promise(resolve=>{f.releaseOutput=resolve});
   if(f.fail)throw {cause:{code:'IO_ERROR',message:'隔离测试：读取失败'}};
   let state='complete',events=[],last=6,committed=6,missing=0,reason='',pending=false;
   const ev=(seq,text)=>({seq,stream:'stdout',text:text+'\\n'});
   if(id==='complete'||id==='deleted'){
     if(after===0)events=[ev(1,'PAGE-A-one'),ev(2,'PAGE-A-two')];
     else if(after===2)events=[ev(3,'PAGE-B-one'),ev(4,Array.from({length:400},(_,i)=>'PAGE-B-line-'+i).join('\\n'))];
     else if(after===4)events=[ev(5,'PAGE-C-one'),ev(6,'PAGE-C-two')];
   }else if(id==='partial'){state='partial';last=9;committed=1;missing=2;reason='queue_full';events=after===0?[ev(1,'SAVED-PREFIX')]:[];}
   else if(id==='pruned'){state='pruned';committed=0;}
   else if(id==='unretained'){state='unretained';committed=0;}
   else if(id==='exec-unknown'||id==='exec-disconnected'||id==='file-change'||id==='inspect-pulse'){last=committed=0;}
   else if(id==='live'){
     const done=jobs.find(j=>j.job_id===id).state==='succeeded';
     last=committed=done?2:1;state=done?'complete':'recording';
     if(done&&f.pendingReads++===0){state='recording';pending=true;committed=1;}
     events=[ev(1,'LIVE-FIRST'),...(committed===2?[ev(2,'LIVE-FINAL')]:[])].filter(e=>e.seq>after);
   }
   const next=events.at(-1)?.seq??after;
   return {events,next_after:next,last_seq:last,first_available_seq:1,has_more:next<committed,log:{state,last_seq:last,committed_seq:committed,missing_from:missing,saved_bytes:512,reason,pending}};
 }
 throw Error('Unexpected fixture RPC: '+method);
}};
`;
const server = spawn(process.execPath, [path.join(root,'frontend/node_modules/vite/bin/vite.js'),'--config',path.join(__dirname,'../fixtures/privacy-vite.config.mts'),'--port','5198'],{cwd:root,stdio:['ignore','pipe','pipe']});
let ready=false,failure,log='';
server.stdout.on('data',data=>{log+=data;if(data.toString().includes('http://127.0.0.1:5198/'))ready=true});
server.stderr.on('data',data=>log+=data);
server.on('error',error=>failure=error);
server.on('exit',code=>failure=new Error('Vite exited: '+code));
const delay=ms=>new Promise(resolve=>setTimeout(resolve,ms));
(async()=>{
 let browser;
 try{
  for(let n=0;!ready&&n<100;n++){if(failure)throw failure;await delay(100)}
  assert.ok(ready,log);
  browser=await chromium.launch({headless:true,...(process.env.WINGSH_CHROME?{executablePath:process.env.WINGSH_CHROME}:{})});
  const page=await browser.newPage({ locale: 'zh-CN', viewport:{width:1280,height:900}});
  page.setDefaultTimeout(10000);
  const errors=[];page.on('pageerror',e=>{errors.push(e.message);console.error(e.stack)});
  await page.route('**/tests/fixtures/privacy-runtime.ts*',route=>route.fulfill({contentType:'application/javascript',body:runtime}));
  await page.goto('http://127.0.0.1:5198');
  const tasks=()=>page.locator('[aria-label="任务与回放"]:not([hidden])');
  await page.getByRole('button',{name:'任务与回放',exact:true}).click();
  const choose=async name=>{await tasks().locator('.feed-item').filter({hasText:name}).click()};
  const content=()=>tasks().locator('.output');
  await choose('完整历史');
  await content().getByText('PAGE-A-one',{exact:true}).waitFor();
  await tasks().getByRole('button',{name:'下一页',exact:true}).click();
  await content().getByText('PAGE-B-one',{exact:true}).waitFor();
  assert.equal(await content().getByText('PAGE-A-one',{exact:true}).count(),0);
  // The original blur occurred after the virtual window moved away from row zero.
  await content().evaluate(el=>{el.scrollTop=3375});
  const middle=content().getByText('PAGE-B-line-170',{exact:true});
  await middle.waitFor();
  assert.equal(await content().getByText('PAGE-B-one',{exact:true}).count(),0);
  const rows=content().locator('.output-rows');
  assert.equal(await rows.evaluate(el=>getComputedStyle(el).transform),'none','scrolling must not resample the text layer');
  assert.ok(await middle.evaluate(el=>{
    const row=el.getBoundingClientRect(), viewport=el.closest('.output').getBoundingClientRect();
    return row.top>=viewport.top && row.bottom<=viewport.bottom;
  }),'the rendered row must also be inside the viewport');
  await content().evaluate(el=>{el.scrollTop=0});
  await content().getByText('PAGE-B-one',{exact:true}).waitFor();
  await tasks().getByRole('button',{name:'下一页',exact:true}).click();
  await content().getByText('PAGE-C-two',{exact:true}).waitFor();
  assert.equal(await tasks().getByRole('button',{name:'下一页',exact:true}).isDisabled(),true);
  await tasks().getByRole('button',{name:'上一页',exact:true}).click();
  await content().getByText('PAGE-B-one',{exact:true}).waitFor();
  await tasks().getByRole('button',{name:'从头查看',exact:true}).click();
  await content().getByText('PAGE-A-one',{exact:true}).waitFor();
  await page.screenshot({path:path.join(output,'history-1280.png')});

  await page.evaluate(()=>window.outputFixture.fail=true);
  await tasks().getByRole('button',{name:'从头查看',exact:true}).click();
  await tasks().getByRole('alert').filter({hasText:'隔离测试：读取失败'}).waitFor();
  const failedCount=await page.evaluate(()=>window.outputFixture.calls.filter(c=>c.method==='Output').length);
  await delay(600);
  assert.equal(await page.evaluate(()=>window.outputFixture.calls.filter(c=>c.method==='Output').length),failedCount,'read failures retried without user action');
  await page.evaluate(()=>window.outputFixture.fail=false);
  await tasks().getByRole('button',{name:'重试读取',exact:true}).click();
  await content().getByText('PAGE-A-one',{exact:true}).waitFor();

  await choose('部分历史');
  await tasks().getByText(/后续部分未确认保存/).waitFor();
  await content().getByText('SAVED-PREFIX',{exact:true}).waitFor();
  await page.evaluate(()=>window.outputFixture.hold=true);
  await choose('完整历史');
  await page.waitForFunction(()=>Boolean(window.outputFixture.releaseOutput));
  await choose('部分历史');
  await content().getByText('SAVED-PREFIX',{exact:true}).waitFor();
  await page.evaluate(()=>{window.outputFixture.hold=false;window.outputFixture.releaseOutput()});
  await delay(100);
  assert.equal(await content().getByText('PAGE-A-one',{exact:true}).count(),0,'stale response overwrote new job');
  await choose('已清理历史');
  await tasks().getByText('输出已按保留规则清理，历史记录仍保留。',{exact:true}).waitFor();
  await choose('未保存输出');
  await tasks().getByText('此任务没有可回放的持久化输出。',{exact:true}).waitFor();
  await choose('运行任务');
  await content().getByText('LIVE-FIRST',{exact:true}).waitFor();
  await page.evaluate(()=>{const f=window.outputFixture;Object.assign(f.jobs.find(j=>j.job_id==='live'),{state:'succeeded',updated_at:'2026-11-27T08:01:00Z'});f.emit()});
  await content().getByText('LIVE-FINAL',{exact:true}).waitFor();
  assert.equal(await content().getByText('LIVE-FIRST',{exact:true}).count(),1);
  assert.equal(await content().getByText('LIVE-FINAL',{exact:true}).count(),1);
  await tasks().getByRole('button',{name:'从头查看',exact:true}).waitFor();
  assert.equal(await tasks().getByRole('button',{name:'下一页',exact:true}).count(),0,'single page has no next page');
  assert.equal(await tasks().getByRole('button',{name:'上一页',exact:true}).count(),0);

  await tasks().getByRole('button',{name:'日志保留设置',exact:true}).click();
  const settingsDlg=page.getByRole('dialog',{name:'设置',exact:true});
  await settingsDlg.waitFor();
  await settingsDlg.getByLabel('保留天数',{exact:true}).fill('14');
  await page.evaluate(()=>window.outputFixture.failSave=true);
  await settingsDlg.getByRole('button',{name:'保存保留设置',exact:true}).click();
  await settingsDlg.getByRole('alert').filter({hasText:'隔离测试：保存失败'}).waitFor();
  assert.equal(await settingsDlg.getByLabel('保留天数',{exact:true}).inputValue(),'14');
  await page.evaluate(()=>window.outputFixture.failSave=false);
  await settingsDlg.getByRole('button',{name:'保存保留设置',exact:true}).click();
  await settingsDlg.getByText('日志保留设置已保存。',{exact:true}).waitFor();
  assert.equal(await page.evaluate(()=>window.outputFixture.policy.retention_days),14);
  await settingsDlg.getByRole('button',{name:'关闭窗口',exact:true}).click();
  await settingsDlg.waitFor({state:'detached'});
  await choose('已删除主机历史');
  await content().getByText('PAGE-A-one',{exact:true}).waitFor();
  await tasks().getByRole('button',{name:'下一页',exact:true}).click();
  await content().getByText('PAGE-B-one',{exact:true}).waitFor();
  // Unknown executions retain verification actions after a lost connection.
  await page.evaluate(()=>{
    const f=window.outputFixture,base=f.jobs[0];
    f.jobs.push({...base,job_id:'exec-unknown',name:'零落地未知任务',mode:'exec',state:'unknown',updated_at:'2026-11-28T08:00:00Z'},
      {...base,job_id:'exec-disconnected',name:'连接中断任务',state:'unknown',updated_at:'2026-11-28T08:00:00Z'});
    f.emit();
  });
  await choose('零落地未知任务');
  // Sidebar routes attention items to the dedicated "待办" tab so the project tree keeps full height.
  assert.equal(await page.locator('.sb-priority').count(),0,'sidebar should not stack a separate priority box above the project tree');
  const sbTabs=page.getByRole('tablist',{name:'侧栏视图切换',exact:true});
  const attentionTab=sbTabs.getByRole('tab',{name:/^待办/});
  await attentionTab.getByText('2',{exact:true}).waitFor();
  await attentionTab.click();
  assert.equal(await attentionTab.getAttribute('aria-selected'),'true');
  await page.locator('.sb-attention-list').getByText('零落地未知任务',{exact:true}).waitFor();
  await page.locator('.sb-attention-list').getByText('连接中断任务',{exact:true}).waitFor();
  await page.locator('.sb-attention-list').getByRole('button').filter({hasText:'零落地未知任务'}).click();
  await tasks().getByRole('button',{name:'确认已核实',exact:true}).waitFor();
  await page.screenshot({path:path.join(output,'sidebar-attention-tab-1280.png')});
  await sbTabs.getByRole('tab',{name:'项目',exact:true}).click();
  await tasks().locator('.feed-item').filter({hasText:'零落地未知任务'}).getByText('远端状态未知 · 请核实后确认',{exact:true}).waitFor();
  await tasks().getByText('请先在服务器上核实进程或文件状态，确认后标记已核实。',{exact:true}).waitFor();
  await tasks().getByRole('button',{name:'确认已核实',exact:true}).waitFor();
  await tasks().getByRole('button',{name:'写备注…',exact:true}).waitFor();
  await tasks().getByRole('tab',{name:'脚本',exact:true}).click();
  await tasks().getByText('非交互执行',{exact:true}).waitFor();
  await tasks().getByRole('tab',{name:'执行信息',exact:true}).click();
  await tasks().getByText('运行期限',{exact:true}).waitFor();
  await page.screenshot({path:path.join(output,'exec-evidence-1280.png')});
  await choose('连接中断任务');
  await tasks().locator('.feed-item').filter({hasText:'连接中断任务'}).getByText('远端状态未知 · 请核实后确认',{exact:true}).waitFor();
  await tasks().getByRole('button',{name:'确认已核实',exact:true}).waitFor();
  await tasks().getByRole('tab',{name:'执行信息',exact:true}).click();
  await tasks().getByText('运行期限',{exact:true}).waitFor();
  await tasks().getByText('运行期限',{exact:true}).waitFor();
  await page.screenshot({path:path.join(output,'disconnected-execution-1280.png')});
  // Structured file/inspection jobs show human-readable previews and narrow 3-pane tabbar never wraps vertically or clips.
  await page.evaluate(()=>{
    const f=window.outputFixture,base=f.jobs[0];
    f.jobs.push(
      {...base,job_id:'file-change',name:'文件变更 · config',mode:'exec',state:'expired',file_apply:{change_id:'chg-1',path:'/etc/demo/config.conf',before_sha256:'aaa',after_sha256:'bbb',size:128,mode:420},updated_at:'2026-11-28T09:00:00Z'},
      {...base,job_id:'inspect-pulse',name:'巡检 · pulse',mode:'exec',state:'succeeded',inspection:{kind:'pulse'},updated_at:'2026-11-28T09:01:00Z'}
    );
    f.emit();
  });
  await page.setViewportSize({width:1150,height:820});
  await page.getByRole('button',{name:'AI 待审批',exact:true}).click();
  await page.locator('[aria-label="AI 审批抽屉"]').waitFor();
  await choose('文件变更 · config');
  const strip=tasks().locator('.output-script-strip');
  await strip.getByText('修改 /etc/demo/config.conf',{exact:true}).waitFor();
  assert.equal(await strip.getByText(/metadata/).count(),0,'file preview leaked raw JSON');
  await strip.getByRole('button',{name:'查看变更',exact:true}).waitFor();
  await delay(250);
  const geom=await tasks().locator('.md-detail-pane').evaluate(pane=>{
    const pr=pane.getBoundingClientRect();
    const bar=pane.querySelector('.sub-tabbar').getBoundingClientRect();
    const meta=pane.querySelector('.output-meta-bar')?.getBoundingClientRect();
    const tools=pane.querySelector('.task-detail-tools').getBoundingClientRect();
    const tabs=[...pane.querySelectorAll('.sub-tab')].map(el=>({text:el.textContent.trim(),h:el.getBoundingClientRect().height,r:el.getBoundingClientRect().right}));
    return {paneRight:pr.right,barBottom:bar.bottom,metaTop:meta?meta.top:bar.bottom,toolsRight:tools.right,tabs};
  });
  for(const t of geom.tabs){
    assert.ok(t.h<=42,`tab "${t.text}" wrapped vertically: height=${t.h}`);
    assert.ok(t.r<=geom.paneRight+1,`tab "${t.text}" overflowed pane right`);
  }
  assert.ok(geom.barBottom<=geom.metaTop+1,`sub-tabbar overlapped output meta bar: ${geom.barBottom} > ${geom.metaTop}`);
  assert.ok(geom.toolsRight<=geom.paneRight+1,`task-detail-tools clipped past right edge: ${geom.toolsRight} > ${geom.paneRight}`);
  await page.screenshot({path:path.join(output,'history-narrow-dock-1150.png')});
  await choose('巡检 · pulse');
  await strip.getByText('CPU 与系统负载',{exact:true}).waitFor();
  assert.equal(await strip.getByText(/"kind"/).count(),0,'inspection preview leaked raw JSON');
  await strip.getByRole('button',{name:'查看参数',exact:true}).waitFor();
  await page.getByRole('button',{name:'AI 待审批',exact:true}).click();

  await choose('零落地未知任务');
  // One-click confirmation resolves the job directly without opening the optional note input.
  await tasks().getByRole('button',{name:'确认已核实',exact:true}).click();
  await tasks().getByText('已人工确认（保留原状态）',{exact:true}).waitFor();
  const verifiedRow=tasks().locator('.feed-item').filter({hasText:'零落地未知任务'});
  await verifiedRow.getByText('已人工核实 · 远端状态未知',{exact:true}).waitFor();
  await tasks().locator('.job-result').getByText('已人工核实 · 远端状态未知',{exact:true}).waitFor();
  assert.equal(await verifiedRow.locator('.sdot.unknown').count(),0);
  await tasks().locator('.feed-item').filter({hasText:'连接中断任务'}).getByText('远端状态未知 · 请核实后确认',{exact:true}).waitFor();
  await attentionTab.getByText('1',{exact:true}).waitFor();
  assert.deepEqual(await page.evaluate(() => window.outputFixture.jobs
    .filter(j => ['exec-unknown', 'exec-disconnected'].includes(j.job_id))
    .map(j => ({id:j.job_id,state:j.state,resolved:!!j.resolved_manually}))), [
      {id:'exec-unknown',state:'unknown',resolved:true},
      {id:'exec-disconnected',state:'unknown',resolved:false},
    ], 'verification must resolve only the selected job and retain its execution state');
  await attentionTab.click();
  await page.locator('.sb-attention-list').getByText('连接中断任务',{exact:true}).waitFor();
  assert.equal(await page.locator('.sb-attention-list').getByText('零落地未知任务',{exact:true}).count(),0);
  await sbTabs.getByRole('tab',{name:'项目',exact:true}).click();
  await page.setViewportSize({width:860,height:760});
  await page.screenshot({path:path.join(output,'history-860.png')});
  assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'page overflows horizontally');
  for(const failed of [true,false]){
    await choose('部分历史');
    await tasks().getByRole('button',{name:'永久清理…',exact:true}).click();
    await tasks().getByRole('button',{name:'确认永久清理',exact:true}).click();
    await page.waitForFunction(()=>!!window.outputFixture.finishHistory);
    await choose('已清理历史');
    await tasks().getByRole('button',{name:'永久清理…',exact:true}).click();
    await page.evaluate(failed=>window.outputFixture.finishHistory(failed),failed);
    if(failed)await page.getByText(/任务 partial 操作失败/).waitFor();
    else await tasks().locator('.feed-item').filter({hasText:'部分历史'}).waitFor({state:'detached'});
    assert.ok(await tasks().locator('.feed-item.active').filter({hasText:'已清理历史'}).isVisible());
    assert.equal(await tasks().getByText(/旧任务清理失败/).count(),0);
    assert.ok(await tasks().getByRole('button',{name:'确认永久清理',exact:true}).isEnabled());
  }
  // A rendering failure stays within history; navigation and explicit recovery remain usable.
  await page.evaluate(()=>window.outputFixture.badDetail=true);
  await choose('完整历史');
  await tasks().getByRole('heading',{name:'历史记录显示异常',exact:true}).waitFor();
  await page.getByRole('button',{name:'连接库',exact:true}).click();
  await page.locator('.page-wrap[aria-label="连接库"]:not([hidden])').waitFor();
  await page.getByRole('button',{name:'任务与回放',exact:true}).click();
  await tasks().getByRole('button',{name:'重新加载历史',exact:true}).waitFor();
  await page.screenshot({path:path.join(output,'history-error-recovery-860.png')});
  await page.evaluate(()=>window.outputFixture.badDetail=false);
  await tasks().getByRole('button',{name:'重新加载历史',exact:true}).click();
  await choose('完整历史');
  await content().getByText('PAGE-A-one',{exact:true}).waitFor();
  await tasks().getByRole('tab',{name:'脚本',exact:true}).click();
  await tasks().getByLabel('完整脚本',{exact:true}).getByText('fixture',{exact:false}).waitFor();
  assert.equal(await tasks().getByLabel('脚本风险提示').count(),0,'null risks should render no findings');
  assert.equal(await page.evaluate(()=>window.outputFixture.calls.filter(c=>/^(Connect|TerminalOpen|TerminalInput)$/.test(c.method)).length),0,'read-only history opened SSH');
  assert.deepEqual(errors,[]);
  console.log('PASS: null/empty/omitted risks, history error isolation and recovery, history paging, explicit retry, stale response isolation, partial/pruned/unretained, live final commit, policy save failure/recovery, deleted-host read-only history, 1280/860 layouts');
 }finally{
  if(browser)await browser.close();server.kill();fs.writeFileSync(path.join(output,'server.log'),log);
 }
})().catch(error=>{console.error(error);process.exitCode=1});
