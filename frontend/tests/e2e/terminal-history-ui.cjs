// Isolated Wails runtime: no user databases, SSH transport, or production hosts.
const assert=require('node:assert/strict');
const path=require('node:path');
const fs=require('node:fs');
const {spawn}=require('node:child_process');
const {chromium}=require(process.env.WINGSH_PLAYWRIGHT_MODULE||'playwright');
const root=path.resolve(__dirname,'../../..');
const output=path.join(root,'.cache/terminal-history');fs.mkdirSync(output,{recursive:true});
const runtime=`
const host={id:'h1',name:'隔离录制主机',address:'192.0.2.11',port:22,user:'tester',policy:'auto',production:false,fingerprint:''};
const session=(id,name,state='closed')=>({terminal:{id,host_id:'h1',connection_id:'c1',state,input_owner:'human',created_by_ai:false,read_allowed:false,created_at:'2026-11-27T08:00:00Z'},host_name:name,address:'192.0.2.11',port:22,user:'tester',columns:80,rows:12,ended_at:state==='closed'?'2026-11-27T08:05:00Z':undefined,interrupted:id==='partial'});
const sessions=[session('term_a','第一条终端'),session('term_b','第二条终端'),session('partial','异常退出终端'),session('pruned','已清理终端'),session('active','活动终端','ready')];
const f={calls:[],listeners:[],fail:false,hold:false,release:null,purgeFail:false,sessions};window.terminalHistoryFixture=f;
export const Events={On:(_,fn)=>{f.listeners.push(fn);return()=>{f.listeners=f.listeners.filter(x=>x!==fn)}}};
export const Call={ByName:async(full,...args)=>{
 const method=full.split('.').at(-1);f.calls.push({method,args});
 if (method === 'SetLanguage') return;
 if(method==='Snapshot')return {snapshot:{hosts:[host],workspaces:[],connections:[],jobs:[],pending_approvals:[],approval_grants:[],trust:[],authentication:[],deleted_hosts:[],privacy:{mode:'off',scope:'all',revision:1},sleep_held:false},notification_notice:''};
 if(method==='Terminals')return {items:[]};if(method==='ConnectionSummaries')return [];if(method==='Jobs')return {items:[]};
 if(method==='TerminalHistory')return {items:structuredClone(sessions)};
 if(method==='TerminalHistoryRead'){
  const [id,after,tail]=args;
  if(f.hold&&id==='term_a')await new Promise(resolve=>{f.release=resolve});
  if(f.fail)throw {cause:{code:'IO_ERROR',message:'隔离测试：读取失败'}};
  const log={state:id==='partial'?'partial':id==='pruned'?'pruned':id==='active'?'recording':'complete',last_seq:6,committed_seq:6,saved_bytes:2048,missing_from:id==='partial'?7:0,reason:id==='partial'?'app_interrupted':''};
  const page={session:structuredClone(sessions.find(v=>v.terminal.id===id)),log,events:[],next_after:after,has_more:false};
  if(id==='pruned')return page;
  if(tail){page.screen={columns:80,rows:12,lines:[],ansi:'\\x1bc'+id+'-TAIL\\r\\n\\x1b[6n\\x1b[c',applied_through_seq:6,screen_epoch:1};page.next_after=6;}
  else if(after===0){page.events=[{seq:1,data:btoa(id+'-HEAD\\r\\n')},{seq:2,kind:'resize',columns:100,rows:16}];page.next_after=2;page.has_more=true;}
  else{page.events=[{seq:3,data:btoa(id+'-NEXT\\r\\n')}];page.next_after=6;}
  return page;
 }
 if(method==='PurgeTerminalHistory'){
  if(f.purgeFail)throw {cause:{code:'IO_ERROR',message:'隔离测试：删除失败'}};
  sessions.splice(sessions.findIndex(v=>v.terminal.id===args[0]),1);return;
 }
 if(method==='OutputLogPolicy')return {retention_days:30,max_bytes:2147483648,max_record_bytes:104857600};
 throw Error('Unexpected fixture RPC: '+method);
}};
`;
const server=spawn(process.execPath,[path.join(root,'frontend/node_modules/vite/bin/vite.js'),'--config',path.join(__dirname,'../fixtures/privacy-vite.config.mts'),'--port','5199'],{cwd:root,stdio:['ignore','pipe','pipe']});
let ready=false,failure,log='';
server.stdout.on('data',data=>{log+=data;if(data.toString().includes('http://127.0.0.1:5199/'))ready=true;});
server.stderr.on('data',data=>log+=data);server.on('error',e=>failure=e);server.on('exit',code=>failure=new Error('Vite exited: '+code));
const delay=ms=>new Promise(resolve=>setTimeout(resolve,ms));
(async()=>{
 let browser;
 try{
  for(let n=0;!ready&&n<100;n++){if(failure)throw failure;await delay(100);}assert.ok(ready,log);
  browser=await chromium.launch({headless:true,...(process.env.WINGSH_CHROME?{executablePath:process.env.WINGSH_CHROME}:{})});
  const page=await browser.newPage({ locale: 'zh-CN', colorScheme:'dark', viewport:{width:1280,height:900}});page.setDefaultTimeout(10000);
  const errors=[];page.on('pageerror',e=>errors.push(e.message));
  await page.route('**/tests/fixtures/privacy-runtime.ts*',route=>route.fulfill({contentType:'application/javascript',body:runtime}));
  await page.goto('http://127.0.0.1:5199');
  await page.getByRole('button',{name:'任务与回放',exact:true}).click();
  await page.getByRole('button',{name:'交互终端',exact:true}).click();
  const view=()=>page.locator('[aria-label="交互终端历史"]');
  const choose=async name=>view().locator('.feed-item').filter({hasText:name}).click();
  const screen=()=>view().locator('.terminal-replay-viewport');
  await choose('第一条终端');
  await view().getByText('已载入末尾画面',{exact:true}).waitFor();
  assert.equal(await view().locator('.feed-item').filter({hasText:'term_a'}).count(),0,'raw terminal ID leaked in history list');
  await screen().locator('textarea').focus();
  await page.keyboard.type('DO-NOT-SEND');await page.keyboard.press('Enter');
  await view().getByRole('button',{name:'从头查看',exact:true}).click();
  await view().getByText('可加载后续记录',{exact:true}).waitFor();
  await view().getByRole('button',{name:'加载后续记录',exact:true}).click();
  await view().getByText('已载入至末尾',{exact:true}).waitFor();
  await view().getByRole('textbox',{name:'搜索已载入终端历史'}).fill('term_a-NEXT');
  await view().getByRole('button',{name:'查找',exact:true}).click();
  await view().getByText('已定位匹配',{exact:true}).waitFor();
  const reads=()=>page.evaluate(()=>window.terminalHistoryFixture.calls.filter(c=>c.method==='TerminalHistoryRead').length);
  const readsBeforeTheme=await reads();
  const replay=await screen().locator('.xterm').elementHandle();
  await page.getByRole('button',{name:/^设置/}).first().click();
  const settings=page.getByRole('dialog',{name:'设置',exact:true});
  await settings.getByRole('button',{name:'外观',exact:true}).click();
  await settings.getByRole('radio',{name:'松林暮色'}).check();
  await settings.getByRole('button',{name:'关闭窗口',exact:true}).click();
  await view().getByText('已定位匹配',{exact:true}).waitFor();
  assert.equal(await replay.evaluate(node=>node.isConnected),true);
  assert.equal(await reads(),readsBeforeTheme,'changing colors reloaded the recording');
  await view().getByRole('textbox',{name:'搜索已载入终端历史'}).fill('changed');
  assert.equal(await view().locator('.term-search-count').count(),0,'previous search count remained');
  assert.equal(await view().getByRole('button',{name:'刷新已保存记录'}).count(),0);
  // Failed read retries the same cursor without replaying already applied bytes.
  await page.evaluate(()=>window.terminalHistoryFixture.fail=true);
  await view().getByRole('button',{name:'查看末尾',exact:true}).click();
  await view().getByRole('alert').filter({hasText:'隔离测试：读取失败'}).waitFor();
  await page.evaluate(()=>window.terminalHistoryFixture.fail=false);
  await view().getByRole('button',{name:'重试读取',exact:true}).click();
  await view().getByText('已载入末尾画面',{exact:true}).waitFor();
  // Switch away while an old RPC is pending. Its eventual result must be ignored.
  await page.evaluate(()=>{window.terminalHistoryFixture.hold=true;window.terminalHistoryFixture.release=null});
  await view().getByRole('button',{name:'从头查看',exact:true}).click();
  await page.waitForFunction(()=>window.terminalHistoryFixture.release!==null);
  await choose('第二条终端');await view().getByText('已载入末尾画面',{exact:true}).waitFor();
  await page.evaluate(()=>{window.terminalHistoryFixture.hold=false;window.terminalHistoryFixture.release()});
  await view().getByRole('textbox',{name:'搜索已载入终端历史'}).fill('term_a');
  await view().getByRole('button',{name:'查找',exact:true}).click();
  await view().getByText('已载入内容无匹配',{exact:true}).waitFor();
  await view().locator('.feed-item').filter({hasText:'异常退出终端'}).getByText('异常退出',{exact:true}).waitFor();
  await choose('异常退出终端');await view().getByText(/输出部分缺失/).waitFor();
  await choose('已清理终端');await view().getByText(/输出已按保留规则清理/).waitFor();
  await choose('活动终端');await view().getByRole('button',{name:'刷新已保存记录'}).waitFor();assert.equal(await view().getByRole('button',{name:'删除终端历史…',exact:true}).isDisabled(),true);
  await choose('第二条终端');
  await view().getByRole('button',{name:'删除终端历史…',exact:true}).click();
  await page.evaluate(()=>window.terminalHistoryFixture.purgeFail=true);
  await view().getByRole('button',{name:'确认删除终端历史',exact:true}).click();
  await view().getByRole('alert').filter({hasText:'隔离测试：删除失败'}).waitFor();
  assert.equal(await view().locator('.feed-item').filter({hasText:'第二条终端'}).count(),1);
  await page.evaluate(()=>window.terminalHistoryFixture.purgeFail=false);
  await view().getByRole('button',{name:'确认删除终端历史',exact:true}).click();
  await view().locator('.feed-item').filter({hasText:'第二条终端'}).waitFor({state:'detached'});
  await choose('第一条终端');await view().getByText('已载入末尾画面',{exact:true}).waitFor();
  await page.getByText('终端历史已删除',{exact:true}).waitFor({state:'hidden'});
  const details=view().getByRole('button',{name:'会话详情',exact:true});
  await details.click();
  await view().getByText('term_a',{exact:true}).waitFor();
  await details.click();
  await view().getByText('term_a',{exact:true}).waitFor({state:'hidden'});
  for(const width of [1280,860]) {
    await page.setViewportSize({width,height:width===860?760:900});
    await page.waitForFunction(()=>{
      const sidebar=document.querySelector('.sidebar.collapsed');
      return !sidebar || sidebar.getBoundingClientRect().width===0;
    });
    await page.evaluate(async()=>{
      await document.fonts.ready;
      await new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)));
      await Promise.allSettled(document.getAnimations().filter(a=>a instanceof CSSTransition).map(a=>a.finished));
    });
    await page.locator('.app-window').screenshot({path:path.join(output,'replay-'+width+'.png'),animations:'disabled'});
    assert.equal(await page.locator('.app-window').count(),1);
    assert.equal(await page.locator('footer.status-footer').evaluate(el=>Math.round(el.getBoundingClientRect().bottom)),page.viewportSize().height);
    assert.ok(await screen().evaluate(el=>el.getBoundingClientRect().top<240),'too much space above replay');
    assert.ok(await view().locator('.terminal-history-detail').evaluate(el=>el.scrollHeight<=el.clientHeight+1),'session frame overflow');
    assert.ok(await view().locator('.terminal-replay-bar').evaluate(el=>el.scrollWidth<=el.clientWidth));
  }
  await choose('异常退出终端');
  await view().getByText(/输出部分缺失/).waitFor();
  await page.screenshot({path:path.join(output,'history-partial.png'),animations:'disabled'});
  const compact=await browser.newPage({locale:'zh-CN',viewport:{width:860,height:760}});
  await compact.route('**/tests/fixtures/privacy-runtime.ts*',route=>route.fulfill({contentType:'application/javascript',body:runtime}));
  await compact.goto('http://127.0.0.1:5199');
  await compact.getByRole('button',{name:'任务与回放',exact:true}).click();
  await compact.getByRole('button',{name:'交互终端',exact:true}).click();
  await compact.locator('.feed-item').filter({hasText:'第一条终端'}).click();
  await compact.getByText('已载入末尾画面',{exact:true}).waitFor();
  await compact.locator('.app-window').screenshot({path:path.join(output,'replay-direct.png'),animations:'disabled'});
  await compact.close();
  const forbidden=await page.evaluate(()=>window.terminalHistoryFixture.calls.filter(c=>['TerminalOpen','TerminalWrite','TerminalClose','TerminalResize','TerminalAccess','Open','Run','Start'].includes(c.method)));
  assert.deepEqual(forbidden,[],'readonly history opened a remote write path');assert.deepEqual(errors,[]);
  console.log('PASS: tail/head, resize, pagination/search, error/retry, stale results, partial/pruned, active deletion guard, purge failure/retry, readonly input/query isolation, screenshots');
 }finally{if(browser)await browser.close();server.kill();fs.writeFileSync(path.join(output,'server.log'),log);}
})().catch(e=>{console.error(e);process.exitCode=1});
