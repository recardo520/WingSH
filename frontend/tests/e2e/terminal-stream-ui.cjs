// Real xterm with isolated Wails transport; never opens SSH or application data.
const assert = require('node:assert/strict');
const path = require('node:path');
const fs = require('node:fs');
const {spawn} = require('node:child_process');
const {chromium} = require(process.env.WINGSH_PLAYWRIGHT_MODULE || 'playwright');
const root = path.resolve(__dirname, '../../..');
const output = path.join(root, '.cache/terminal-stream');
fs.mkdirSync(output, {recursive:true});
const runtime = `
const host={id:'h1',name:'连续输出回归',address:'192.0.2.11',port:22,user:'tester',policy:'auto',production:false};
const terminal={id:'t1',number:1,host_id:'h1',connection_id:'c1',state:'ready',input_owner:'human',control_mode:'human',read_allowed:true,created_at:'2026-11-29T08:00:00Z'};
const f={calls:[],events:[],epoch:1,columns:100,rows:30,listeners:[],wake:null,expired:false,resets:0,rendered:[],privacyHits:0,rawPageLimit:128,holdAfterSeq:null,releaseHeldRaw:null,hostSessionRenders:0,terminalTabRenders:0};
window.terminalStreamFixture=f;
f.emit=()=>f.listeners.slice().forEach(fn=>fn());
f.append=text=>{f.events.push({seq:f.events.length+1,data:btoa(unescape(encodeURIComponent(text)))});f.wake?.()};
f.resize=(columns,rows)=>{f.columns=columns;f.rows=rows;f.epoch++;f.events.push({seq:f.events.length+1,kind:'resize',columns,rows});f.wake?.()};
export const Events={On:(_,fn)=>{f.listeners.push(fn);return()=>{f.listeners=f.listeners.filter(x=>x!==fn)}}};
export const Call={ByName:async(full,...args)=>{
 const method=full.split('.').at(-1);f.calls.push({method,args});
 if(full==='Clipboard.Text')return f.readClipboard();
 if (method === 'SetLanguage') return;
 if(method==='Snapshot')return {snapshot:{hosts:[host],workspaces:[],connections:[{id:'c1',host_id:'h1',state:'ready'}],jobs:[],pending_approvals:[],approval_grants:[],trust:[],authentication:[],deleted_hosts:[],privacy:{mode:'rules',scope:'all',revision:1+f.privacyHits,session_hits:f.privacyHits},sleep_held:false},notification_notice:''};
 if(method==='Terminals')return {items:[structuredClone(terminal)]};
 if(method==='ConnectionSummaries')return [];
 if(method==='TerminalResize'){
  if(f.columns!==args[1]||f.rows!==args[2])f.resize(args[1],args[2]);
  return;
 }
 if(method==='TerminalRead'){
  const p=args[0];
  if(p.format==='screen')return {terminal:structuredClone(terminal),screen:{columns:f.columns,rows:f.rows,lines:[],ansi:f.expired?'RECOVERED-SCREEN\\r\\n':'fixture$ ',applied_through_seq:f.events.length,screen_epoch:f.epoch,cursor_x:0,cursor_y:0}};
  if(f.holdAfterSeq!==null&&p.after>=f.holdAfterSeq){
   await new Promise(resolve=>{f.releaseHeldRaw=()=>{f.releaseHeldRaw=null;f.holdAfterSeq=null;resolve()}});
  }
  if(!f.expired&&f.events.length<=p.after)await new Promise(resolve=>{
    const done=()=>{clearTimeout(timer);f.wake=null;resolve()};
    const timer=setTimeout(done,3000);f.wake=done;
  });
  if(f.expired){f.expired=false;throw {cause:{code:'CURSOR_EXPIRED',message:'fixture expired cursor'}}}
  const events=f.events.slice(p.after,p.after+f.rawPageLimit);
  const next=events.at(-1)?.seq??p.after;
  return {terminal:structuredClone(terminal),raw:{events,next_after:next,first_available_seq:1,has_more:next<f.events.length,screen_epoch:f.epoch}};
 }
 if(method==='TerminalWrite'){
   const data=args[0].data;
   f.append(decodeURIComponent(escape(atob(data))));return;
 }
 if (method === 'FileBackupUsage') return {count: 0, used_bytes: 0, max_bytes: 2147483648};
 if(method==='FileBackups')return {items:[],total:0};
 if(method==='SFTPList')return {path:'/',home:'/',entries:[],total_seen:0};
 if(method==='Pulse')return {state:'ok',sampled_at:'2026-11-30T10:00:00Z',text:'{"kind":"pulse","state":"ok","data":{"cpu":{"usage_percent":8.5,"interval_ms":100},"memory":{"total_bytes":8589934592,"available_bytes":4294967296},"disk":{"mount":"/","total_bytes":107374182400,"available_bytes":64424509440}}}'};
 throw Error('Unexpected fixture RPC: '+method);
}};
`;
const server = spawn(process.execPath, [path.join(root,'frontend/node_modules/vite/bin/vite.js'),'--config',path.join(__dirname,'../fixtures/privacy-vite.config.mts'),'--port','5196'], {cwd:root,stdio:['ignore','pipe','pipe']});
let ready=false, failure, log='';
server.stdout.on('data',data=>{log+=data;if(data.toString().includes('http://127.0.0.1:5196/'))ready=true});
server.stderr.on('data',data=>log+=data);
server.on('error',e=>failure=e);server.on('exit',code=>failure=new Error('Vite exited: '+code));
const delay=ms=>new Promise(resolve=>setTimeout(resolve,ms));
(async()=>{
 let browser,page;
 try{
  for(let n=0;!ready&&n<100;n++){if(failure)throw failure;await delay(100)}assert.ok(ready,log);
  browser=await chromium.launch({headless:true,...(process.env.WINGSH_CHROME?{executablePath:process.env.WINGSH_CHROME}:{})});
  page=await browser.newPage({ locale: 'zh-CN', colorScheme:'light', viewport:{width:1280,height:900}});page.setDefaultTimeout(10000);
  const errors=[];page.on('pageerror',e=>errors.push(e.message));
  await page.route('**/tests/fixtures/privacy-runtime.ts*',r=>r.fulfill({contentType:'application/javascript',body:runtime}));
  // Spy on the public xterm API only in this browser fixture, preserving the
  // production renderer and its asynchronous write callbacks unchanged.
  await page.route('**/src/shell/HostSessionView.tsx*',async route=>{
   const response=await route.fetch();const source=await response.text();
   const marker='function HostSessionView(';
   assert.ok(source.includes(marker),'HostSessionView render spy hook missing');
   const idx=source.indexOf('{',source.indexOf(')',source.indexOf(marker)));
   await route.fulfill({response,body:source.slice(0,idx+1)+'window.terminalStreamFixture.hostSessionRenders++;'+source.slice(idx+1)});
  });
  await page.route('**/src/features/terminal/TerminalTab.tsx*',async route=>{
   const response=await route.fetch();const source=await response.text();
   const marker='function TerminalTab(';
   assert.ok(source.includes(marker),'TerminalTab render spy hook missing');
   const idx=source.indexOf('{',source.indexOf(')',source.indexOf(marker)));
   await route.fulfill({response,body:source.slice(0,idx+1)+'window.terminalStreamFixture.terminalTabRenders++;'+source.slice(idx+1)});
  });
  await page.route('**/src/features/terminal/useTerminalXterm.ts*',async route=>{
   const response=await route.fetch();const source=await response.text();
   assert.ok(source.includes('term.open(container);'),'xterm fixture hook missing');
   await route.fulfill({response,body:source.replace('term.open(container);',`term.open(container);
    const fixture=window.terminalStreamFixture; fixture.term=term;
    const reset=term.reset.bind(term);term.reset=()=>{fixture.resets++;return reset()};
    const resize=term.resize.bind(term);term.resize=(cols,rows)=>{fixture.rendered.push({kind:'resize',cols,rows});return resize(cols,rows)};
    const write=term.write.bind(term);term.write=(chunk,cb)=>write(chunk,()=>{fixture.rendered.push({kind:'data',text:typeof chunk==='string'?chunk:new TextDecoder().decode(chunk),cols:term.cols,rows:term.rows});cb?.()});
   `)});
  });
  await page.goto('http://127.0.0.1:5196');
  await page.locator('.sb-host-terms button').first().click();
  await page.waitForFunction(()=>window.terminalStreamFixture.wake!==null);
  const text=()=>page.evaluate(()=>{const b=window.terminalStreamFixture.term.buffer.active;return Array.from({length:b.length},(_,i)=>b.getLine(i)?.translateToString(true)??'').join('\n')});
  const expectText=async needle=>page.waitForFunction(needle=>{const b=window.terminalStreamFixture.term.buffer.active;for(let i=0;i<b.length;i++)if(b.getLine(i)?.translateToString(true).includes(needle))return true;return false},needle);
  await page.evaluate(()=>{
   const f=window.terminalStreamFixture;
   f.append('\r\n'+Array.from({length:240},(_,i)=>'HISTORY-'+String(i).padStart(4,'0')).join('\r\n')+'\r\n');
  });
  await expectText('HISTORY-0239');assert.ok((await text()).includes('HISTORY-0000'));
  // xterm selections do not trigger a React render. Read the current selection on each menu open.
  const screen=page.locator('.terminal-keepalive:not([hidden]) .xterm-screen');
  const copyItem=page.getByRole('menuitem',{name:'复制选中内容'});
  const selected=await page.evaluate(()=>{
   const f=window.terminalStreamFixture;
   Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async value=>{f.copied=value}}});
   f.term.select(0,f.term.buffer.active.viewportY+1,12);
   return f.term.getSelection();
  });
  assert.match(selected,/HISTORY-/);
  await screen.click({button:'right',position:{x:20,y:30}});
  await copyItem.waitFor();
  assert.ok(await copyItem.isEnabled());
  const menu=page.getByRole('menu');
  assert.match(await menu.evaluate(el=>getComputedStyle(el).backgroundColor),/^rgb\(/);
  await copyItem.hover();
  await page.keyboard.press('ArrowDown');
  const pasteItem=menu.getByRole('menuitem',{name:'粘贴到终端'});
  await menu.locator('[data-highlighted]').filter({hasText:'粘贴到终端'}).waitFor();
  assert.notEqual(await copyItem.evaluate(el=>getComputedStyle(el).backgroundColor),await pasteItem.evaluate(el=>getComputedStyle(el).backgroundColor));
  await page.keyboard.press('ArrowUp');
  await copyItem.click();
  assert.equal(await page.evaluate(()=>window.terminalStreamFixture.copied),selected);
  await page.evaluate(()=>window.terminalStreamFixture.term.clearSelection());
  // Right-clicking a word can select it on macOS. Use blank cells here.
  await screen.click({button:'right',position:{x:300,y:30}});
  await copyItem.waitFor();
  assert.ok(await copyItem.isDisabled());
  // The web clipboard has no readText. Only the desktop bridge may supply paste data.
  const pasteKey=await page.evaluate(()=>/Mac/.test(navigator.platform))?'Meta+v':'Control+Shift+v';
  const input=page.locator('.terminal-keepalive:not([hidden]) textarea.xterm-helper-textarea');
  const writes=()=>page.evaluate(()=>window.terminalStreamFixture.calls
   .filter(c=>c.method==='TerminalWrite').map(c=>c.args[0].data));
  await page.evaluate(()=>{window.terminalStreamFixture.readClipboard=()=>'菜单粘贴'});
  await page.getByRole('menuitem',{name:'粘贴到终端'}).click();
  await menu.waitFor({state:'hidden'});
  await expectText('菜单粘贴');
  await input.focus();
  await page.evaluate(()=>{window.terminalStreamFixture.readClipboard=()=>''});
  await page.keyboard.press(pasteKey);
  await page.evaluate(()=>{window.terminalStreamFixture.readClipboard=()=>{throw Error('fixture clipboard denied')}});
  await page.keyboard.press(pasteKey);
  await page.getByRole('alert').filter({hasText:'fixture clipboard denied'}).waitFor();
  await page.evaluate(()=>{window.terminalStreamFixture.readClipboard=()=>'快捷键粘贴'});
  await page.keyboard.press(pasteKey);
  await expectText('快捷键粘贴');
  assert.equal(await page.evaluate(()=>window.terminalStreamFixture.calls.filter(c=>c.method==='Text').length),4);
  const pasted=['菜单粘贴','快捷键粘贴'].map(s=>Buffer.from(s).toString('base64'));
  assert.deepEqual(await writes(),pasted);
  const baseline=await page.evaluate(()=>window.terminalStreamFixture.resets);
  const initialScreens=await page.evaluate(()=>window.terminalStreamFixture.calls.filter(c=>c.method==='TerminalRead'&&c.args[0].format==='screen').length);
  // A real viewport resize must retain normal-screen scrollback.
  await page.setViewportSize({width:1000,height:750});
  await page.waitForFunction(()=>{const f=window.terminalStreamFixture;return f.calls.some(c=>c.method==='TerminalResize'&&c.args[1]===f.term.cols&&c.args[2]===f.term.rows)});
  await page.evaluate(()=>window.terminalStreamFixture.append('AFTER-VIEWPORT-RESIZE\r\n'));
  await expectText('AFTER-VIEWPORT-RESIZE');assert.ok((await text()).includes('HISTORY-0000'));
  // Multiple geometry changes and bytes in one raw page are applied in order.
  await page.evaluate(()=>{
   const f=window.terminalStreamFixture;
   f.resize(48,12);f.append('SIZE-48\r\n');f.resize(72,18);f.append('SIZE-72\r\n');
   f.epoch++;f.append('\x1b[?1049h\x1b[2J\x1b[HALTERNATE-SCREEN');
  });
  await expectText('ALTERNATE-SCREEN');
  assert.equal(await page.evaluate(()=>window.terminalStreamFixture.term.buffer.active.type),'alternate');
  await page.evaluate(()=>{const f=window.terminalStreamFixture;f.epoch++;f.append('\x1b[?1049lBACK-TO-MAIN\r\n')});
  await expectText('BACK-TO-MAIN');
  assert.equal(await page.evaluate(()=>window.terminalStreamFixture.term.buffer.active.type),'normal');
  assert.ok((await text()).includes('HISTORY-0000'),'alternate screen discarded scrollback');
  // Backend-driven resize events must reconcile back to the visible viewport size.
  await page.waitForFunction(()=>{const f=window.terminalStreamFixture;return f.columns===f.term.cols&&f.rows===f.term.rows&&f.columns>72});
  const sizes=await page.evaluate(()=>window.terminalStreamFixture.rendered.filter(e=>e.kind==='data'&&e.text.startsWith('SIZE-')).map(e=>({text:e.text.split('\r\n')[0],cols:e.cols,rows:e.rows})));
  assert.deepEqual(sizes,[{text:'SIZE-48',cols:48,rows:12},{text:'SIZE-72',cols:72,rows:18}]);
  assert.equal(await page.evaluate(()=>window.terminalStreamFixture.resets),baseline,'ordinary epochs reset xterm');
  assert.equal(await page.evaluate(()=>window.terminalStreamFixture.calls.filter(c=>c.method==='TerminalRead'&&c.args[0].format==='screen').length),initialScreens);
  // More than one raw page must drain without dropping or replaying events.
  await page.evaluate(()=>{const f=window.terminalStreamFixture;for(let i=0;i<280;i++)f.append('PAGE-'+String(i).padStart(3,'0')+'\r\n')});
  await expectText('PAGE-279');
  const paginated=await text();
  assert.equal(paginated.match(/PAGE-000/g)?.length,1);
  assert.equal(paginated.match(/PAGE-279/g)?.length,1);
  assert.ok(paginated.includes('HISTORY-0000'));
  assert.ok(await page.evaluate(()=>window.terminalStreamFixture.calls.filter(c=>c.method==='TerminalRead'&&c.args[0].format==='raw').every(c=>c.args[0].wait&&c.args[0].idle_ms===0)));
  // Exercise the actual search UI against content that left the viewport.
  await input.focus();
  await page.keyboard.press(await page.evaluate(()=>/Mac/.test(navigator.platform))?'Meta+f':'Control+f');
  const search=page.getByRole('search',{name:'终端输出搜索'});
  await search.locator('input').fill('HISTORY-0000');
  await search.getByText('1/1',{exact:true}).waitFor();
  await page.screenshot({path:path.join(output,'scrollback-after-resize-and-alternate.png')});
  const beforeTheme=await page.evaluate(()=>{
   const f=window.terminalStreamFixture;
   f.previousTerm=f.term;
   return [f.term.getSelection(),f.term.buffer.active.viewportY,f.resets];
  });
  await page.getByRole('button',{name:/^设置/}).first().click();
  const settings=page.getByRole('dialog',{name:'设置',exact:true});
  await settings.getByRole('button',{name:'外观',exact:true}).click();
  await settings.getByRole('radio',{name:'紫藤月影'}).check();
  await page.waitForFunction(()=>window.terminalStreamFixture.term.options.theme.background===document.documentElement.style.getPropertyValue('--bg-terminal'));
  assert.deepEqual(await page.evaluate(()=>{
   const {theme,minimumContrastRatio}=window.terminalStreamFixture.term.options;
   return [theme.background,theme.foreground,theme.blue,theme.brightBlue,minimumContrastRatio];
  }),['#f6f3f2','#423847','#4c598d','#435e9c',4.5]);
  await settings.getByRole('button',{name:'关闭窗口',exact:true}).click();
  assert.deepEqual(await page.evaluate(()=>{
   const f=window.terminalStreamFixture;
   return [f.term.getSelection(),f.term.buffer.active.viewportY,f.resets,f.term===f.previousTerm];
  }),[...beforeTheme,true]);
  assert.ok((await text()).includes('PAGE-027'));
  await search.getByText('1/1',{exact:true}).waitFor();
  await search.getByRole('button',{name:'关闭搜索',exact:true}).click();
  // Hidden-tab throttling: background output and resize events buffer without touching xterm
  // or triggering TerminalResize, then flush in exact order with intact scrollback on return.
  const session=page.locator('.host-session-wrap:not([hidden])');
  await session.locator('.session-strip').getByText('8.5%',{exact:true}).waitFor();
  assert.equal(await session.getByRole('tab',{name:'状态',exact:true}).count(),0);
  // A delayed clipboard response must not write to a terminal hidden during the read.
  await page.evaluate(()=>{
   const f=window.terminalStreamFixture;
   f.readClipboard=()=>new Promise(resolve=>{f.finishPaste=resolve});
  });
  await input.focus();
  await page.keyboard.press(pasteKey);
  await page.waitForFunction(()=>!!window.terminalStreamFixture.finishPaste);
  await session.getByRole('tab',{name:'文件',exact:true}).click();
  await page.locator('.terminal-keepalive').waitFor({state:'hidden'});
  await page.evaluate(()=>window.terminalStreamFixture.finishPaste('stale paste'));
  assert.deepEqual(await writes(),pasted);
  const hiddenStats=await page.evaluate(()=>({
   rendered:window.terminalStreamFixture.rendered.length,
   resizeCalls:window.terminalStreamFixture.calls.filter(c=>c.method==='TerminalResize').length,
  }));
  await page.evaluate(()=>{
   const f=window.terminalStreamFixture;
   f.resize(52,14);f.append('HIDDEN-52\r\n');f.resize(68,20);f.append('HIDDEN-68\r\n');
   for(let i=0;i<40;i++)f.append('HIDDEN-LINE-'+String(i).padStart(2,'0')+'\r\n');
  });
  await page.waitForFunction(()=>{
   const f=window.terminalStreamFixture;
   return f.calls.some(c=>c.method==='TerminalRead'&&c.args[0].format==='raw'&&c.args[0].after>=f.events.length);
  });
  await delay(150);
  const duringHidden=await page.evaluate(()=>({
   rendered:window.terminalStreamFixture.rendered.length,
   resizeCalls:window.terminalStreamFixture.calls.filter(c=>c.method==='TerminalResize').length,
  }));
  assert.equal(duringHidden.rendered,hiddenStats.rendered,'hidden terminal rendered while not visible');
  assert.equal(duringHidden.resizeCalls,hiddenStats.resizeCalls,'hidden terminal called TerminalResize while not visible');
  await session.getByRole('tab',{name:/终端 #1/}).click();
  await expectText('HIDDEN-LINE-39');
  const hiddenSizes=await page.evaluate(()=>window.terminalStreamFixture.rendered.filter(e=>e.kind==='data'&&e.text.startsWith('HIDDEN-')).map(e=>({text:e.text.split('\r\n')[0],cols:e.cols,rows:e.rows})));
  assert.deepEqual(hiddenSizes,[{text:'HIDDEN-52',cols:52,rows:14},{text:'HIDDEN-68',cols:68,rows:20}]);
  assert.ok((await text()).includes('HISTORY-0000'),'hidden flush discarded scrollback');
  assert.equal(await page.evaluate(()=>window.terminalStreamFixture.resets),baseline,'hidden flush triggered unnecessary reset');
  assert.equal(await page.evaluate(()=>window.terminalStreamFixture.calls.filter(c=>c.method==='TerminalRead'&&c.args[0].format==='screen').length),initialScreens);
  await page.waitForFunction(()=>{const f=window.terminalStreamFixture;return f.columns===f.term.cols&&f.rows===f.term.rows&&f.columns>68});
  // Unrelated snapshot slice changes (e.g. privacy hit counter) must NOT re-render HostSessionView or TerminalTab.
  const rendersBefore=await page.evaluate(()=>({
   hostSession:window.terminalStreamFixture.hostSessionRenders,
   terminalTab:window.terminalStreamFixture.terminalTabRenders,
   snaps:window.terminalStreamFixture.calls.filter(c=>c.method==='Snapshot').length,
  }));
  for(let i=1;i<=3;i++){
   await page.evaluate(n=>{window.terminalStreamFixture.privacyHits=n;window.terminalStreamFixture.emit()},i);
   await page.waitForFunction(target=>window.terminalStreamFixture.calls.filter(c=>c.method==='Snapshot').length>=target,rendersBefore.snaps+i);
  }
  await delay(100);
  const rendersAfter=await page.evaluate(()=>({
   hostSession:window.terminalStreamFixture.hostSessionRenders,
   terminalTab:window.terminalStreamFixture.terminalTabRenders,
  }));
  assert.equal(rendersAfter.hostSession,rendersBefore.hostSession,'unrelated privacy counter re-rendered HostSessionView');
  assert.equal(rendersAfter.terminalTab,rendersBefore.terminalTab,'unrelated privacy counter re-rendered TerminalTab');
  // Multi-page 48-col catchup across hidden->visible return must NOT let viewport fit preempt Page 2.
  await session.getByRole('tab',{name:'文件',exact:true}).click();
  await page.locator('.terminal-keepalive').waitFor({state:'hidden'});
  const splitBefore=await page.evaluate(()=>({
   resizeCalls:window.terminalStreamFixture.calls.filter(c=>c.method==='TerminalResize').length,
   startSeq:window.terminalStreamFixture.events.length,
  }));
  await page.evaluate(startSeq=>{
   const f=window.terminalStreamFixture;
   f.rawPageLimit=2;
   f.holdAfterSeq=startSeq+2;
   f.resize(48,12);f.append('SPLIT-48-A\r\n');f.append('SPLIT-48-B\r\n');
  },splitBefore.startSeq);
  await page.waitForFunction(()=>Boolean(window.terminalStreamFixture.releaseHeldRaw));
  await session.getByRole('tab',{name:/终端 #1/}).click();
  await expectText('SPLIT-48-A');
  await delay(150);
  assert.equal(
   await page.evaluate(()=>window.terminalStreamFixture.calls.filter(c=>c.method==='TerminalResize').length),
   splitBefore.resizeCalls,
   'viewport sync ran prematurely while has_more catchup page was still pending'
  );
  await page.evaluate(()=>{const f=window.terminalStreamFixture;f.rawPageLimit=128;f.releaseHeldRaw?.()});
  await expectText('SPLIT-48-B');
  await page.waitForFunction(()=>{const f=window.terminalStreamFixture;return f.columns===f.term.cols&&f.rows===f.term.rows&&f.columns>68});
  const splitSizes=await page.evaluate(()=>window.terminalStreamFixture.rendered.filter(e=>e.kind==='data'&&e.text.startsWith('SPLIT-48-')).map(e=>({text:e.text.split('\r\n')[0],cols:e.cols,rows:e.rows})));
  assert.deepEqual(splitSizes,[{text:'SPLIT-48-A',cols:48,rows:12},{text:'SPLIT-48-B',cols:48,rows:12}]);
  // Exceeding the 512 KiB hidden buffer spills in coalesced batches without term.reset()
  // or TerminalResize, preserving previously viewed HISTORY-0000 scrollback.
  await session.getByRole('tab',{name:'文件',exact:true}).click();
  await page.locator('.terminal-keepalive').waitFor({state:'hidden'});
  const preBurst=await page.evaluate(()=>({
   rendered:window.terminalStreamFixture.rendered.length,
   resizeCalls:window.terminalStreamFixture.calls.filter(c=>c.method==='TerminalResize').length,
   resets:window.terminalStreamFixture.resets,
   targetSeq:window.terminalStreamFixture.events.length+22,
  }));
  await page.evaluate(()=>{
   const f=window.terminalStreamFixture;
   f.resize(50,15);
   const chunk=('\r'+'X'.repeat(40)).repeat(800);
   for(let i=0;i<20;i++)f.append(chunk);
   f.append('\r\nHIDDEN-BURST-END\r\n');
  });
  await page.waitForFunction(seq=>{
   const f=window.terminalStreamFixture;
   return f.calls.some(c=>c.method==='TerminalRead'&&c.args[0].format==='raw'&&c.args[0].after>=seq);
  },preBurst.targetSeq);
  await delay(150);
  const duringBurst=await page.evaluate(prev=>({
   writes:window.terminalStreamFixture.rendered.slice(prev).filter(e=>e.kind==='data').length,
   resizeCalls:window.terminalStreamFixture.calls.filter(c=>c.method==='TerminalResize').length,
   resets:window.terminalStreamFixture.resets,
  }),preBurst.rendered);
  assert.equal(duringBurst.resizeCalls,preBurst.resizeCalls,'hidden burst called TerminalResize while hidden');
  assert.equal(duringBurst.resets,preBurst.resets,'hidden burst reset xterm and discarded scrollback');
  assert.ok(duringBurst.writes>0&&duringBurst.writes<=4,`expected bounded coalesced spill writes (<=4), got ${duringBurst.writes}`);
  await session.getByRole('tab',{name:/终端 #1/}).click();
  await expectText('HIDDEN-BURST-END');
  await page.waitForFunction(()=>{const f=window.terminalStreamFixture;return f.columns===f.term.cols&&f.rows===f.term.rows&&f.columns>50});
  assert.ok((await text()).includes('HISTORY-0000'),'hidden burst spill lost previously viewed scrollback');
  assert.equal(await page.evaluate(()=>window.terminalStreamFixture.resets),baseline,'hidden burst triggered unnecessary reset');
  assert.equal(await page.evaluate(()=>window.terminalStreamFixture.calls.filter(c=>c.method==='TerminalRead'&&c.args[0].format==='screen').length),initialScreens);
  const resetsBeforeExpiry=await page.evaluate(()=>window.terminalStreamFixture.resets);
  // An expired cursor still recovers, reconciles geometry, and continues reading fresh output.
  await page.evaluate(()=>{const f=window.terminalStreamFixture;f.columns=50;f.rows=15;f.expired=true;f.wake?.()});
  await page.getByText('输出过快，已自动同步最新屏幕。',{exact:true}).waitFor();
  await page.waitForFunction(prev=>window.terminalStreamFixture.resets>prev,resetsBeforeExpiry);
  await page.waitForFunction(()=>{const f=window.terminalStreamFixture;return f.columns===f.term.cols&&f.rows===f.term.rows&&f.columns>50});
  await page.evaluate(()=>window.terminalStreamFixture.append('AFTER-RECOVERY\r\n'));
  await expectText('AFTER-RECOVERY');
  await page.screenshot({path:path.join(output,'cursor-recovery.png')});
  // Verify the visible glyphs, since raw ANSI values may also serve as backgrounds.
  await page.evaluate(()=>{
   const row=Array.from({length:16},(_,i)=>'\x1b['+((i<8?30:90)+i%8)+'m'+String.fromCharCode(65+i)).join('');
   window.terminalStreamFixture.append('\r\n'+row+'\x1b[0m\r\n');
  });
  const colors=page.locator('.xterm-rows > div').filter({hasText:'ABCDEFGHIJKLMNOP'});
  await colors.waitFor();
  const readContrast=()=>colors.evaluate(row=>{
   const luminance=rgb=>rgb.match(/\d+/g).slice(0,3).reduce((sum,c,i)=>{
    const v=Number(c)/255;
    return sum+[0.2126,0.7152,0.0722][i]*(v<=0.04045?v/12.92:((v+0.055)/1.055)**2.4);
   },0);
   const bg=luminance(getComputedStyle(row.closest('.xterm-scrollable-element')).backgroundColor);
   return [...row.children].filter(el=>el.textContent.trim()).flatMap(el=>{
    const fg=luminance(getComputedStyle(el).color);
    return Array(el.textContent.trim().length).fill((Math.max(fg,bg)+0.05)/(Math.min(fg,bg)+0.05));
   });
  });
  await page.getByRole('button',{name:/^设置/}).first().click();
  await settings.getByRole('button',{name:'外观',exact:true}).click();
  // Compare settled CSS colors with xterm, which switches immediately.
  await page.emulateMedia({reducedMotion:'reduce'});
  let contrastChecks=0;
  for(const mode of ['浅色','深色']){
   await settings.getByRole('radio',{name:mode,exact:true}).check();
   for(const radio of await settings.getByRole('radiogroup',{name:'主题配色'}).getByRole('radio').all()){
    await radio.check();
    await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))));
    const surfaces=await page.evaluate(()=>{
     const bg=selector=>getComputedStyle(document.querySelector(selector)).backgroundColor;
     return {
      terminal:bg('.xterm-scrollable-element'),frame:bg('.xterm-frame'),preview:bg('.preview-terminal'),
      tab:bg('.session-strip .stab.active'),strip:bg('.session-strip'),sample:bg('.preview-tools strong'),
     };
    });
    assert.equal(surfaces.frame,surfaces.terminal);
    assert.equal(surfaces.preview,surfaces.terminal);
    assert.equal(surfaces.tab,surfaces.sample);
    assert.equal(surfaces.tab,surfaces.terminal);
    assert.notEqual(surfaces.tab,surfaces.strip);
    const ratios=await readContrast();
    assert.equal(ratios.length,16);
    contrastChecks+=ratios.length;
    assert.ok(ratios.every(r=>r>=4.5),mode+' '+await radio.getAttribute('value')+' rendered ANSI contrast: '+ratios);
   }
  }

  assert.deepEqual(errors,[]);
  assert.ok(contrastChecks>0);
  console.log('PASS: '+contrastChecks+' ANSI contrast checks, continuous output, viewport resize, ordered multi-resize replay, alternate/main screen, preserved scrollback/search, no artificial idle delay, subscription render isolation, multi-page resize catchup gate, hidden-tab coalesced spill preserving scrollback, cursor expiry recovery, no browser errors');
 }catch(e){if(page)await page.screenshot({path:path.join(output,'failure.png')});throw e}
 finally{if(browser)await browser.close();server.kill();fs.writeFileSync(path.join(output,'server.log'),log)}
})().catch(e=>{console.error(e);process.exitCode=1});
