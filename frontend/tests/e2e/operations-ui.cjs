// Isolated browser fixture: no real SSH, desktop data, or local file writes.
const assert = require('node:assert/strict');
const path = require('node:path');
const fs = require('node:fs');
const {spawn} = require('node:child_process');
const {chromium} = require(process.env.WINGSH_PLAYWRIGHT_MODULE || 'playwright');
const root = path.resolve(__dirname, '../../..');
const output = path.join(root, '.cache/operations-ui');
fs.mkdirSync(output, {recursive:true});
const runtime = `
const hosts=[{id:'h1',name:'巡检主机 A',address:'192.0.2.1',port:22,user:'tester',policy:'confirm',production:false,fingerprint:''},{id:'h2',name:'巡检主机 B',address:'192.0.2.2',port:22,user:'tester',policy:'confirm',production:false,fingerprint:''},{id:'h3',name:'项目外主机',address:'192.0.2.3',port:22,user:'tester',policy:'confirm',production:false,fingerprint:''}];
const spec={change_id:'change1',path:'/tmp/config',before_sha256:'a'.repeat(64),after_sha256:'b'.repeat(64),size:12,mode:384};
const make=(id,name)=>({job_id:id,name,state:'pending_approval',host_id:'h1',connection_id:'c1',caller:'fixture',idempotency_key:id,mode:'exec',created_at:'2026-11-27T08:00:00Z',updated_at:'2026-11-27T08:00:00Z',env_overrides:[],cwd:'/tmp',interpreter:'/bin/sh',execution_digest:'digest-'+id,target_address:'192.0.2.1',target_port:22,remote_user:'tester'});
const jobs=[{...make('file1','文件修改 A'),file_apply:spec},{...make('file2','文件修改 B'),file_apply:{...spec,change_id:'change2',path:'/tmp/other'}}];
const toolSpecs=[{"id":"claude","name":"Claude Code","icon":"claude-code.svg","order":0},{"id":"codex","name":"Codex","icon":"codex.svg","order":1},{"id":"gemini","name":"Gemini CLI","icon":"gemini-cli.svg","order":2},{"id":"grok","name":"Grok Build","icon":"grok-build.svg","order":3},{"id":"opencode","name":"OpenCode","icon":"opencode.svg","order":4},{"id":"openclaw","name":"OpenClaw","icon":"openclaw.svg","order":5},{"id":"cline","name":"Cline","icon":"cline.svg","order":6},{"id":"hermes","name":"Hermes","icon":"hermes.png","order":7},{"id":"pi","name":"Pi","icon":"pi.svg","order":8},{"id":"minimax","name":"MiniMax Code","icon":"minimax-code.svg","order":9},{"id":"kimi","name":"Kimi Code","icon":"kimi-code.svg","order":10},{"id":"deepseek","name":"DeepSeek Harness","icon":"deepseek-harness.svg","order":11},{"id":"antigravity","name":"Antigravity","icon":"antigravity.svg","order":12},{"id":"copilot","name":"GitHub Copilot","icon":"github-copilot.svg","order":13},{"id":"codebuddy","name":"CodeBuddy","icon":"codebuddy.svg","order":14},{"id":"workbuddy","name":"WorkBuddy","icon":"workbuddy.svg","order":15},{"id":"zcode","name":"ZCode","icon":"zcode.png","order":16},{"id":"zed","name":"Zed","icon":"zed.svg","order":17},{"id":"amp","name":"Amp","icon":"amp.svg","order":18},{"id":"qwen","name":"Qwen Code","icon":"qwen-code.svg","order":19},{"id":"warp","name":"Warp","icon":"warp.svg","order":20},{"id":"goose","name":"Goose","icon":"goose.svg","order":21},{"id":"kiro","name":"Kiro","icon":"kiro.svg","order":22},{"id":"qoder","name":"Qoder","icon":"qoder.svg","order":23},{"id":"trae","name":"TRAE","icon":"trae.svg","order":24},{"id":"kilo","name":"Kilo Code","icon":"kilo.svg","order":25},{"id":"doubao","name":"豆包","icon":"doubao.svg","order":26}];
const f={calls:[],listeners:[],hosts,jobs,terminals:[],cliSource:'common_install',cliPath:'/isolated/bin/wingsh',cliMatch:true,backups:[{spec,host_id:'h1',created_at:'2026-11-27T08:00:00Z'}],fileText:'before=true\\n',fileHash:'a'.repeat(64),hold:false,release:null,reportFail:false,approveFail:false,importHold:false,importRelease:null,uninstallFail:false};window.operationsFixture=f;
Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async text=>{f.clipboard=text}}});
f.emit=()=>f.listeners.slice().forEach(fn=>fn());
export const Events={On:(_,fn)=>{if(_==='wingsh:update:progress'){f.progress=fn;return()=>{f.progress=null}}f.listeners.push(fn);return()=>{f.listeners=f.listeners.filter(x=>x!==fn)}}};
export const Call={ByName:async(full,...args)=>{
 const method=full.split('.').at(-1);f.calls.push({method,args});
 if (method === 'SetLanguage') return;
 if (method === 'SetTitleBarTheme') { f.darkTitleBar=args[0]; f.titleColors=args.slice(1); return; }
 if(method==='GetOnboardingStatus')return {version:'1.0.1',seen:true,first_use:false,automatic:false};
 if(method==='CheckForUpdate')return f.release||{version:'',notes:'',ready:'',packages:null};
 if(method==='DownloadUpdate'){
  f.progress({data:[524288]});
  await new Promise(resolve=>{f.downloadDone=resolve});
  if(f.damaged)throw Error('UPDATE_INVALID');
  return;
 }
 if(method==='InstallUpdate')throw Error('UPDATE_ACTIVE');
 if(method==='Snapshot')return {app_version:'1.0.1',update_repository:'fixture/wingsh',snapshot:{hosts,workspaces:structuredClone(f.workspaces??[{id:'w1',name:'隔离项目',host_ids:['h1','h2']}]),connections:hosts.map((h,i)=>({id:'c'+(i+1),host_id:h.id,state:'ready'})),jobs:structuredClone(jobs),pending_workspace_requests:structuredClone(f.workspaceRequests??[]),pending_approvals:structuredClone(jobs.filter(j=>j.state==='pending_approval')),approval_grants:[],trust:[],authentication:[],deleted_hosts:[{id:'deleted-h',name:'已删除测试机'}],privacy:{mode:'off',scope:'all',revision:1},sleep_held:false},notification_notice:''};
 if(method==='RespondWorkspaceAccess'){if(f.workspaceAccessFail)throw {cause:{code:'IO_ERROR',message:'测试：项目授权失败'}};f.workspaceRequests=f.workspaceRequests.filter(r=>r.id!==args[0]);return;}
 if(method==='RevokeWorkspaceAccess'){if(f.workspaceRevokeFail)throw Error('测试：撤销失败');return;}
 if(method==='Terminals')return {items:structuredClone(f.terminals)};
 if(method==='TerminalRead'){
 if(args[0].format!=='screen')return new Promise(()=>{});
 return {terminal:structuredClone(f.terminals.find(t=>t.id===args[0].terminal_id)||f.terminals[0]),screen:{columns:100,rows:30,lines:['tester@fixture:~$ '],ansi:'tester@fixture:~$ ',applied_through_seq:1,screen_epoch:1,cursor_x:18,cursor_y:0}};}
 if(method==='TerminalResize')return;
 if(method==='TerminalClose'){f.terminals.find(t=>t.id===args[0]).state='closed';f.emit();return;}
 if(method==='TerminalForget'){f.terminals=f.terminals.filter(t=>t.id!==args[0]);f.emit();return;}
 if(method==='ConnectionSummaries')return [{id:'c1',host_id:'h1',state:'ready',jobs:0,terminals:0}];
 if(method==='SFTPTransfers')return [];
 if(method==='SFTPList')return {path:'/tmp',home:'/tmp',entries:[{name:'config',path:'/tmp/config',type:'file',size:12,mode:384,mode_text:'0600',perm_text:'-rw-------',mod_time:'2026-11-27T08:00:00Z'}],total_seen:1};
 if(method==='SetInspectionGrant')return;
 if(method==='Pulse'){if(f.pulseHold)await new Promise(resolve=>{f.pulseRelease=resolve});if(f.pulseFail)throw {cause:{code:'PERMISSION_DENIED',message:'测试：采样无权限'}};return {state:'ok',sampled_at:'2026-11-27T08:00:00Z',text:f.pulseStructured?JSON.stringify({data:{cpu:{usage_percent:f.cpuPercent??12.5,interval_ms:100},memory:{total_bytes:17179869184,available_bytes:8589934592},disk:{mount:'/',total_bytes:107374182400,available_bytes:26843545600}}}):'cpu=1% memory=42% root_free=80%'}};
 if(method==='DiscoverAgents')return [{name:'1Password',path:'/fixture/agent.sock'},{name:'Secretive',path:'/fixture/secretive.sock'},{name:'不可访问的 Agent',path:'/fixture/denied.sock',error:'permission denied'}];
 if(method==='FileBackups'||method==='FileBackupIDs'){
 if(f.backupLoadFail)throw Error('测试：备份加载失败');
 const q=args[0],ws=f.workspaces??[{id:'w1',name:'隔离项目',host_ids:['h1','h2']}],search=q.search?.trim().toLowerCase();
 const rows=f.backups.filter(b=>{
  if(q.host_id&&b.host_id!==q.host_id)return false;
  const projects=ws.filter(w=>w.host_ids.includes(b.host_id));
  if(q.workspace_id==='unassigned'&&projects.length)return false;
  if(q.workspace_id&&q.workspace_id!=='unassigned'&&!projects.some(w=>w.id===q.workspace_id))return false;
  if(q.from&&new Date(b.created_at)<new Date(q.from)||q.before&&new Date(b.created_at)>=new Date(q.before))return false;
  const h=hosts.find(h=>h.id===b.host_id);
  return !search||b.spec.path.toLowerCase().includes(search)||!q.host_id&&(h?.name.toLowerCase().includes(search)||projects.some(w=>w.name.toLowerCase().includes(search)));
 }).sort((a,b)=>new Date(b.created_at)-new Date(a.created_at)||b.spec.change_id.localeCompare(a.spec.change_id));
 if(method==='FileBackupIDs')return rows.map(b=>b.spec.change_id);
 return {items:structuredClone(rows.slice(q.offset,q.offset+q.limit).map(b=>({...b,stored_bytes:1024}))),total:rows.length};
 }
 if(method==='FileBackupUsage'){if(f.backupUsageFail)throw Error('测试：用量加载失败');return {count:f.backups.length,used_bytes:f.backups.length*1024,max_bytes:2147483648};}
 if(method==='FileRead'){if(f.hold)await new Promise(resolve=>{f.release=resolve});return {text:f.fileText,sha256:f.fileHash}};
 if(method==='FileCreate'||method==='FileRollback'){
 const prior=jobs.find(j=>j.idempotency_key===args[0].idempotency_key);if(prior)return structuredClone({...prior,reused:true});
 const job={...make('new-'+jobs.length,'桌面文件变更'),state:'queued',caller:'desktop',idempotency_key:args[0].idempotency_key,file_apply:spec};jobs.push(job);
 if(f.fileTransportFail){f.fileTransportFail=false;throw Error('模拟响应断开，提交结果未知')};
 return structuredClone(job)};
 if(method==='Job')return structuredClone(jobs.find(j=>j.job_id===args[0]));
 if(method==='DeleteFileBackup'){if(f.backupDeleteHold)await new Promise(resolve=>{f.backupDeleteRelease=resolve});if(f.backupDeleteFail===args[0])throw {cause:{code:'RESOURCE_BUSY',message:'测试：未决任务需要此备份'}};f.backups=f.backups.filter(b=>b.spec.change_id!==args[0]);return;}
 if(method==='Inspect'){if(typeof args[0].name!=='string')throw Error('Inspect.name must be a string, matching Go StartParams.name');if(f.inspectFail)throw Error('测试：状态提交失败');const prior=jobs.find(j=>j.idempotency_key===args[0].idempotency_key);if(prior)return structuredClone(prior);const job={...make('inspect-'+jobs.length,'巡检 '+args[0].inspection.kind),state:f.inspectComplete?'succeeded':'pending_approval',idempotency_key:args[0].idempotency_key,connection_id:args[0].connection_id,host_id:args[0].connection_id==='c1'?'h1':'h2',inspection:args[0].inspection};jobs.push(job);if(f.inspectTransportFail){f.inspectTransportFail=false;throw Error('测试：提交响应中断')};return structuredClone(job)};
 if(method==='Jobs')return {items:structuredClone(jobs)};
 if(method==='Details'){const job=structuredClone(jobs.find(j=>j.job_id===args[0]));return {job,script:job.file_apply?'frozen-file':'printf fixture',file_before:'before=true\\n',file_after:'after=true\\n',execution:{env:[],interpreter:'/bin/sh',cwd:'/tmp',schema_version:1},risks:job.file_apply?[]:[{level:'high',line:1,column:1,message:'测试风险说明：涉及文件变更'}]}};
 if(method==='Approve'){if(f.approveFail)throw {cause:{code:'IO_ERROR',message:'审批测试失败'}};jobs.find(j=>j.job_id===args[0]).state=args[2]?'queued':'rejected';return;}
 if(method==='Output'){if(f.outputFail)throw Error('测试：输出读取失败');return f.inspectComplete?{events:[{seq:1,stream:'stdout',text:'fixture status result '+args[0],decode_error:false}],next_after:1,last_seq:1,has_more:false,log:{state:'complete',last_seq:1,committed_seq:1,saved_bytes:64}}:{events:[],next_after:0,last_seq:0,has_more:false}};
 if(method==='OutputLogPolicy')return {retention_days:30,max_bytes:2147483648,max_record_bytes:104857600};
 if(method==='ReportStart'){if(f.reportFail)throw {cause:{code:'MODEL_UNAVAILABLE',message:'测试模型不可用，未导出明文'}};return {id:'report1',mode:'rules',text:'# 脱敏报告\\nPASSWORD=<REDACTED_SECRET>',next_after:100,has_more:true,redacted:true}};
 if(method==='ReportClose')return;
 if(method==='SaveReport')return '/isolated/report.md';
 if(method==='Diagnostics'){
 if(f.diagnosticsFail)throw Error('模拟诊断失败');
 const universalSaved=f.skills?.universal||{};
 const globalPath='/isolated/.agents/skills/wingsh/SKILL.md';
 const sharedTools=['codex','gemini','grok','opencode','openclaw','pi','minimax','kimi','deepseek','zcode','copilot','zed','amp','qwen','warp','goose','kiro'];
 const listedSkills=Object.fromEntries(toolSpecs.map(({id,...tool})=>{
 const saved=f.skills?.[id]||{};
 const global=sharedTools.includes(id)&&!saved.current&&(!saved.status||saved.status==='missing')&&(universalSaved.current||universalSaved.status==='update');
 return [id,{...tool,source:global?'global':'tool',detected:['codex','claude'].includes(id),install_mode:id==='doubao'?'guided':'direct',path:id==='doubao'?'':global?globalPath:'/isolated/'+id+'/skills/wingsh/SKILL.md',status:saved.current?'installed':'missing',modified:false,...saved,...(global?{...universalSaved,source:'global',path:globalPath}:{})}];
 }));
 const data={desktop:{app_version:'test',build_id:'fixture',protocol_version:'1.1'},cli:{app_version:'test',build_id:'fixture',protocol_version:'1.1'},cli_path:f.cliPath,cli_source:f.cliSource,shell_error:f.shellError,match:f.cliMatch,skills:{...listedSkills,universal:{name:'Global Agent Skills',icon:'',order:-1,install_mode:'direct',source:'global',detected:false,path:globalPath,status:universalSaved.current?'installed':'missing',current:false,modified:false,...universalSaved}}};
 if(f.diagnosticsHold)await new Promise(resolve=>{f.diagnosticsRelease=resolve});
 return data;
 }
 if(method==='InstallCLI'||method==='InstallSkill'){
 if(f.installHold)await new Promise(resolve=>{f.installRelease=resolve});if(f.installFail)throw Error('模拟安装失败');
 if(method==='InstallCLI'){
   if(f.pathSetupFail)return {path:'/isolated/bin/wingsh',notice:'CLI 已安装，但自动配置 PATH 失败。',path_error:'测试：Shell 配置不可写'};
   f.cliSource='shell';f.cliPath='/isolated/bin/wingsh';f.shellError='';
   return {path:f.cliPath,notice:'CLI 已安装并自动配置 PATH；重新打开终端或 AI 工具后生效。',path_configured:true,path_backups:['/isolated/.zshrc.wingsh-backup-fixture']};
 }
 if(f.skillFail||f.skillFailTarget===args[0])throw Error('模拟操作说明安装失败');
 f.skills={...f.skills,[args[0]]:{current:true,status:'installed',modified:false}};
 return {path:args[0]==='universal'?'/isolated/.agents/skills/wingsh/SKILL.md':'/isolated/'+args[0]+'/skills/wingsh/SKILL.md',notice:'已安装隔离测试工具，原文件已保留备份。',backup:'/isolated/backup'};
 };
 if(method==='SkillSetupPrompt')return (args[0]==='doubao'?'Import it through Doubao Work plugin Skills; this does not connect the local CLI.':'Install WingSH Agent Skill for '+args[0]+'. Use ~/.agents/skills/wingsh/SKILL.md when supported, otherwise use the tool’s native global Skill import. Do not overwrite existing content without asking.')+'\\n<<<WINGSH_SKILL_MD_BEGIN>>>\\nfixture full SKILL.md\\n<<<WINGSH_SKILL_MD_END>>>';
 if(method==='PreviewSkillChange')return {path:args[0]==='universal'?'/isolated/.agents/skills/wingsh/SKILL.md':'/isolated/'+args[0]+'/skills/wingsh/SKILL.md',existing:f.skillContent||'user instructions',proposed:'WingSH current instructions',sha256:'reviewed-'+args[0]};
 if(method==='UpdateSkill'||method==='RemoveSkill'){
 if(f.skillChanged)throw Error('SKILL_CHANGED');
 if(method==='RemoveSkill'){f.skills[args[0]]={current:false,status:'missing',modified:false};return;}
 f.skills[args[0]]={current:true,status:'installed',modified:false};return {path:'/isolated/'+args[0]+'/skills/wingsh/SKILL.md',notice:'Skill updated'};
 }
 if(method==='PickSSHFile')return (args[0]==='config'?f.chosenConfig:args[0]==='private_key'?f.chosenKey:f.chosenKnownHosts)||'';
 if(method==='InspectPrivateKeyFile'){
   if(f.keyInspectionHold)await new Promise(resolve=>{f.keyInspectionRelease=resolve});
   if(f.keyInspectionFail)throw Error('fixture key inspection failed');
   return {name:args[0].split('/').at(-1),key_type:'ed25519',encrypted:false};
 }
 if(method==='ImportKnownHost'){
   if(f.knownImportHold)await new Promise(resolve=>{f.knownImportRelease=resolve});
   if(f.knownImportFail)throw Error('fixture known_hosts import failed');
   const host=hosts.find(h=>h.id===args[0]);host.fingerprint=args[2];return structuredClone(host);
 }
 if(method==='SSHImportPreview'){
   const policy=' 未导入，使用 WingSH 自身的凭据管理、固定身份与禁用转发策略';
   const git={alias:'work-git',address:'SSH.GitHub.com.',port:443,user:'git',supported:true,warnings:['addkeystoagent'+policy,'usekeychain'+policy,'addkeystoagent'+policy]};
   const hosts=[
    {alias:'import-test',address:'192.0.2.8',port:22,user:'tester',supported:true,warnings:[]},
    {alias:'github.com',address:'github.com.example.test',port:22,user:'git',supported:true,warnings:null},
    {alias:'blocked',address:'192.0.2.9',port:22,user:'tester',supported:false,warnings:['proxycommand 不执行或导入']},
    git,{...git,alias:'lab',address:'gitlab.com'},{...git,alias:'bb',address:'bitbucket.org'}
   ];
   return {path:args[0]||'/isolated/config',digest:'d',warnings:['/isolated/config:1：已跳过越界 Include ~/.orbstack/ssh/config；请核对其余主机的目标与认证设置'],candidates:args[0]?hosts:[git]};
 }
 if(method==='RequestUninstall'){if(f.uninstallFail)throw Error('卸载程序未找到');return;}
 if(method==='SSHImportApply'){if(f.importHold)await new Promise(resolve=>{f.importRelease=resolve});return [{alias:'import-test',host_id:'imported'}];}
 throw Error('Unexpected fixture RPC: '+method);
}};
`;
const server=spawn(process.execPath,[path.join(root,'frontend/node_modules/vite/bin/vite.js'),'--config',path.join(__dirname,'../fixtures/privacy-vite.config.mts'),'--port','5199'],{cwd:root,stdio:['ignore','pipe','pipe']});
let ready=false,failure,log='';
server.stdout.on('data',d=>{log+=d;if(d.toString().includes('http://127.0.0.1:5199/'))ready=true});
server.stderr.on('data',d=>log+=d);server.on('error',e=>failure=e);server.on('exit',c=>failure=Error('Vite exited '+c));
const delay=ms=>new Promise(r=>setTimeout(r,ms));
const settleLayout=async page=>{
 await page.waitForFunction(()=>{
  const sidebar=document.querySelector('.sidebar.collapsed');
  return !sidebar||sidebar.getBoundingClientRect().width===0;
 });
 await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))));
};
(async()=>{let browser,page;try{
 for(let n=0;!ready&&n<100;n++){if(failure)throw failure;await delay(100)}assert.ok(ready,log);
 browser=await chromium.launch({headless:true,args:["--disable-gpu"],...(process.env.WINGSH_CHROME?{executablePath:process.env.WINGSH_CHROME}:{})});
 // Source builds have no update feed, but all three GitHub actions stay available.
 const offline=await browser.newPage({locale:'zh-CN',viewport:{width:1047,height:774}});
 offline.setDefaultTimeout(8000);
 try {
   await offline.route('**/tests/fixtures/privacy-runtime.ts*',r=>r.fulfill({contentType:'application/javascript',body:runtime.replace("update_repository:'fixture/wingsh'","update_repository:''")}));
   await offline.goto('http://127.0.0.1:5199');
   await offline.getByRole('button',{name:'设置',exact:true}).click();
   const settings=offline.getByRole('dialog');
   const button=name=>settings.getByRole('button',{name,exact:true});
   await button('关于').click();
   await settings.getByRole('heading',{name:'WingSH',exact:true}).waitFor();
   await settings.getByText('版本 1.0.1',{exact:true}).waitFor();
   assert(await button('检查更新').isDisabled());
   await offline.evaluate(()=>{window.open=()=>{throw Error('browser unavailable')}});
   await button('更新日志').click();
   await settings.getByRole('alert').getByText('https://github.com/recardo520/WingSH/releases').waitFor();
   await offline.evaluate(()=>{window.open=url=>operationsFixture.opened=url});
   for(const [name,suffix] of [['更新日志','/releases'],['问题反馈','/issues'],['点个 Star','']]){
     await button(name).click();
     assert.equal(await offline.evaluate(()=>operationsFixture.opened),'https://github.com/recardo520/WingSH'+suffix);
   }
   assert.equal(await settings.getByRole('alert').count(),0);
   assert.equal(await offline.evaluate(()=>operationsFixture.calls.some(c=>c.method==='CheckForUpdate')),false);
 }finally{await offline.close();}
 // Inputs and collapsed rows must never keep stale feedback or invisible mutation targets.
 for(const locale of ['zh-CN','en']){
   const probe=await browser.newPage({locale,viewport:{width:1280,height:900}});
   probe.setDefaultTimeout(8000);
   try{
     const en=locale==='en';
     await probe.addInitScript(locale=>localStorage.setItem('wingsh.language',locale),locale);
     await probe.route('**/tests/fixtures/privacy-runtime.ts*',r=>r.fulfill({contentType:'application/javascript',body:runtime}));
     await probe.goto('http://127.0.0.1:5199');
     const library=probe.locator('.page-wrap[aria-label="'+(en?'Host Library':'主机库')+'"]');
     await library.getByRole('button',{name:en?'Add Host':'添加主机',exact:true}).first().click();
     let dialog=probe.getByRole('dialog');
     await dialog.locator('select[name="auth_method"]').selectOption('private_key');
     const choose=()=>dialog.getByRole('button',{name:en?'Choose file…':'选择文件…',exact:true});
     const detected=()=>dialog.getByRole('status').filter({hasText:en?'Detected private key':'已识别私钥'});
     await probe.evaluate(()=>window.operationsFixture.chosenKey='/fixture/first.key');
     await choose().click();
     await detected().filter({hasText:'first.key'}).waitFor();
     await dialog.getByRole('radio',{name:en?'Paste key':'粘贴私钥内容',exact:true}).click();
     assert.equal(await detected().count(),0,'paste mode retained file inspection');
     await dialog.locator('textarea[name="private_key"]').fill('fixture-only-key-content');
     await dialog.getByRole('radio',{name:en?'Import file':'从文件导入',exact:true}).click();
     await probe.evaluate(()=>{const f=window.operationsFixture;f.chosenKey='/fixture/pending.key';f.keyInspectionHold=true;});
     await choose().click();
     await probe.waitForFunction(()=>Boolean(window.operationsFixture.keyInspectionRelease));
     await dialog.locator('input[name="private_key_path"]').fill('/fixture/new.key');
     await probe.evaluate(()=>{const f=window.operationsFixture;f.keyInspectionHold=false;f.keyInspectionRelease();f.keyInspectionRelease=null;});
     await choose().waitFor();
     assert.equal(await detected().count(),0,'late result overwrote the new path');
     await probe.evaluate(()=>{const f=window.operationsFixture;f.keyInspectionHold=true;f.keyInspectionFail=true;});
     await choose().click();
     await probe.waitForFunction(()=>Boolean(window.operationsFixture.keyInspectionRelease));
     await dialog.getByRole('radio',{name:en?'Paste key':'粘贴私钥内容',exact:true}).click();
     await probe.evaluate(()=>{const f=window.operationsFixture;f.keyInspectionHold=false;f.keyInspectionRelease();f.keyInspectionRelease=null;});
     await dialog.getByRole('button',{name:en?'Close dialog':'关闭窗口',exact:true}).waitFor({state:'visible'});
     await probe.waitForFunction(()=>!document.querySelector('.dialog-head button[disabled]'));
     assert.equal(await dialog.getByText('fixture key inspection failed',{exact:true}).count(),0,'late failure leaked into paste mode');
     await probe.evaluate(()=>{const f=window.operationsFixture;f.keyInspectionFail=false;f.chosenKey='/fixture/current.key';});
     await dialog.getByRole('radio',{name:en?'Import file':'从文件导入',exact:true}).click();
     await choose().click();
     await detected().filter({hasText:'current.key'}).waitFor();
     await probe.evaluate(()=>window.operationsFixture.chosenKey='');
     await choose().click();
     await choose().waitFor();
     await detected().filter({hasText:'current.key'}).waitFor();
     await dialog.getByRole('button',{name:en?'Close dialog':'关闭窗口',exact:true}).click();
     await dialog.getByRole('button',{name:en?'Discard changes':'放弃更改',exact:true}).click();
     await dialog.waitFor({state:'hidden'});

     await library.getByRole('button',{name:en?'More actions for 巡检主机 A':'巡检主机 A 更多操作',exact:true}).click();
     await probe.locator('.popover-menu').getByRole('button',{name:en?'Edit Host':'配置主机',exact:true}).click();
     dialog=probe.getByRole('dialog');
     const known=dialog.locator('details').filter({hasText:en?'Import host fingerprint from known_hosts':'从 known_hosts 导入主机指纹'});
     await known.locator('summary').click();
     const knownPath=known.locator('input').nth(0), fingerprint=known.locator('input').nth(1);
     const importKnown=known.getByRole('button',{name:en?'Import & Pin Fingerprint':'导入并锁定指纹',exact:true});
     await knownPath.fill('/fixture/known_hosts');
     await fingerprint.fill('SHA256:fixture-first');
     await importKnown.click();
     await known.getByRole('status').waitFor();
     await knownPath.fill('/fixture/other_known_hosts');
     assert.equal(await known.getByRole('status').count(),0,'new path retained successful import status');
     await importKnown.click();
     await known.getByRole('status').waitFor();
     await fingerprint.fill('SHA256:fixture-second');
     assert.equal(await known.getByRole('status').count(),0,'new fingerprint retained successful import status');
     await importKnown.click();
     await known.getByRole('status').waitFor();
     await probe.evaluate(()=>window.operationsFixture.chosenKnownHosts='');
     await known.getByRole('button',{name:en?'Choose file…':'选择文件…',exact:true}).click();
     await known.getByRole('status').waitFor();
     await probe.evaluate(()=>window.operationsFixture.chosenKnownHosts='/fixture/picked_known_hosts');
     await known.getByRole('button',{name:en?'Choose file…':'选择文件…',exact:true}).click();
     await probe.waitForFunction(()=>document.querySelector('input[placeholder="/Users/you/.ssh/known_hosts"]')?.value==='/fixture/picked_known_hosts');
     assert.equal(await known.getByRole('status').count(),0,'picked file retained successful import status');
     await probe.evaluate(()=>{const f=window.operationsFixture;f.knownImportHold=true;f.knownImportFail=true;});
     await importKnown.click();
     await probe.waitForFunction(()=>Boolean(window.operationsFixture.knownImportRelease));
     assert.equal(await knownPath.isDisabled(),true);
     assert.equal(await fingerprint.isDisabled(),true);
     await probe.evaluate(()=>{const f=window.operationsFixture;f.knownImportHold=false;f.knownImportRelease();});
     await known.getByRole('alert').getByText('fixture known_hosts import failed',{exact:true}).waitFor();
     await probe.evaluate(()=>window.operationsFixture.chosenKnownHosts='');
     await known.getByRole('button',{name:en?'Choose file…':'选择文件…',exact:true}).click();
     await known.getByRole('button',{name:en?'Choose file…':'选择文件…',exact:true}).waitFor();
     await known.getByRole('alert').getByText('fixture known_hosts import failed',{exact:true}).waitFor();
     await fingerprint.fill('SHA256:fixture-third');
     assert.equal(await known.getByRole('alert').count(),0,'new fingerprint retained an old import failure');
     await dialog.getByRole('button',{name:en?'Close dialog':'关闭窗口',exact:true}).click();
     await dialog.waitFor({state:'hidden'});

     await probe.getByRole('button',{name:en?'AI Setup':'AI 接入',exact:true}).click();
     const ai=probe.getByRole('region',{name:en?'AI Setup':'AI 接入',exact:true});
     const toggle=ai.getByRole('button',{name:en?'Other supported tools (25)':'其他支持的工具（25）',exact:true});
     await toggle.click();
     const gemini=ai.locator('[data-tool="gemini"]').getByRole('checkbox');
     await gemini.check();
     await ai.getByRole('button',{name:en?'Install to selected (3)':'安装到所选工具（3）',exact:true}).waitFor();
     await toggle.click();
     const install=ai.getByRole('button',{name:en?'Install to selected (2)':'安装到所选工具（2）',exact:true});
     await install.waitFor();
     await toggle.click();
     assert.equal(await gemini.isChecked(),false,'collapsed row remained selected');
     await gemini.check();
     // Restoring the page also starts collapsed, despite retained store selections.
     await probe.getByRole('button',{name:en?'Hosts':'主机库',exact:true}).click();
     await probe.getByRole('button',{name:en?'AI Setup':'AI 接入',exact:true}).click();
     await install.click();
     await ai.getByRole('status').filter({hasText:en?'Skills installed for all detected tools':'已检测工具均已安装'}).waitFor();
     assert.deepEqual(await probe.evaluate(()=>window.operationsFixture.calls.filter(c=>c.method==='InstallSkill').map(c=>c.args[0]).sort()),['claude','codex']);
     if(en) {
       await probe.getByRole('button',{name:/^Settings/}).first().click();
       await probe.getByRole('button',{name:'Appearance',exact:true}).click();
       await probe.getByRole('radio',{name:'Dark',exact:true}).check();
       await probe.getByRole('radio',{name:'Wisteria Moon',exact:true}).check();
       await probe.locator('html[data-theme=dark][data-theme-id=wisteria-moon]').waitFor();
       await probe.setViewportSize({width:860,height:600});
       await probe.getByRole('dialog').screenshot({path:path.join(output,'appearance-wisteria-moon-en.png'),animations:'disabled'});
       assert.ok(await probe.locator('.appearance-panel').evaluate(el=>el.scrollWidth<=el.clientWidth &&
         el.querySelector('.theme-preview').getBoundingClientRect().bottom<=el.parentElement.getBoundingClientRect().bottom));
       await probe.getByRole('radio',{name:'Light',exact:true}).check();
       assert.ok(await probe.getByRole('radio',{name:'Wisteria Moon',exact:true}).isChecked());
       await probe.getByText('Wisteria Moon · Pearl & Mauve',{exact:true}).waitFor();
       await probe.evaluate(()=>{
         const save=Storage.prototype.setItem;
         Storage.prototype.setItem=function(key,value){
           if(key==='wingsh.themeId')throw new DOMException('Read only','QuotaExceededError');
           return save.call(this,key,value);
         };
       });
       await probe.getByRole('radio',{name:'Pine Dusk',exact:true}).check();
       await probe.getByText(/Appearance changed but could not be saved/).first().waitFor();
       await probe.locator('html[data-theme-id=pine-dusk]').waitFor();
       assert.equal(await probe.evaluate(()=>localStorage.getItem('wingsh.themeId')),'wisteria-moon');
     }
     console.log('PASS: stale key inspections, known_hosts feedback and hidden Skill selections in '+locale);
   }finally{await probe.close();}
 }
 // Unmatched directories and revoked sessions use the desktop authorization flow.
 for(const locale of ['zh-CN','en']){
   const access=await browser.newPage({locale,viewport:{width:1024,height:768}});
   access.setDefaultTimeout(8000);
   try{
     await access.addInitScript(locale=>localStorage.setItem('wingsh.language',locale),locale);
     await access.route('**/tests/fixtures/privacy-runtime.ts*',r=>r.fulfill({contentType:'application/javascript',body:runtime}));
     await access.goto('http://127.0.0.1:5199');
     await access.waitForFunction(()=>window.operationsFixture);
     const en=locale==='en';
     const lib=access.locator('.page-wrap[aria-label="'+(en?'Host Library':'主机库')+'"]');
     await lib.getByText('项目外主机',{exact:true}).waitFor();
     await lib.locator('.lib-row').getByText('项目外主机',{exact:true}).click();
     assert.equal(await access.getByRole('complementary',{name:en?'Host & session inspector':'主机与会话检查器'}).isVisible(),false,'selecting a host opened the inspector');
     await lib.getByRole('button',{name:en?'More actions for 项目外主机':'项目外主机 更多操作',exact:true}).click();
     await access.locator('.popover-menu').getByRole('button',{name:en?'Connection & Access':'连接与授权',exact:true}).click();
     const scopeInspector=access.getByRole('complementary',{name:en?'Host & session inspector':'主机与会话检查器'});
     await scopeInspector.getByText((en?'Inspector · ':'检查器 · ')+'项目外主机',{exact:true}).waitFor();
     const scopeSelect=access.getByLabel(en?'Browsing project filter':'浏览项目筛选',{exact:true});
     await scopeSelect.selectOption('w1');
     await lib.getByText('项目外主机',{exact:true}).waitFor({state:'hidden'});
     await scopeInspector.getByText((en?'Inspector · ':'检查器 · ')+'巡检主机 A',{exact:true}).waitFor();
     assert.equal(await access.evaluate(()=>localStorage.getItem('wingsh.workspaceID')),'w1');
     await access.locator('.sb-proj-row').filter({hasText:'隔离项目'}).click();
     assert.equal(await access.evaluate(()=>localStorage.getItem('wingsh.workspaceID')),'w1','toggling a project folder changed browsing scope');
     await access.getByRole('button',{name:en?'Expand project 隔离项目':'展开项目 隔离项目',exact:true}).click();
     assert.equal(await access.evaluate(()=>localStorage.getItem('wingsh.workspaceID')),'w1','expanding a project changed browsing scope');
     assert.equal(await access.evaluate(()=>window.operationsFixture.calls.filter(c=>c.method==='RespondWorkspaceAccess').length),0,'browsing changed AI authorization');
     await access.locator('.sb-project-scope').getByRole('button',{name:en?'All':'全部',exact:true}).click();
     await lib.getByText('项目外主机',{exact:true}).waitFor();
     await access.evaluate(()=>{const f=window.operationsFixture;f.workspaces=[{id:'w1',name:'隔离项目',host_ids:['h1','h2']},{id:'empty',name:'空项目',host_ids:[]}];f.emit();});
     await scopeSelect.selectOption('empty');
     await scopeInspector.getByText(en?'No host selected':'未选中主机',{exact:true}).waitFor();
     await scopeSelect.selectOption('w1');
     await scopeInspector.getByText((en?'Inspector · ':'检查器 · ')+'巡检主机 A',{exact:true}).waitFor();
     await access.locator('.sb-project-scope').getByRole('button',{name:en?'All':'全部',exact:true}).click();
     await scopeInspector.getByRole('button',{name:en?'Close inspector':'关闭检查器',exact:true}).click();

     const banner=access.getByLabel(en?'AI workspace access':'AI 项目访问授权',{exact:true});
     const enqueue=async(suggested)=>access.evaluate(suggested=>{
       const f=window.operationsFixture;
       f.workspaceRequests=[{id:'access-test',session_id:'codex-test-session',caller:'codex',directory:'/projects/'+('very-long-project-directory/').repeat(12),suggested_workspace_id:suggested,expires_at:new Date(Date.now()+120000).toISOString()}];f.emit();
     },suggested);
     await enqueue('w1');
     await banner.waitFor();
     const select=banner.getByRole('combobox');
     assert.equal(await select.inputValue(),'w1');
     const approve=banner.getByRole('button',{name:en?'Allow workspace':'授权此项目',exact:true});
     await access.evaluate(()=>window.operationsFixture.workspaceAccessFail=true);
     await approve.click();
     await banner.getByText('测试：项目授权失败',{exact:true}).waitFor();
     await access.evaluate(()=>window.operationsFixture.workspaceAccessFail=false);
     await approve.click();
     await banner.waitFor({state:'hidden'});
     assert.deepEqual(await access.evaluate(()=>window.operationsFixture.calls.filter(c=>c.method==='RespondWorkspaceAccess').at(-1).args),['access-test','w1',true]);
     await enqueue('missing');
     await banner.waitFor();
     assert.equal(await approve.isEnabled(),false);
     await select.selectOption('w1');
     assert.equal(await approve.isEnabled(),true);
     await access.setViewportSize({width:800,height:700});
     assert.ok((await banner.boundingBox()).height < 210, 'long paths must not push the library off screen');
     const directory = banner.locator('details.workspace-directory');
     await directory.locator('summary').click();
     await directory.getByText('/projects/'+('very-long-project-directory/').repeat(12),{exact:true}).waitFor();
     await directory.locator('summary').click();
     assert.ok(await access.locator('.lib-table:visible').evaluate(el=>el.scrollWidth<=el.clientWidth), 'host actions must stay inside the table');
     await access.screenshot({path:path.join(output,'workspace-authorization-'+locale+'.png')});
     assert.equal(await access.evaluate(()=>document.documentElement.scrollWidth>window.innerWidth),false);
     await banner.getByRole('button',{name:en?'Reject':'拒绝',exact:true}).click();
     await banner.waitFor({state:'hidden'});
     assert.deepEqual(await access.evaluate(()=>window.operationsFixture.calls.filter(c=>c.method==='RespondWorkspaceAccess').at(-1).args),['access-test','',false]);
     await access.setViewportSize({width:1280,height:900});
     await access.getByRole('button',{name:en?'Sessions':'会话',exact:true}).click();
     await access.locator('.sb-proj-wrap').filter({has:access.getByRole('button',{name:en?'Edit workspace 隔离项目':'编辑项目 隔离项目',exact:true})}).hover();
     await access.getByRole('button',{name:en?'Edit workspace 隔离项目':'编辑项目 隔离项目',exact:true}).click();
     const modal=access.getByRole('dialog');
     await modal.screenshot({path:path.join(output,'project-editor-'+locale+'.png')});
     const saveProject=modal.getByRole('button',{name:en?'Save Changes':'保存修改',exact:true});
     await modal.getByRole('button',{name:en?'Delete Workspace':'删除项目',exact:true}).click();
     assert.equal(await saveProject.count(),0);
     await modal.getByRole('button',{name:en?'Confirm Delete':'确认删除',exact:true}).waitFor();
     await access.keyboard.press('Escape');
     await saveProject.waitFor();
     const nameField=modal.locator('#workspace-name');
     const original=await nameField.inputValue();
     await nameField.fill(original+' edit');
     await access.keyboard.press('Escape');
     await modal.getByRole('button',{name:en?'Keep editing':'继续编辑',exact:true}).waitFor();
     await access.keyboard.press('Escape');
     assert.equal(await nameField.inputValue(),original+' edit');
     assert.equal(await access.evaluate(()=>window.operationsFixture.calls.some(c=>['SaveWorkspace','DeleteWorkspace'].includes(c.method))),false);
     await nameField.fill(original);
     await modal.getByRole('button',{name:en?'Revoke AI session access':'撤销此项目的 AI 会话授权',exact:true}).click();
     await modal.getByText(en?'Local project directory (AI matches this workspace automatically)':'本地项目目录（AI 自动匹配此项目）',{exact:true}).waitFor();
     await modal.getByRole('status').filter({hasText:en?'Existing AI sessions revoked':'已撤销此项目'}).waitFor();
     assert.deepEqual(await access.evaluate(()=>window.operationsFixture.calls.filter(c=>c.method==='RevokeWorkspaceAccess').at(-1).args),['w1']);
     console.log('PASS: workspace authorization, failed retry, stale suggestion, rejection, revoke and compact layout in '+locale);
   }finally{await access.close();}
 }
 // Resource readings live beside the session tabs and follow the foreground host.
 for(const locale of ['zh-CN','en']){
   const probe=await browser.newPage({locale,viewport:{width:1280,height:900}});
   probe.setDefaultTimeout(8000);
   try{
     await probe.clock.install();
     await probe.addInitScript(locale=>{
       localStorage.setItem('wingsh.workspaceID','w1');
       localStorage.setItem('wingsh.language',locale);
     },locale);
     await probe.route('**/tests/fixtures/privacy-runtime.ts*',r=>r.fulfill({contentType:'application/javascript',body:runtime}));
     await probe.goto('http://127.0.0.1:5199');
     const en=locale==='en';
     const openStatus=async name=>{
       await probe.getByRole('button',{name:en?'Hosts':'主机库',exact:true}).click();
       await probe.getByRole('button',{name:en?'More actions for '+name:name+' 更多操作',exact:true}).click();
       await probe.locator('.popover-menu').getByRole('button',{name:en?'Server Status':'服务器状态',exact:true}).click();
     };
     await probe.evaluate(()=>window.operationsFixture.pulseStructured=true);
     await openStatus('巡检主机 A');
     const view=probe.locator('.host-session-wrap:visible .session-strip');
     assert.equal(await view.getByRole('tab',{name:en?'Status':'状态',exact:true}).count(),0);
     const metrics=view.getByLabel(en?'Server resource metrics':'服务器资源指标',{exact:true});
     await metrics.getByText('12.5%',{exact:true}).waitFor();
     assert.equal(await metrics.locator('.pulse-metric').count(),3);
     assert.equal(await view.getByRole('table').count(),0);
     for(const label of ['进程','容器','服务','日志','磁盘详情','内存详情','Processes','Containers','Services','Logs','Disk details','Memory details']){
       assert.equal(await view.getByRole('button',{name:label,exact:true}).count(),0);
     }
     const pulseCount=()=>probe.evaluate(()=>window.operationsFixture.calls.filter(c=>c.method==='Pulse').length);
     const initial=await pulseCount();
     await probe.evaluate(()=>window.operationsFixture.cpuPercent=37.5);
     await probe.clock.fastForward(10_001);
     await probe.waitForFunction(n=>window.operationsFixture.calls.filter(c=>c.method==='Pulse').length>n,initial);
     await metrics.getByText('37.5%',{exact:true}).waitFor();
     await probe.evaluate(()=>window.operationsFixture.pulseFail=true);
     await probe.clock.fastForward(10_001);
     await metrics.getByRole('alert').waitFor();
     assert.match(await metrics.getByRole('alert').innerText(),/采样无权限/);
     await probe.evaluate(()=>{window.operationsFixture.pulseFail=false;window.operationsFixture.cpuPercent=12.5});
     await probe.clock.fastForward(10_001);
     await metrics.getByText('12.5%',{exact:true}).waitFor();
     await probe.evaluate(()=>{
       Object.defineProperty(document,'hidden',{configurable:true,get:()=>true});
       document.dispatchEvent(new Event('visibilitychange'));
     });
     const appHidden=await pulseCount();
     await probe.clock.fastForward(30_000);
     assert.equal(await pulseCount(),appHidden);
     await probe.evaluate(()=>{
       Object.defineProperty(document,'hidden',{configurable:true,get:()=>false});
       document.dispatchEvent(new Event('visibilitychange'));
     });
     await probe.waitForFunction(n=>window.operationsFixture.calls.filter(c=>c.method==='Pulse').length>n,appHidden);
     await view.getByRole('button',{name:en?'Sample CPU / Memory / Root disk':'采样 CPU / 内存 / 根分区',exact:true}).waitFor({state:'visible'});
     await probe.getByRole('button',{name:en?'Hosts':'主机库',exact:true}).click();
     const hiddenCount=await pulseCount();
     await probe.clock.fastForward(30_000);
     assert.equal(await pulseCount(),hiddenCount);
     await openStatus('巡检主机 B');
     await metrics.getByText('12.5%',{exact:true}).waitFor();
     assert.equal(await probe.evaluate(()=>window.operationsFixture.calls.filter(c=>c.method==='Pulse').at(-1).args[0].connection_id),'c2');
     await openStatus('巡检主机 A');
     await metrics.waitFor();
     await probe.waitForFunction(()=>window.operationsFixture.calls.filter(c=>c.method==='Pulse').at(-1).args[0].connection_id==='c1');
     assert.equal(await probe.evaluate(()=>window.operationsFixture.calls.filter(c=>['Inspect','ServerStatus'].includes(c.method)).length),0);
     assert.ok(await metrics.evaluate(el=>el.scrollWidth<=el.clientWidth));
     await probe.screenshot({path:path.join(output,'live-host-status-'+locale+'.png')});
     await probe.setViewportSize({width:900,height:700});
     await settleLayout(probe);
     assert.ok(await metrics.evaluate(el=>el.scrollWidth<=el.clientWidth));
     await probe.screenshot({path:path.join(output,'live-host-status-'+locale+'-compact.png'),animations:'disabled'});
     const aiName=en?'AI Setup':'AI 接入';
     await probe.getByRole('button',{name:aiName,exact:true}).click();
     const aiPage=probe.getByRole('region',{name:aiName,exact:true});
     await aiPage.getByRole('heading',{name:aiName,exact:true}).waitFor();
     assert.equal(await probe.getByRole('dialog').count(),0);
     await probe.reload();
     await aiPage.getByRole('heading',{name:aiName,exact:true}).waitFor();
     assert.equal(await probe.getByRole('button',{name:aiName,exact:true}).getAttribute('aria-pressed'),'true');
     assert.equal(await probe.evaluate(()=>window.operationsFixture.calls.filter(c=>['InstallCLI','InstallSkill'].includes(c.method)).length),0,'restoring setup installed components without a click');
     await probe.getByRole('button',{name:en?'Hosts':'主机库',exact:true}).click();
     await probe.getByRole('button',{name:en?'Open command palette':'打开全局快速切换',exact:true}).click();
     const palette=probe.getByRole('dialog',{name:en?'Command palette':'全局快速切换',exact:true});
     await palette.getByRole('textbox').fill(aiName);
     await palette.getByRole('option').filter({hasText:aiName}).click();
     await aiPage.getByRole('heading',{name:aiName,exact:true}).waitFor();
     assert.equal(await probe.getByRole('dialog').count(),0,'command palette opened a setup modal');
     const diagnosticsToggle=aiPage.getByRole('button',{name:en?'Components & diagnostics':'组件与诊断',exact:true});
     assert.equal(await diagnosticsToggle.getAttribute('aria-expanded'),'false');
     await probe.evaluate(()=>window.operationsFixture.skills={codex:{current:true}});
     await aiPage.getByRole('button',{name:en?'Re-check':'重新检查',exact:true}).click();
     await aiPage.getByText(en?'Open a configured AI in your project directory, then send the prompt below.':'在对应项目目录打开已配置的 AI，再发送下面指令。',{exact:true}).waitFor();
     await aiPage.getByRole('button',{name:en?'Copy test prompt for AI':'复制给 AI 的测试指令',exact:true}).waitFor();
     assert.equal(await diagnosticsToggle.getAttribute('aria-expanded'),'false','recheck expanded diagnostics');
     await probe.screenshot({path:path.join(output,'ai-setup-navigation-'+locale+'.png')});
     // Run installation and operation-error recovery in both interface languages.
     const aiRow=id=>aiPage.locator('[data-tool="'+id+'"]');
     const recheck=()=>aiPage.getByRole('button',{name:en?'Re-check':'重新检查',exact:true}).click();
     await probe.evaluate(()=>{const f=window.operationsFixture;f.cliSource='shell';f.skills={claude:{current:true},codex:{current:false,status:'error',error:'EACCES: permission denied'}};});
     await recheck();
     await aiRow('codex').getByRole('status').getByText(en?'Check failed':'检查失败',{exact:true}).waitFor();
     await aiPage.getByRole('status').filter({hasText:en?'Some tool checks failed':'有工具检查失败'}).waitFor();
     assert.equal(await aiPage.getByRole('status').filter({hasText:en?'Skills installed for all detected tools':'已检测工具均已安装'}).count(),0);
     await probe.evaluate(()=>{const f=window.operationsFixture;f.skills.codex={current:false};f.skillFailTarget='codex';});
     await recheck();
     const installCodex=()=>aiRow('codex').getByRole('button',{name:en?'Install or update Codex Skill':'安装或更新 Codex Skill',exact:true}).click();
     await installCodex();
     await aiRow('codex').getByRole('status').getByText(en?'Installation failed':'安装失败',{exact:true}).waitFor();
     await probe.evaluate(()=>window.operationsFixture.skillFailTarget='');
     await installCodex();
     await aiRow('codex').getByRole('status').getByText(en?'Installed':'已安装',{exact:true}).waitFor();
     await aiPage.getByRole('status').filter({hasText:en?'Skills installed for all detected tools':'已检测工具均已安装'}).waitFor();
     await probe.evaluate(()=>window.operationsFixture.diagnosticsFail=true);
     await recheck();
     await aiPage.getByRole('status').filter({hasText:en?'Setup checks did not pass':'配置检查未通过'}).waitFor();
     await probe.evaluate(()=>window.operationsFixture.diagnosticsFail=false);
     await recheck();
     // A failed removal keeps the installed state and retries RemoveSkill with a fresh preview.
     await aiRow('codex').getByRole('button',{name:en?'Codex installation details':'Codex 安装详情',exact:true}).click();
     await aiRow('codex').getByRole('button',{name:en?'Uninstall WingSH Skill for Codex':'卸载 Codex 的 WingSH Skill',exact:true}).click();
     let changeDialog=probe.getByRole('dialog',{name:en?'Uninstall WingSH Skill':'卸载 WingSH Skill',exact:true});
     await changeDialog.getByText('/isolated/codex/skills/wingsh/SKILL.md',{exact:true}).waitFor();
     await probe.evaluate(()=>window.operationsFixture.skillChanged=true);
     await changeDialog.getByRole('button',{name:en?'Uninstall':'确认卸载',exact:true}).click();
     await changeDialog.getByRole('alert').waitFor();
     await changeDialog.getByRole('button',{name:en?'Cancel':'取消',exact:true}).click();
     await aiRow('codex').getByRole('alert').filter({hasText:en?'Removal failed':'移除失败'}).waitFor();
     await recheck();
     await aiRow('codex').getByRole('status').getByText(en?'Installed':'已安装',{exact:true}).waitFor();
     assert.equal(await aiRow('codex').getByRole('checkbox').count(),0);
     await aiPage.getByRole('status').filter({hasText:en?'Some operations failed; retry':'有操作失败，请重试'}).waitFor();
     await probe.screenshot({path:path.join(output,'ai-setup-remove-failed-'+locale+'.png')});
     const retryRemovalStart=await probe.evaluate(()=>window.operationsFixture.calls.length);
     await aiRow('codex').getByRole('button',{name:en?'Retry removing Codex Skill':'重试移除 Codex Skill',exact:true}).click();
     await changeDialog.getByText('/isolated/codex/skills/wingsh/SKILL.md',{exact:true}).waitFor();
     await probe.evaluate(()=>window.operationsFixture.skillChanged=false);
     await changeDialog.getByRole('button',{name:en?'Uninstall':'确认卸载',exact:true}).click();
     await changeDialog.waitFor({state:'hidden'});
     await aiRow('codex').getByRole('status').getByText(en?'Not installed':'未安装',{exact:true}).waitFor();
     assert.equal(await aiRow('codex').getByRole('checkbox').isEnabled(),true);
     assert.deepEqual(await probe.evaluate(n=>window.operationsFixture.calls.slice(n).filter(c=>['PreviewSkillChange','RemoveSkill','UpdateSkill','InstallSkill'].includes(c.method)).map(c=>c.method),retryRemovalStart),['PreviewSkillChange','RemoveSkill']);
     // Failed updates also retain their operation so Retry cannot become an install.
     await aiRow('claude').getByRole('button',{name:en?'Claude Code installation details':'Claude Code 安装详情',exact:true}).click();
     await aiRow('claude').getByRole('button',{name:en?'Review update':'查看更新',exact:true}).click();
     changeDialog=probe.getByRole('dialog',{name:en?'Update WingSH Skill':'更新 WingSH Skill',exact:true});
     await changeDialog.getByText('user instructions',{exact:true}).waitFor();
     await probe.evaluate(()=>window.operationsFixture.skillChanged=true);
     await changeDialog.getByRole('button',{name:en?'Update':'确认更新',exact:true}).click();
     await changeDialog.getByRole('alert').waitFor();
     await changeDialog.getByRole('button',{name:en?'Cancel':'取消',exact:true}).click();
     await aiRow('claude').getByRole('alert').filter({hasText:en?'Update failed':'更新失败'}).waitFor();
     await aiRow('claude').getByRole('status').getByText(en?'Installed':'已安装',{exact:true}).waitFor();
     assert.equal(await aiRow('claude').getByRole('checkbox').count(),0);
     const retryUpdateStart=await probe.evaluate(()=>window.operationsFixture.calls.length);
     await aiRow('claude').getByRole('button',{name:en?'Retry updating Claude Code Skill':'重试更新 Claude Code Skill',exact:true}).click();
     await changeDialog.getByText('user instructions',{exact:true}).waitFor();
     await probe.evaluate(()=>window.operationsFixture.skillChanged=false);
     await changeDialog.getByRole('button',{name:en?'Update':'确认更新',exact:true}).click();
     await changeDialog.waitFor({state:'hidden'});
     assert.deepEqual(await probe.evaluate(n=>window.operationsFixture.calls.slice(n).filter(c=>['PreviewSkillChange','RemoveSkill','UpdateSkill','InstallSkill'].includes(c.method)).map(c=>c.method),retryUpdateStart),['PreviewSkillChange','UpdateSkill']);
     await probe.evaluate(()=>window.operationsFixture.skills.minimax={current:true});
     await recheck();
     await aiPage.getByRole('button',{name:en?'Other supported tools (25)':'其他支持的工具（25）',exact:true}).click();
     await aiRow('minimax').getByRole('status').getByText(en?'Installed':'已安装',{exact:true}).waitFor();
     assert.equal(await aiRow('minimax').getByRole('checkbox').count(),0);
     assert.ok(await probe.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'AI setup error recovery overflows');
     console.log('PASS: AI setup check failure, install retry, removal/update retry and independent installation state in '+locale);
     console.log('PASS: inline resource readings, automatic refresh and recovery, hidden-page pause and host isolation in '+locale);
   }finally{await probe.close();}
 }
 page=await browser.newPage({ locale: 'zh-CN', viewport:{width:1280,height:900}});page.setDefaultTimeout(8000);
 await page.addInitScript(()=>localStorage.setItem('wingsh.workspaceID','w1'));
 const errors=[];page.on('pageerror',e=>errors.push(e.message));
 await page.route('**/tests/fixtures/privacy-runtime.ts*',r=>r.fulfill({contentType:'application/javascript',body:runtime}));
 await page.goto('http://127.0.0.1:5199');
 await page.getByRole('button',{name:'主机库',exact:true}).click();
 const library=page.locator('[aria-label="主机库"]:not([hidden])');
 // Independent pending-job fixtures for approval tests below.
 await page.evaluate(()=>{
   const f=window.operationsFixture;
   for(const [i,host_id,connection_id] of [[2,'h1','c1'],[3,'h2','c2']]){
     f.jobs.push({...f.jobs[0],job_id:'inspect-'+i,name:'巡检 disk',host_id,connection_id,idempotency_key:'inspect-'+i,file_apply:undefined,inspection:{kind:'disk'}});
   }
   f.emit();
 });
 let dialog;
 await library.locator('.lib-row').filter({hasText:'巡检主机 A'}).getByText('巡检主机 A',{exact:true}).click();
 const inspectorDock=page.getByRole('complementary',{name:'主机与会话检查器'});
 assert.equal(await inspectorDock.isVisible(),false,'host selection opened inspector');
 await library.getByRole('button',{name:'巡检主机 A 更多操作',exact:true}).click();
 await page.locator('.popover-menu').getByRole('button',{name:'连接与授权',exact:true}).click();
 await inspectorDock.getByText('SSH 连接（1）',{exact:true}).click();
 await inspectorDock.getByText('连接 #1',{exact:true}).waitFor();
 await inspectorDock.getByRole('button',{name:'复制连接地址',exact:true}).click();
 assert.equal(await page.evaluate(()=>window.operationsFixture.clipboard),'tester@192.0.2.1:22');
 await inspectorDock.screenshot({path:path.join(output,'inspector-connection.png')});
 await inspectorDock.getByText('限时免确认',{exact:true}).click();
 await inspectorDock.getByRole('button',{name:'仅只读巡检',exact:true}).click();
 await inspectorDock.getByRole('button',{name:'授予所选巡检 15 分钟',exact:true}).waitFor();
 await inspectorDock.getByRole('button',{name:'取消',exact:true}).click();
 await inspectorDock.getByRole('button',{name:'关闭检查器',exact:true}).click();
 await library.getByRole('button',{name:'巡检主机 A 更多操作',exact:true}).click();
 await page.locator('.popover-menu').getByRole('button',{name:'服务器状态',exact:true}).click();
 const opsView=page.locator('.host-session-wrap:visible .session-strip');
 await opsView.waitFor();
 const sampleButton=opsView.getByRole('button',{name:'采样 CPU / 内存 / 根分区',exact:true});
 await page.evaluate(()=>window.operationsFixture.pulseHold=true);
 await sampleButton.click();await page.waitForFunction(()=>Boolean(window.operationsFixture.pulseRelease));
 await page.evaluate(()=>{window.operationsFixture.pulseHold=false;window.operationsFixture.pulseRelease()});
 await opsView.getByText(/cpu=1% memory=42% root_free=80%/).waitFor();
 await page.evaluate(()=>window.operationsFixture.pulseFail=true);await sampleButton.click();
 await opsView.getByRole('alert').filter({hasText:'测试：采样无权限'}).waitFor();
 await page.evaluate(()=>window.operationsFixture.pulseFail=false);await sampleButton.click();
 await page.waitForFunction(()=>!document.body.innerText.includes('测试：采样无权限'));
 await page.screenshot({path:path.join(output,'host-resource-status.png')});
 // Open safe editing and file backups from the 文件 (SFTP) tab.
 await page.locator('.host-session-wrap:not([hidden])').getByRole('tab',{name:'文件',exact:true}).click();
 const filesView=page.locator('[aria-label="巡检主机 A 文件"]');
 await filesView.getByText('config',{exact:true}).waitFor();
 await page.evaluate(()=>window.operationsFixture.hold=true);
 await filesView.getByRole('button',{name:'安全编辑 config',exact:true}).click();
 const safeEdit=page.getByRole('dialog',{name:'安全编辑'});
 await safeEdit.waitFor();
 await page.waitForFunction(()=>Boolean(window.operationsFixture.release));
 assert.equal(await safeEdit.getByRole('button',{name:'关闭',exact:true}).isDisabled(),true,'in-flight read must block closing editor');
 await page.evaluate(()=>{window.operationsFixture.hold=false;window.operationsFixture.release()});
 await safeEdit.getByLabel('安全编辑文件内容',{exact:true}).fill('after=true\n');
 assert.equal(await safeEdit.getByLabel('安全编辑文件内容',{exact:true}).inputValue(),'after=true\n');
 await safeEdit.getByRole('button',{name:'关闭',exact:true}).click();
 await safeEdit.getByText('当前有未保存的修改。确定要放弃草稿并关闭编辑器吗？',{exact:true}).waitFor();
 await safeEdit.getByRole('button',{name:'继续编辑',exact:true}).click();
 assert.equal(await safeEdit.getByLabel('安全编辑文件内容',{exact:true}).inputValue(),'after=true\n');
 const approveBefore=await page.evaluate(()=>window.operationsFixture.calls.filter(c=>c.method==='Approve').length);
 await page.evaluate(()=>window.operationsFixture.fileTransportFail=true);
 await safeEdit.getByRole('button',{name:'安全保存到服务器',exact:true}).click();
 await safeEdit.getByRole('alert').filter({hasText:'提交结果未知'}).waitFor();
 await safeEdit.getByRole('button',{name:'安全保存到服务器',exact:true}).click();
 await safeEdit.getByText('文件变更已提交，正在保存到服务器…',{exact:true}).waitFor();
 assert.equal(await safeEdit.getByLabel('安全编辑文件内容',{exact:true}).isDisabled(),true);
 const calls=await page.evaluate(()=>window.operationsFixture.calls.filter(c=>c.method==='FileCreate'));
 assert.equal(calls.length,2);assert.equal(calls[0].args[0].idempotency_key,calls[1].args[0].idempotency_key,'transport retry changed idempotency key');
 await page.evaluate(()=>{const f=window.operationsFixture;f.fileText='after=true\n';f.fileHash='b'.repeat(64);f.jobs.filter(j=>j.caller==='desktop').at(-1).state='succeeded';});
 await safeEdit.getByRole('button',{name:'重新检查结果',exact:true}).click();
 await safeEdit.getByText('已保存到服务器，并自动留存本地加密备份。',{exact:true}).waitFor();
 assert.equal(await safeEdit.getByLabel('安全编辑文件内容',{exact:true}).isDisabled(),false);
 assert.equal(await safeEdit.getByRole('button',{name:'安全保存到服务器',exact:true}).isDisabled(),true);
 assert.equal(await page.evaluate(()=>window.operationsFixture.calls.filter(c=>c.method==='Approve').length),approveBefore,'desktop save requested AI approval');
 await safeEdit.getByLabel('安全编辑文件内容',{exact:true}).fill('failed draft\n');
 await safeEdit.getByRole('button',{name:'安全保存到服务器',exact:true}).click();
 await page.evaluate(()=>{const j=window.operationsFixture.jobs.filter(j=>j.caller==='desktop').at(-1);j.state='failed';j.error={code:'FILE_CONFLICT',message:'测试哈希冲突'};});
 await safeEdit.getByRole('button',{name:'重新检查结果',exact:true}).click();
 await safeEdit.getByRole('alert').filter({hasText:'测试哈希冲突'}).waitFor();
 assert.equal(await safeEdit.getByLabel('安全编辑文件内容',{exact:true}).inputValue(),'failed draft\n');
 await safeEdit.getByRole('button',{name:'还原修改',exact:true}).click();
 await safeEdit.getByRole('button',{name:'关闭',exact:true}).click();
 await safeEdit.waitFor({state:'detached'});
 // File backups & rollback live inside SFTP toolbar modal.
 await filesView.getByRole('button',{name:'修改备份',exact:true}).click();
 const backupsDlg=page.getByRole('dialog',{name:'文件修改备份 · 巡检主机 A'});
 await backupsDlg.waitFor();
 assert.equal(await backupsDlg.getByLabel('备份项目范围',{exact:true}).count(),0,'host-scoped backup dialog must retain its host scope');
 await backupsDlg.getByRole('button',{name:'回滚此变更',exact:true}).click();
 assert.equal(await page.evaluate(()=>window.operationsFixture.calls.filter(c=>c.method==='FileRollback').length),0);
 await backupsDlg.getByRole('alert').filter({hasText:'将覆盖服务器上的 /tmp/config'}).waitFor();
 await page.screenshot({path:path.join(output,'rollback-confirmation.png')});
 await backupsDlg.getByRole('button',{name:'取消回滚',exact:true}).click();
 assert.equal(await page.evaluate(()=>window.operationsFixture.calls.filter(c=>c.method==='FileRollback').length),0);
 await backupsDlg.getByRole('button',{name:'回滚此变更',exact:true}).click();
 await backupsDlg.getByRole('button',{name:'确认回滚此文件',exact:true}).click();
 assert.equal(await page.evaluate(()=>window.operationsFixture.calls.filter(c=>c.method==='FileRollback').length),1);
 await page.evaluate(()=>{const f=window.operationsFixture;f.fileText='before=true\n';f.fileHash='a'.repeat(64);f.jobs.filter(j=>j.caller==='desktop').at(-1).state='succeeded';});
 await backupsDlg.getByRole('button',{name:'重新检查结果',exact:true}).click();
 await backupsDlg.getByText('文件回滚已完成，原备份与任务记录已保留。',{exact:true}).waitFor();
 await backupsDlg.getByRole('button',{name:'清理备份…',exact:true}).click();
 assert.equal(await page.evaluate(()=>window.operationsFixture.calls.filter(c=>c.method==='DeleteFileBackup').length),0);
 await backupsDlg.getByRole('button',{name:'确认永久清理此备份',exact:true}).click();
 await backupsDlg.getByText('暂无文件备份',{exact:true}).waitFor();
 await page.screenshot({path:path.join(output,'host-operations.png')});
 await backupsDlg.getByRole('button',{name:'关闭',exact:true}).click();
 await backupsDlg.waitFor({state:'detached'});
 await page.getByRole('button',{name:'关闭会话 巡检主机 A',exact:true}).click();
 await page.getByRole('button',{name:'关闭会话 巡检主机 A',exact:true}).waitFor({state:'detached'});
 await page.getByRole('button',{name:'任务与回放',exact:true}).click();
 await page.locator('.sb-project-scope').getByRole('button',{name:'全部',exact:true}).click();
 await page.evaluate(()=>window.operationsFixture.backups=[{spec:{change_id:'orphan',path:'/tmp/orphan',size:10},host_id:'deleted-h',created_at:'2026-11-27T08:00:00Z'}]);
 await page.getByRole('button',{name:'管理文件备份',exact:true}).click();
 dialog=page.getByRole('dialog',{name:'全局加密文件备份'});
 await dialog.getByText('已删除测试机（已删除）',{exact:true}).waitFor();
 assert.equal(await page.evaluate(()=>window.operationsFixture.calls.filter(c=>c.method==='FileBackups').at(-1).args[0].host_id),'');
 await dialog.getByRole('button',{name:'清理备份…',exact:true}).click();
 assert.equal(await page.evaluate(()=>window.operationsFixture.calls.filter(c=>c.method==='DeleteFileBackup').length),1);
 await dialog.getByRole('button',{name:'确认永久清理此备份',exact:true}).click();
 await dialog.getByText('暂无文件备份',{exact:true}).waitFor();
 await dialog.getByRole('button',{name:'关闭',exact:true}).click();
 // Backup storage, local date boundaries, cross-page selection and partial deletion.
 await page.evaluate(()=>{
   const f=window.operationsFixture;
   const now=new Date();
   const old=new Date(now);old.setDate(old.getDate()-60);
   const stamp=(d,h)=>new Date(d.getFullYear(),d.getMonth(),d.getDate(),h).toISOString();
   f.backups=[
     ...Array.from({length:55},(_,i)=>({spec:{change_id:'recent-'+i,path:'/tmp/recent-'+i,size:20},host_id:'deleted-h',created_at:stamp(now,12)})),
     {spec:{change_id:'old-a',path:'/tmp/old-a',size:20},host_id:'deleted-h',created_at:stamp(old,0)},
     {spec:{change_id:'old-b',path:'/tmp/old-b',size:20},host_id:'deleted-h',created_at:stamp(old,23)},
   ];
   f.oldBackupDay=[old.getFullYear(),String(old.getMonth()+1).padStart(2,'0'),String(old.getDate()).padStart(2,'0')].join('-');
 });
 await page.getByRole('button',{name:'管理文件备份',exact:true}).click();
 dialog=page.getByRole('dialog',{name:'全局加密文件备份'});
 await dialog.getByLabel('备份存储用量').filter({hasText:'57 条备份'}).waitFor();
 await dialog.getByLabel('全选筛选结果',{exact:true}).check();
 await dialog.getByText('已选 57 条',{exact:true}).waitFor();
 await dialog.getByRole('button',{name:'下一页',exact:true}).click();
 assert.equal(await dialog.getByRole('checkbox',{name:/^选择备份 /}).count(),7);
 assert.equal(await dialog.getByRole('checkbox',{name:/^选择备份 /}).first().isChecked(),true);
 await dialog.getByLabel('备份时间范围').selectOption('7');
 await dialog.getByText('已选 0 条',{exact:true}).waitFor();
 assert.equal(await dialog.getByText('/tmp/old-a',{exact:true}).count(),0);
 await dialog.getByLabel('备份时间范围').selectOption('older');
 await dialog.getByText('/tmp/old-a',{exact:true}).waitFor();
 await dialog.getByLabel('备份时间范围').selectOption('custom');
 const oldDay=await page.evaluate(()=>window.operationsFixture.oldBackupDay);
 await dialog.getByLabel('备份开始日期').fill(oldDay);
 await dialog.getByLabel('备份结束日期').fill(oldDay);
 assert.equal(await dialog.getByRole('checkbox',{name:/^选择备份 /}).count(),2,'custom dates must include both day boundaries');
 await dialog.getByLabel('备份开始日期').fill('2099-12-31');
 await dialog.getByRole('alert').filter({hasText:'开始日期不能晚于结束日期'}).waitFor();
 assert.equal(await dialog.getByLabel('全选筛选结果',{exact:true}).isDisabled(),true);
 await dialog.getByLabel('备份开始日期').fill(oldDay);
 await dialog.getByLabel('全选筛选结果',{exact:true}).check();
 const deleteCalls=await page.evaluate(()=>window.operationsFixture.calls.filter(c=>c.method==='DeleteFileBackup').length);
 await dialog.getByRole('button',{name:'批量清理所选备份',exact:true}).click();
 assert.equal(await dialog.getByRole('button',{name:'批量清理所选备份',exact:true}).count(),0);
 await dialog.getByRole('button',{name:'取消批量清理',exact:true}).click();
 assert.equal(await page.evaluate(()=>window.operationsFixture.calls.filter(c=>c.method==='DeleteFileBackup').length),deleteCalls);
 await page.evaluate(()=>{window.operationsFixture.backupDeleteFail='old-a';window.operationsFixture.backupDeleteHold=true;});
 await dialog.getByRole('button',{name:'批量清理所选备份',exact:true}).click();
 await dialog.getByRole('button',{name:'确认清理 2 条备份',exact:true}).click();
 await page.waitForFunction(()=>Boolean(window.operationsFixture.backupDeleteRelease));
 assert.equal(await dialog.getByLabel('备份时间范围').isDisabled(),true);
 assert.equal(await dialog.getByRole('button',{name:'批量清理所选备份',exact:true}).isDisabled(),true);
 await page.evaluate(()=>{const f=window.operationsFixture;f.backupDeleteHold=false;f.backupDeleteRelease();});
 await dialog.getByText('已清理 1 条备份，1 条未清理。',{exact:true}).waitFor();
 await dialog.getByRole('alert').filter({hasText:'/tmp/old-a：测试：未决任务需要此备份'}).waitFor();
 await dialog.getByText('已选 1 条',{exact:true}).waitFor();
 await dialog.getByLabel('备份存储用量').filter({hasText:'56 条备份'}).waitFor();
 await page.screenshot({path:path.join(output,'backup-batch-partial.png')});
 await page.setViewportSize({width:760,height:780});
 await page.screenshot({path:path.join(output,'backup-batch-narrow.png')});
 assert.ok(await dialog.evaluate(el=>el.scrollWidth<=el.clientWidth+1),'backup dialog overflows horizontally');
 await page.setViewportSize({width:1280,height:900});
 await page.evaluate(()=>window.operationsFixture.backupDeleteFail='');
 await dialog.getByRole('button',{name:'批量清理所选备份',exact:true}).click();
 await dialog.getByRole('button',{name:'确认清理 1 条备份',exact:true}).click();
 await dialog.getByText('该时间范围内暂无备份',{exact:true}).waitFor();
 await dialog.getByLabel('备份时间范围').selectOption('all');
 await page.evaluate(()=>window.operationsFixture.backupLoadFail=true);
 await dialog.getByRole('button',{name:'刷新备份列表',exact:true}).click();
 await dialog.getByRole('alert').filter({hasText:'测试：备份加载失败'}).waitFor();
 await page.evaluate(()=>window.operationsFixture.backupLoadFail=false);
 await dialog.getByRole('button',{name:'刷新备份列表',exact:true}).click();
 await dialog.getByLabel('备份存储用量').filter({hasText:'55 条备份'}).waitFor();
 assert.equal(await dialog.getByRole('alert').count(),0);
 await dialog.getByRole('button',{name:'关闭',exact:true}).click();
 // Project membership combines with dates and limits confirmed cleanup to the current scope.
 await page.evaluate(()=>{
   const f=window.operationsFixture;
   const now=new Date().toISOString();
   const old=new Date(Date.now()-60*86400000).toISOString();
   f.backups=[
     {spec:{change_id:'project-a-now',path:'/tmp/project-a-now',size:20},host_id:'h1',created_at:now},
     {spec:{change_id:'project-a-old',path:'/tmp/project-a-old',size:20},host_id:'h1',created_at:old},
     {spec:{change_id:'project-shared',path:'/tmp/project-shared',size:20},host_id:'h2',created_at:now},
     {spec:{change_id:'project-none',path:'/tmp/project-none',size:20},host_id:'h3',created_at:now},
     {spec:{change_id:'project-deleted',path:'/tmp/project-deleted',size:20},host_id:'deleted-h',created_at:now},
   ];
   f.workspaces=[{id:'w1',name:'隔离项目',host_ids:['h1','h2']},{id:'w2',name:'共享项目',host_ids:['h2']},{id:'w3',name:'空项目',host_ids:[]}];
   f.emit();
 });
 await page.getByRole('button',{name:'管理文件备份',exact:true}).click();
 dialog=page.getByRole('dialog',{name:'全局加密文件备份'});
 await dialog.getByLabel('备份存储用量').filter({hasText:'5 条备份'}).waitFor();
 const projectFilter=dialog.getByLabel('备份项目范围',{exact:true});
 await projectFilter.locator('option[value="w2"]').waitFor({state:'attached'});
 await projectFilter.selectOption('w1');
 // selectOption waits for the input event, not the asynchronous backup reload.
 await dialog.getByText('全选（3 条）',{exact:true}).waitFor();
 assert.equal(await dialog.getByRole('checkbox',{name:/^选择备份 /}).count(),3);
 await dialog.getByLabel('备份时间范围').selectOption('older');
 await dialog.getByText('/tmp/project-a-old',{exact:true}).waitFor();
 assert.equal(await dialog.getByRole('checkbox',{name:/^选择备份 /}).count(),1);
 await dialog.getByLabel('全选筛选结果',{exact:true}).check();
 await dialog.getByRole('button',{name:'批量清理所选备份',exact:true}).click();
 const priorProjectDeletes=await page.evaluate(()=>window.operationsFixture.calls.filter(c=>c.method==='DeleteFileBackup').length);
 await projectFilter.selectOption('w2');
 await dialog.getByText('当前项目与时间范围内暂无备份',{exact:true}).waitFor();
 assert.equal(await dialog.getByRole('button',{name:'确认清理 1 条备份',exact:true}).count(),0);
 await dialog.getByText('已选 0 条',{exact:true}).waitFor();
 await dialog.getByLabel('备份时间范围').selectOption('all');
 await dialog.getByText('/tmp/project-shared',{exact:true}).waitFor();
 await dialog.getByText('项目：隔离项目、共享项目',{exact:true}).waitFor();
 assert.equal(await dialog.getByRole('checkbox',{name:/^选择备份 /}).count(),1);
 await dialog.getByLabel('全选筛选结果',{exact:true}).check();
 await dialog.getByRole('button',{name:'批量清理所选备份',exact:true}).click();
 await dialog.getByRole('button',{name:'确认清理 1 条备份',exact:true}).click();
 await dialog.getByText('当前项目与时间范围内暂无备份',{exact:true}).waitFor();
 assert.deepEqual(await page.evaluate(n=>window.operationsFixture.calls.filter(c=>c.method==='DeleteFileBackup').slice(n).map(c=>c.args[0]),priorProjectDeletes),['project-shared']);
 await dialog.getByLabel('备份存储用量').filter({hasText:'4 条备份'}).waitFor();
 await projectFilter.selectOption('unassigned');
 await dialog.getByText('/tmp/project-none',{exact:true}).waitFor();
 await dialog.getByText('/tmp/project-deleted',{exact:true}).waitFor();
 assert.equal(await dialog.getByRole('checkbox',{name:/^选择备份 /}).count(),2);
 await projectFilter.selectOption('w3');
 await dialog.getByText('当前项目与时间范围内暂无备份',{exact:true}).waitFor();
 assert.equal(await dialog.getByLabel('全选筛选结果',{exact:true}).isDisabled(),true);
 await projectFilter.selectOption('w1');
 await dialog.getByLabel('全选筛选结果',{exact:true}).check();
 const selectionBeforeRefresh=await dialog.getByText(/^已选 \d+ 条$/).innerText();
 const snapshotsBefore=await page.evaluate(()=>window.operationsFixture.calls.filter(c=>c.method==='Snapshot').length);
 await page.evaluate(()=>window.operationsFixture.emit());
 await page.waitForFunction(n=>window.operationsFixture.calls.filter(c=>c.method==='Snapshot').length>n,snapshotsBefore);
 await dialog.getByText(selectionBeforeRefresh,{exact:true}).waitFor();
 await page.evaluate(()=>{const f=window.operationsFixture;f.workspaces[0].host_ids=[];f.emit();});
 await dialog.getByText('已选 0 条',{exact:true}).waitFor();
 await dialog.getByText('当前项目与时间范围内暂无备份',{exact:true}).waitFor();
 await page.evaluate(()=>{const f=window.operationsFixture;f.workspaces[0].host_ids=['h1','h2'];f.emit();});
 await dialog.getByText('/tmp/project-a-now',{exact:true}).waitFor();
 await dialog.getByText('已选 0 条',{exact:true}).waitFor();
 await dialog.getByLabel('全选筛选结果',{exact:true}).check();
 await dialog.getByRole('button',{name:'批量清理所选备份',exact:true}).click();
 await page.screenshot({path:path.join(output,'backup-project-confirmation.png')});
 await page.setViewportSize({width:760,height:780});
 await page.screenshot({path:path.join(output,'backup-project-narrow.png')});
 assert.ok(await dialog.evaluate(el=>el.scrollWidth<=el.clientWidth+1),'project filter overflows horizontally');
 await page.setViewportSize({width:1280,height:900});
 await dialog.getByRole('button',{name:'取消批量清理',exact:true}).click();
 await page.evaluate(()=>{const f=window.operationsFixture;f.workspaces=f.workspaces.filter(w=>w.id!=='w1');f.emit();});
 await projectFilter.locator('option:checked').filter({hasText:'项目已删除'}).waitFor({state:'attached'});
 await dialog.getByText('当前项目与时间范围内暂无备份',{exact:true}).waitFor();
 assert.equal(await dialog.getByLabel('全选筛选结果',{exact:true}).isDisabled(),true);
 await dialog.getByRole('button',{name:'关闭',exact:true}).click();
 await page.evaluate(()=>{const f=window.operationsFixture;delete f.workspaces;f.emit();});
 const exportButton=page.getByRole('button',{name:'导出脱敏排障包',exact:true});
 const toolbarWidth=await exportButton.evaluate(e=>e.getBoundingClientRect().width);
 assert.ok(toolbarWidth<240,'export action stretched across history page');
 await exportButton.click();
 dialog=page.getByRole('dialog',{name:'导出脱敏排障包'});await dialog.getByRole('checkbox').first().check();
 await page.evaluate(()=>window.operationsFixture.reportFail=true);await dialog.getByRole('button',{name:'生成并预览',exact:true}).click();
 await dialog.getByRole('alert').filter({hasText:'测试模型不可用'}).waitFor();
 assert.equal(await dialog.getByRole('button',{name:'保存 Markdown…',exact:true}).count(),0);
 await page.evaluate(()=>window.operationsFixture.reportFail=false);await dialog.getByRole('button',{name:'生成并预览',exact:true}).click();
 await dialog.getByText(/脱敏模式：内置规则/).waitFor();
 assert.equal(await dialog.getByRole('checkbox').count(),0);
 await dialog.screenshot({path:path.join(output,'report-preview.png')});
 await dialog.getByRole('button',{name:'保存 Markdown…',exact:true}).click();await dialog.getByText('已保存：/isolated/report.md',{exact:true}).waitFor();
 await dialog.getByRole('button',{name:'另存为…',exact:true}).waitFor();
 assert.ok(await dialog.locator('.report-body').evaluate(el=>el.scrollHeight<=el.clientHeight+1),'report path must stay visible');
 await dialog.screenshot({path:path.join(output,'redacted-report.png')});
 await dialog.getByRole('button',{name:'返回修改选择',exact:true}).click();
 assert.equal(await dialog.getByRole('button',{name:'保存 Markdown…',exact:true}).count(),0);
 assert.equal(await dialog.getByRole('checkbox').first().isChecked(),true);
 await dialog.getByRole('button',{name:'清空选择',exact:true}).click();
 assert.equal(await dialog.getByRole('button',{name:'生成并预览',exact:true}).isDisabled(),true);
 await dialog.getByRole('button',{name:'关闭',exact:true}).click();
 // Approval drawer auto-opened for new pending requests; if closed, open it.
 // Non-production file changes approve directly without an extra review checkbox; high-risk requests still require explicit review.
 const dock=page.getByRole('complementary',{name:'AI 审批抽屉'});
 if (!(await dock.isVisible())) {
   await page.getByRole('button',{name:/^AI 待审批/}).click();
 }
 await dock.getByLabel('文件 Diff 审阅').waitFor();
 const approve=dock.getByRole('button',{name:/批准执行/});
 assert.equal(await dock.getByLabel('我已审阅此项请求的目标和完整内容').count(),0,'non-production file change should not require extra review checkbox');
 assert.equal(await approve.isDisabled(),false,'non-production file change should be directly approvable');
 await approve.click();
 await page.waitForFunction(()=>window.operationsFixture.calls.filter(c=>c.method==='Approve').length===1);
 // Switch to the high-risk inspection item (leaving file2 pending for dark-mode Diff review later) and verify explicit review enforcement.
 await dock.getByRole('tab',{name:/巡检 disk\s+巡检主机 A/}).click();
 await dock.getByLabel('我已审阅此项请求的目标和完整内容').waitFor();
 assert.equal(await approve.isDisabled(),true);
 await dock.getByLabel('我已审阅此项请求的目标和完整内容').check();
 await page.evaluate(()=>document.body.dispatchEvent(new KeyboardEvent('keydown',{key:'Enter',metaKey:true,repeat:true,bubbles:true})));
 assert.equal(await page.evaluate(()=>window.operationsFixture.calls.filter(c=>c.method==='Approve').length),1);
 await page.evaluate(()=>window.operationsFixture.approveFail=true);await approve.click();await page.getByText('审批测试失败',{exact:false}).first().waitFor();
 assert.equal(await approve.isDisabled(),true,'failure must require renewed review');
 await page.evaluate(()=>window.operationsFixture.approveFail=false);await dock.getByLabel('我已审阅此项请求的目标和完整内容').check();await approve.click();
 await page.waitForFunction(()=>window.operationsFixture.calls.filter(c=>c.method==='Approve').length===3);
 await dock.getByRole('tab',{name:/巡检 disk\s+巡检主机 B/}).click();
 await dock.getByLabel('我已审阅此项请求的目标和完整内容').waitFor();
 await delay(100);assert.equal(await approve.isDisabled(),true,'next request inherited review');
 await page.screenshot({path:path.join(output,'file-review.png')});
 await dock.getByRole('button',{name:'收起审批面板',exact:true}).click();
 await page.getByRole('button',{name:'AI 接入',exact:true}).click();
 const aiSetup=page.getByRole('region',{name:'AI 接入',exact:true});
 await aiSetup.getByRole('heading',{name:'AI 接入',exact:true}).waitFor();
 assert.equal(await page.getByRole('dialog').count(),0,'AI setup should be a main page');
 assert.equal(await page.getByRole('button',{name:'AI 接入',exact:true}).getAttribute('aria-pressed'),'true');
 assert.equal(await page.evaluate(()=>JSON.parse(localStorage.getItem('wingsh.location')).mainView),'ai-setup');
 await page.getByRole('button',{name:'主机库',exact:true}).click();
 await aiSetup.waitFor({state:'hidden'});
 await page.getByRole('button',{name:'AI 接入',exact:true}).click();
 const toolRow=id=>aiSetup.locator('[data-tool="'+id+'"]');
 const universalCard=aiSetup.locator('.ai-universal-skill');
 await universalCard.getByRole('status').getByText('未安装',{exact:true}).waitFor();
 assert.equal(await universalCard.getByRole('button',{name:'复制验证指令给 AI',exact:true}).count(),0);
 await aiSetup.getByRole('button',{name:'复制给 AI 安装',exact:true}).click();
 assert.ok((await page.evaluate(()=>window.operationsFixture.clipboard)).includes('~/.agents/skills/wingsh/SKILL.md'));
 assert.ok((await page.evaluate(()=>window.operationsFixture.clipboard)).includes('fixture full SKILL.md'));
 assert.equal(await aiSetup.locator('[data-tool="universal"]').count(),0,'universal scope must not appear as an AI tool');
 await toolRow('codex').getByRole('checkbox',{name:'选择 Codex',exact:true}).waitFor();
 const otherToolsToggle=aiSetup.getByRole('button',{name:'其他支持的工具（25）',exact:true});
 const otherToolsBody=aiSetup.locator('#ai-other-tools-list');
 assert.equal(await otherToolsToggle.getAttribute('aria-expanded'),'false');
 assert.equal(await otherToolsBody.isVisible(),false);
 assert.equal(await aiSetup.getByRole('checkbox').count(),2);
 assert.equal(await aiSetup.getByRole('radio').count(),0);
 assert.equal(await toolRow('codex').getByRole('checkbox').isChecked(),true);
 assert.equal(await toolRow('claude').getByRole('checkbox').isChecked(),true);
 await otherToolsToggle.click();
 assert.equal(await otherToolsBody.isVisible(),true);
 assert.equal(await aiSetup.getByRole('checkbox').count(),26);
 assert.equal(await toolRow('gemini').getByRole('checkbox').isChecked(),false);
 await toolRow('doubao').waitFor();
 assert.equal(await toolRow('doubao').getByRole('checkbox').count(),0,'guided import must not enter direct-install selection');
 await toolRow('doubao').getByRole('button',{name:/复制 .*Skill 安装指令|Copy .*Skill setup instructions/}).click();
 await page.waitForFunction(()=>window.operationsFixture.clipboard.includes('Doubao Work plugin Skills')&&window.operationsFixture.clipboard.includes('fixture full SKILL.md'));
 await otherToolsToggle.click();
 assert.equal(await otherToolsBody.isVisible(),false);
 await page.evaluate(()=>{const f=window.operationsFixture;f.skills={...f.skills,doubao:{detected:true,detection_source:'application',detection_path:'/Applications/Doubao.app/Contents/MacOS/Doubao'},gemini:{config_found:true}};});
 await aiSetup.getByRole('button',{name:'重新检查',exact:true}).click();
 await aiSetup.getByText('本机已检测到（3）',{exact:true}).waitFor();
 await toolRow('doubao').getByRole('status').getByText('由 AI 安装',{exact:true}).waitFor();
 assert.equal(await toolRow('doubao').getByRole('checkbox').count(),0);
 await aiSetup.getByRole('button',{name:'安装到所选工具（2）',exact:true}).waitFor();
 await aiSetup.getByRole('button',{name:'取消全选',exact:true}).click();
 await aiSetup.getByRole('button',{name:'全选未安装（2）',exact:true}).click();
 await aiSetup.getByRole('button',{name:'安装到所选工具（2）',exact:true}).waitFor();
 await toolRow('doubao').getByRole('button',{name:'豆包 安装详情',exact:true}).click();
 await toolRow('doubao').getByText('发现桌面应用',{exact:true}).waitFor();
 await toolRow('doubao').getByText('/Applications/Doubao.app/Contents/MacOS/Doubao',{exact:true}).waitFor();
 await page.screenshot({path:path.join(output,'ai-setup-doubao-detected.png')});
 await aiSetup.getByRole('button',{name:'其他支持的工具（24）',exact:true}).click();
 await toolRow('gemini').getByText('发现配置',{exact:true}).waitFor();
 assert.equal(await toolRow('gemini').getByRole('checkbox').isChecked(),false,'configuration alone must not auto-select a tool');
 await page.evaluate(()=>{window.operationsFixture.skills.gemini.detection_error='模拟：应用目录无法读取';});
 await aiSetup.getByRole('button',{name:'重新检查',exact:true}).click();
 await toolRow('gemini').getByText('工具检测未完成',{exact:true}).waitFor();
 await toolRow('gemini').getByRole('button',{name:'Gemini CLI 安装详情',exact:true}).click();
 await toolRow('gemini').getByRole('alert').getByText('工具检测未完成：模拟：应用目录无法读取',{exact:true}).waitFor();
 await page.screenshot({path:path.join(output,'ai-setup-tool-detection-error.png')});
 await toolRow('gemini').getByRole('button',{name:'Gemini CLI 安装详情',exact:true}).click();
 await aiSetup.getByRole('button',{name:'其他支持的工具（24）',exact:true}).click();
 await page.evaluate(()=>{delete window.operationsFixture.skills.doubao;delete window.operationsFixture.skills.gemini;});
 await aiSetup.getByRole('button',{name:'重新检查',exact:true}).click();
 await aiSetup.getByText('本机已检测到（2）',{exact:true}).waitFor();
 const diagnosticsToggle=aiSetup.getByRole('button',{name:'组件与诊断',exact:true});
 const diagnosticsBody=aiSetup.locator('#ai-setup-diagnostics');
 assert.equal(await diagnosticsToggle.getAttribute('aria-expanded'),'false');
 assert.equal(await diagnosticsBody.isVisible(),false);
 await page.screenshot({path:path.join(output,'ai-setup-initial.png')});
 await diagnosticsToggle.focus();await page.keyboard.press('Enter');
 assert.equal(await diagnosticsBody.isVisible(),true);
 await aiSetup.getByText('手动配置（高级）',{exact:true}).click();
 await aiSetup.getByRole('button',{name:'复制 PATH 命令（zsh / bash）',exact:true}).click();
 assert.equal(await page.evaluate(()=>window.operationsFixture.clipboard),`export PATH='/isolated/bin':"$PATH"`);
 await aiSetup.getByRole('button',{name:'复制 PATH 命令（fish）',exact:true}).click();
 assert.equal(await page.evaluate(()=>window.operationsFixture.clipboard),`fish_add_path -- '/isolated/bin'`);
 await page.evaluate(()=>window.operationsFixture.cliPath="/isolated/user's tools/wingsh");
 await aiSetup.getByRole('button',{name:'重新检查',exact:true}).click();
 await aiSetup.getByRole('button',{name:'复制 PATH 命令（zsh / bash）',exact:true}).click();
 const quotedCommand=await page.evaluate(()=>window.operationsFixture.clipboard);
 const resolvedPath=require('node:child_process').execFileSync('/bin/sh',['-c',quotedCommand+'; printf %s "$PATH"'],{env:{PATH:'/usr/bin'},encoding:'utf8'});
 assert.equal(resolvedPath,"/isolated/user's tools:/usr/bin");
 await page.evaluate(()=>window.operationsFixture.cliPath='C:\\Users\\tester\\WingSH\\bin\\wingsh.exe');
 await aiSetup.getByRole('button',{name:'重新检查',exact:true}).click();
 await aiSetup.getByRole('button',{name:'复制 PATH 命令（PowerShell）',exact:true}).click();
 assert.equal(await page.evaluate(()=>window.operationsFixture.clipboard),"$env:Path = 'C:\\Users\\tester\\WingSH\\bin' + ';' + $env:Path");
 const universalInstallStart=await page.evaluate(()=>window.operationsFixture.calls.length);
 await universalCard.getByRole('button',{name:'安装到全局共享目录',exact:true}).click();
 await universalCard.getByRole('status').getByText('已安装',{exact:true}).waitFor();
 await universalCard.getByText('大多数支持 Skill 的 AI 工具可读取此目录，部分工具需要安装到专属目录。',{exact:true}).waitFor();
 await universalCard.getByRole('button',{name:'复制验证指令给 AI',exact:true}).click();
 const globalVerification=await page.evaluate(()=>window.operationsFixture.clipboard);
 assert.ok(globalVerification.includes('全局共享 Skill 目录里是否有 WingSH'));
 assert.ok(globalVerification.includes('当前会话能否将其作为 Skill 加载'));
 assert.ok(!globalVerification.includes('/isolated/.agents/skills/wingsh/SKILL.md'));
 assert.ok(globalVerification.includes('status`'));
 assert.deepEqual(await page.evaluate(n=>window.operationsFixture.calls.slice(n).filter(c=>['InstallCLI','InstallSkill'].includes(c.method)).map(c=>[c.method,...c.args]),universalInstallStart),[['InstallCLI'],['InstallSkill','universal']]);
 await diagnosticsToggle.click();
 await toolRow('codex').getByRole('status').getByText('已安装',{exact:true}).waitFor();
 await toolRow('codex').getByText('全局',{exact:true}).waitFor();
 assert.equal(await toolRow('codex').getByRole('checkbox').count(),0);
 await toolRow('claude').getByRole('status').getByText('未安装',{exact:true}).waitFor();
 await universalCard.getByRole('button',{name:'卸载全局 WingSH Skill',exact:true}).click();
 const globalDialog=page.getByRole('dialog',{name:'卸载 WingSH Skill',exact:true});
 await globalDialog.getByText('卸载这份全局 Skill 后，使用它的工具将不再从这里加载。各工具专属目录中的 Skill 会保留。',{exact:true}).waitFor();
 await globalDialog.getByRole('button',{name:'确认卸载',exact:true}).click();
 await globalDialog.waitFor({state:'hidden'});
 await universalCard.getByRole('status').getByText('未安装',{exact:true}).waitFor();
 await toolRow('codex').getByRole('checkbox').check();
 assert.equal(await aiSetup.locator('.ai-shared-note').count(),0);
 await page.evaluate(()=>{const f=window.operationsFixture;f.cliSource='common_install';f.cliPath='/isolated/bin/wingsh';f.skillFailTarget='claude';});
 await aiSetup.getByRole('button',{name:'重新检查',exact:true}).click();
 const batchStart=await page.evaluate(()=>window.operationsFixture.calls.length);
 await aiSetup.getByRole('button',{name:'安装到所选工具（2）',exact:true}).click();
 await toolRow('codex').getByRole('status').getByText('已安装',{exact:true}).waitFor();
 await toolRow('claude').getByRole('alert').filter({hasText:'模拟操作说明安装失败'}).waitFor();
 assert.equal(await toolRow('codex').getByRole('checkbox').count(),0,'installed tool should not keep a pending checkbox');
 assert.equal(await aiSetup.getByRole('button',{name:'安装到所选工具（1）',exact:true}).count(),0,'a single failed tool should have only its inline retry');
 await toolRow('claude').getByText('重试',{exact:true}).waitFor();
 assert.deepEqual(await page.evaluate(n=>window.operationsFixture.calls.slice(n).filter(c=>['InstallCLI','InstallSkill'].includes(c.method)).map(c=>[c.method,...c.args]),batchStart),[['InstallCLI'],['InstallSkill','claude'],['InstallSkill','codex']]);
 await page.screenshot({path:path.join(output,'ai-setup-partial-failure.png')});
 await page.evaluate(()=>window.operationsFixture.skillFailTarget='');
 const retryStart=await page.evaluate(()=>window.operationsFixture.calls.length);
 await toolRow('claude').getByRole('button',{name:'安装或更新 Claude Code Skill',exact:true}).click();
 await toolRow('claude').getByRole('status').getByText('已安装',{exact:true}).waitFor();
 await aiSetup.getByRole('status').filter({hasText:'已检测工具均已安装'}).waitFor();
 assert.equal(await aiSetup.getByRole('button',{name:'已检测工具均已安装',exact:true}).count(),0);
 assert.deepEqual(await page.evaluate(n=>window.operationsFixture.calls.slice(n).filter(c=>['InstallCLI','InstallSkill'].includes(c.method)).map(c=>[c.method,...c.args]),retryStart),[['InstallSkill','claude']]);
 // A tool-specific installation has its own status, regardless of detection.
 await page.evaluate(()=>window.operationsFixture.skills.minimax={current:true,status:'installed',modified:false});
 await aiSetup.getByRole('button',{name:'重新检查',exact:true}).click();
 await otherToolsToggle.click();
 await toolRow('minimax').getByRole('status').getByText('已安装',{exact:true}).waitFor();
 await otherToolsToggle.click();
 await page.evaluate(()=>{delete window.operationsFixture.skills.minimax;});
 await aiSetup.getByRole('button',{name:'重新检查',exact:true}).click();
 // PATH success uses wingsh, not a mandatory absolute path, and first test is visible directly.
 await aiSetup.getByRole('button',{name:'复制给 AI 的测试指令',exact:true}).click();
 assert.ok((await page.evaluate(()=>window.operationsFixture.clipboard)).includes('`wingsh status`'));
 assert.ok(!(await page.evaluate(()=>window.operationsFixture.clipboard)).includes('help'));
 await page.screenshot({path:path.join(output,'ai-setup-ready.png')});
 // Unknown shell environments retain a quoted full-path fallback.
 await page.evaluate(()=>window.operationsFixture.cliSource='common_install');
 await aiSetup.getByRole('button',{name:'重新检查',exact:true}).click();
 await aiSetup.getByRole('button',{name:'复制给 AI 的测试指令',exact:true}).click();
 assert.ok((await page.evaluate(()=>window.operationsFixture.clipboard)).includes("'/isolated/bin/wingsh' status"));
 // PATH failures remain visible across checks until independently verified.
 await page.evaluate(()=>window.operationsFixture.pathSetupFail=true);
 await aiSetup.getByRole('region',{name:'命令行工具',exact:true}).getByRole('button',{name:'自动配置 PATH',exact:true}).click();
 const pathError=aiSetup.getByRole('alert').filter({hasText:'测试：Shell 配置不可写'}).first();
 await pathError.waitFor();
 await aiSetup.getByRole('button',{name:'重新检查',exact:true}).click();await pathError.waitFor();
 await page.evaluate(()=>{const f=window.operationsFixture;f.pathSetupFail=false;f.cliSource='shell';});
 const repairStart=await page.evaluate(()=>window.operationsFixture.calls.length);
 await aiSetup.getByRole('button',{name:'重新检查',exact:true}).click();
 await pathError.waitFor({state:'hidden'});
 assert.equal(await page.evaluate(n=>window.operationsFixture.calls.slice(n).filter(c=>['InstallCLI','InstallSkill'].includes(c.method)).length,repairStart),0);
 await page.evaluate(()=>window.operationsFixture.diagnosticsFail=true);
 await aiSetup.getByRole('button',{name:'重新检查',exact:true}).click();
 await aiSetup.getByRole('alert').filter({hasText:'模拟诊断失败'}).waitFor();
 assert.equal(await diagnosticsBody.isVisible(),false);
 await page.evaluate(()=>window.operationsFixture.diagnosticsFail=false);
 await aiSetup.getByRole('button',{name:'重新检查',exact:true}).click();
 // A user-modified Skill requires a real preview; stale previews are rejected.
 await page.evaluate(()=>window.operationsFixture.skills.claude={current:false,status:'update',modified:true});
 await aiSetup.getByRole('button',{name:'重新检查',exact:true}).click();
 await toolRow('claude').getByRole('status').getByText('有更新 · 需确认',{exact:true}).waitFor();
 assert.equal(await toolRow('claude').getByRole('checkbox').isDisabled(),true,'modified Skill must not be batch selectable');
 await toolRow('claude').getByRole('button',{name:'安装或更新 Claude Code Skill',exact:true}).click();
 let skillDialog=page.getByRole('dialog',{name:'更新 WingSH Skill',exact:true});
 await skillDialog.getByText('user instructions',{exact:true}).waitFor();
 await page.evaluate(()=>window.operationsFixture.skillChanged=true);
 await skillDialog.getByRole('button',{name:'确认更新',exact:true}).click();
 await skillDialog.getByRole('alert').filter({hasText:'文件已变化'}).waitFor();
 assert.equal(await skillDialog.getByRole('button',{name:'确认更新',exact:true}).isDisabled(),true);
 await page.evaluate(()=>window.operationsFixture.skillChanged=false);
 await skillDialog.getByRole('button',{name:'重新读取',exact:true}).click();
 await skillDialog.getByRole('button',{name:'确认更新',exact:true}).click();
 await skillDialog.waitFor({state:'hidden'});
 await toolRow('claude').getByRole('status').getByText('已安装',{exact:true}).waitFor();
 // A private uninstall retains global availability, then global uninstall retains other private copies.
 await universalCard.getByRole('button',{name:'安装到全局共享目录',exact:true}).click();
 await universalCard.getByRole('status').getByText('已安装',{exact:true}).waitFor();
 await toolRow('codex').getByText('专属',{exact:true}).waitFor();
 const removalsBefore=await page.evaluate(()=>window.operationsFixture.calls.filter(c=>c.method==='RemoveSkill').length);
 await toolRow('codex').getByRole('button',{name:'Codex 安装详情',exact:true}).click();
 await toolRow('codex').getByText('/isolated/codex/skills/wingsh/SKILL.md',{exact:true}).waitFor();
 await toolRow('codex').getByRole('button',{name:'卸载 Codex 的 WingSH Skill',exact:true}).click();
 skillDialog=page.getByRole('dialog',{name:'卸载 WingSH Skill',exact:true});
 await skillDialog.getByText('/isolated/codex/skills/wingsh/SKILL.md',{exact:true}).waitFor();
 await skillDialog.getByRole('button',{name:'取消',exact:true}).click();
 assert.equal(await page.evaluate(()=>window.operationsFixture.calls.filter(c=>c.method==='RemoveSkill').length),removalsBefore);
 await toolRow('codex').getByRole('button',{name:'卸载 Codex 的 WingSH Skill',exact:true}).click();
 await skillDialog.getByRole('button',{name:'确认卸载',exact:true}).click();
 await skillDialog.waitFor({state:'hidden'});
 await toolRow('codex').getByRole('status').getByText('已安装',{exact:true}).waitFor();
 await toolRow('codex').getByText('全局',{exact:true}).waitFor();
 await page.screenshot({path:path.join(output,'ai-setup-global-installed.png')});
 // All readers of an outdated shared file must address the same physical target.
 await toolRow('codex').getByRole('button',{name:'复制完整 Skill 给 AI 安装',exact:true}).click();
 assert.equal(await page.evaluate(()=>window.operationsFixture.calls.filter(c=>c.method==='SkillSetupPrompt').at(-1).args[0]),'universal');
 await page.evaluate(()=>window.operationsFixture.skills.universal={current:false,status:'update',modified:false});
 await aiSetup.getByRole('button',{name:'重新检查',exact:true}).click();
 await toolRow('codex').getByRole('status').getByText('有更新',{exact:true}).waitFor();
 await toolRow('codex').getByRole('checkbox').check();
 await otherToolsToggle.click();
 await toolRow('gemini').getByRole('checkbox').check();
 const sharedStart=await page.evaluate(()=>window.operationsFixture.calls.length);
 await aiSetup.getByRole('button',{name:'安装到所选工具（2）',exact:true}).click();
 await toolRow('gemini').getByRole('status').getByText('已安装',{exact:true}).waitFor();
 await toolRow('codex').getByRole('status').getByText('已安装',{exact:true}).waitFor();
 assert.deepEqual(await page.evaluate(n=>window.operationsFixture.calls.slice(n).filter(c=>c.method==='InstallSkill').map(c=>c.args),sharedStart),[['universal']]);
 await otherToolsToggle.click();
 await universalCard.getByRole('button',{name:'卸载全局 WingSH Skill',exact:true}).click();
 await globalDialog.getByRole('button',{name:'确认卸载',exact:true}).click();
 await globalDialog.waitFor({state:'hidden'});
 await toolRow('codex').getByRole('status').getByText('未安装',{exact:true}).waitFor();
 await universalCard.getByRole('status').getByText('未安装',{exact:true}).waitFor();
 await toolRow('claude').getByRole('status').getByText('已安装',{exact:true}).waitFor();
 // Busy work survives leaving and returning; checkboxes prevent duplicate writes.
 await toolRow('codex').getByRole('checkbox').check();
 await otherToolsToggle.click();
 await page.evaluate(()=>{const f=window.operationsFixture;f.installHold=true;f.installRelease=null;});
 await toolRow('gemini').getByRole('button',{name:'安装或更新 Gemini CLI Skill',exact:true}).click();
 await page.waitForFunction(()=>Boolean(window.operationsFixture.installRelease));
 assert.equal(await toolRow('codex').getByRole('checkbox').isDisabled(),true);
 await page.getByRole('button',{name:'主机库',exact:true}).click();
 await page.getByRole('button',{name:'AI 接入',exact:true}).click();
 assert.equal(await toolRow('codex').getByRole('checkbox').isChecked(),true);
 await page.evaluate(()=>{const f=window.operationsFixture;f.installHold=false;f.installRelease();});
 await otherToolsToggle.click();
 await toolRow('gemini').getByRole('status').getByText('已安装',{exact:true}).waitFor();
 // Validate icons, dark theme and a compact window without horizontal overflow.
 assert.ok(await aiSetup.locator('.ai-tool-icon img').evaluateAll(images=>images.length===27&&images.every(img=>img.complete&&img.naturalWidth>0)));
 await otherToolsToggle.click();
 await page.emulateMedia({colorScheme:'dark'});
 await page.locator('html[data-theme=dark]').waitFor();
 await page.screenshot({path:path.join(output,'ai-setup-dark.png')});
 await page.setViewportSize({width:860,height:760});await settleLayout(page);
 await page.screenshot({path:path.join(output,'ai-setup-compact.png')});
 assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'AI setup overflows');
 await page.setViewportSize({width:1280,height:900});
 await page.emulateMedia({colorScheme:'light'});
 await page.locator('html[data-theme=light]').waitFor();
 await page.getByRole('button',{name:/^设置/}).first().click();
 dialog=page.getByRole('dialog',{name:'设置',exact:true});
 assert.equal(await dialog.getByRole('button',{name:'AI 接入与 CLI',exact:true}).count(),0,'settings retained duplicate AI setup');
 const sizeControl=dialog.getByRole('group',{name:'交互终端字号',exact:true});
 const currentSize=Number(await sizeControl.locator('output').innerText());
 await sizeControl.getByRole('button',{name:'增大字号'}).click();
 assert.equal(Number(await sizeControl.locator('output').innerText()),currentSize+1);
 await sizeControl.getByRole('button',{name:'减小字号'}).click();
 assert.equal(Number(await sizeControl.locator('output').innerText()),currentSize);
 await dialog.screenshot({path:path.join(output,'settings-general.png'),animations:'disabled'});
 await dialog.getByRole('button',{name:'快捷键',exact:true}).click();
 await dialog.getByText('打开设置',{exact:true}).waitFor();
 await dialog.getByRole('button',{name:'日志保留',exact:true}).click();
 const days=dialog.getByLabel('保留天数',{exact:true});
 await days.fill('14');
 await dialog.getByRole('button',{name:'关于',exact:true}).click();
 await dialog.getByRole('button',{name:'继续编辑'}).click();
 assert.equal(await days.inputValue(),'14');
 await days.fill('30');
 await dialog.getByRole('button',{name:'关于',exact:true}).click();
 await dialog.getByText(/检查时已是最新版本/).waitFor();
 assert.equal(await dialog.getByRole('button',{name:'更新日志',exact:true}).getAttribute('title'),'https://github.com/fixture/wingsh/releases');
 assert.equal(await page.evaluate(()=>operationsFixture.calls.filter(x=>x.method==='CheckForUpdate').length),1);
 await page.evaluate(()=>{
   operationsFixture.release={version:'1.1.0',notes:'改进连接稳定性。<b>纯文本</b>',ready:'',packages:[{name:'WingSH-1.1.0-macos-arm64.dmg',size:1048576}]};
   operationsFixture.damaged=true;
 });
 const updateButton=name=>dialog.getByRole('button',{name,exact:true});
 await updateButton('检查更新').click();
 await dialog.getByText('改进连接稳定性。<b>纯文本</b>',{exact:true}).waitFor();
 await page.locator('.rail-foot .rail-dot').waitFor();
 await updateButton('跳过此版本').click();
 await page.locator('.rail-foot .rail-dot').waitFor({state:'hidden'});
 await updateButton('检查更新').click();
 await updateButton('恢复提醒').click();
 await updateButton('稍后提醒').click();
 await dialog.getByText('明天再提醒').waitFor();
 await updateButton('下载更新').click();
 await dialog.locator('progress[value="524288"]').waitFor();
 await dialog.getByText('50%',{exact:true}).waitFor();
 await page.evaluate(()=>operationsFixture.downloadDone());
 await dialog.getByText(/签名或文件校验失败/).waitFor();
 assert.equal(await updateButton('安装更新').count(),0);
 await page.evaluate(()=>{operationsFixture.damaged=false});
 await updateButton('下载更新').click();
 await dialog.locator('progress[value="524288"]').waitFor();
 await page.evaluate(()=>operationsFixture.downloadDone());
 await updateButton('安装更新').click();
 assert.equal(await page.evaluate(()=>operationsFixture.calls.some(x=>x.method==='InstallUpdate')),false);
 assert.equal(await updateButton('检查更新').count(),0);
 assert.ok(await updateButton('取消').evaluate(el=>el===document.activeElement));
 await page.keyboard.press('Enter');
 assert.ok(await updateButton('安装更新').evaluate(el=>el===document.activeElement));
 await updateButton('安装更新').click();
 assert.equal(await page.evaluate(()=>operationsFixture.calls.some(x=>x.method==='InstallUpdate')),false);
 await dialog.screenshot({path:path.join(output,'updates.png')});
 await dialog.getByText(/在当前位置安装更新/).waitFor();
 assert.equal(await updateButton('退出并打开安装包').count(),0);
 await updateButton('立即更新并重启').click();
 await dialog.getByText(/请先关闭活动终端/).waitFor();
 assert.equal(await page.evaluate(()=>operationsFixture.progress),null);
 await updateButton('跳过此版本').click();
 await dialog.getByRole('button',{name:'导入与导出',exact:true}).click();
 await dialog.getByRole('radio',{name:/SSH 配置文件/}).check();
 const previewCalls=()=>page.evaluate(()=>operationsFixture.calls.filter(c=>c.method==='SSHImportPreview').map(c=>c.args[0]));
 const configPath=dialog.locator('#ssh-import-path');
 const chooseConfig=dialog.getByRole('button',{name:'选择文件…',exact:true});
 const gitHost=dialog.getByLabel('work-git · 待导入');
 const importHost=dialog.getByLabel('import-test · 待导入');
 assert.deepEqual(await previewCalls(),[],'opening settings must not read SSH config');
 await dialog.getByRole('button',{name:'读取并预览',exact:true}).click();
 await dialog.getByText('/isolated/config:1：已跳过越界 Include ~/.orbstack/ssh/config；请核对其余主机的目标与认证设置', {exact:true}).waitFor();
 assert.deepEqual(await previewCalls(),['']);
 assert.equal(await gitHost.count(),0);
 await dialog.getByRole('button',{name:'显示 Git 服务 (1)'}).click();
 await dialog.getByText('addkeystoagent、usekeychain 未导入，使用 WingSH 自身的凭据管理、固定身份与禁用转发策略',{exact:true}).waitFor();
 await gitHost.check();
 await chooseConfig.click();
 assert.equal(await gitHost.isChecked(),true,'picker cancellation discarded preview');
 assert.deepEqual(await previewCalls(),['']);
 await configPath.fill('/isolated/manual');
 assert.equal(await gitHost.count(),0);
 assert.deepEqual(await previewCalls(),[''],'typing must not read a config');
 await page.evaluate(()=>operationsFixture.chosenConfig='/isolated/my config');
 await chooseConfig.click();
 await importHost.waitFor();
 assert.deepEqual(await page.evaluate(()=>operationsFixture.calls.filter(c=>c.method==='PickSSHFile').at(-1).args),['config','/isolated/manual']);
 assert.equal(await configPath.inputValue(),'/isolated/my config');
 assert.deepEqual(await previewCalls(),['','/isolated/my config']);
 assert.equal(await gitHost.count(),0);
 assert.equal(await dialog.getByLabel('blocked · 不可导入').isDisabled(),true);
 await dialog.getByText('proxycommand 不执行或导入',{exact:true}).waitFor();
 await dialog.getByRole('button',{name:'全选可用 (2)'}).click();
 await dialog.getByRole('button',{name:'显示 Git 服务 (3)'}).click();
 assert.equal(await gitHost.isChecked(),false,'select all included hidden Git services');
 await gitHost.check();
 await dialog.getByRole('button',{name:'收起 Git 服务 (3)'}).click();
 await dialog.getByLabel('github.com · 待导入').uncheck();
 assert.equal(await importHost.isChecked(),true);
 assert.ok(await dialog.locator('.ssh-import').evaluate(el=>el.scrollHeight<=el.clientHeight+1),'SSH preview must keep its action visible');
 await page.screenshot({path:path.join(output,'ssh-import-preview.png')});
 await page.keyboard.press('Escape');
 const settingsFooter=dialog.locator('.sys-pane-foot');
 await settingsFooter.getByRole('button',{name:'放弃并关闭',exact:true}).waitFor();
 await page.keyboard.press('Escape');
 assert.equal(await dialog.count(),1,'repeated Escape discarded import selection');
 await settingsFooter.waitFor({state:'hidden'});
 assert.equal(await importHost.isChecked(),true);
 await dialog.getByRole('button',{name:'通用',exact:true}).click();
 await settingsFooter.getByRole('button',{name:'放弃并切换',exact:true}).waitFor();
 await dialog.getByRole('button',{name:'继续编辑',exact:true}).click();
 assert.equal(await importHost.isChecked(),true,'settings tab switch discarded SSH import draft');
 await page.evaluate(()=>window.operationsFixture.importHold=true);
 await dialog.getByRole('button',{name:'导入 / 同步所选 1 台主机',exact:true}).click();
 await page.waitForFunction(()=>Boolean(window.operationsFixture.importRelease));
 assert.deepEqual(await page.evaluate(()=>operationsFixture.calls.find(c=>c.method==='SSHImportApply').args),['/isolated/my config','d',['import-test']]);
 await page.keyboard.press('Escape');assert.equal(await dialog.count(),1);
 await page.evaluate(()=>window.operationsFixture.importRelease());
 await dialog.getByText('已保存 1 台主机',{exact:true}).waitFor();
 await dialog.getByText('首次连接仍需核验指纹。',{exact:true}).waitFor();
 await dialog.getByRole('status').getByText('import-test',{exact:true}).waitFor();
 assert.equal(await configPath.count(),0);
 await page.screenshot({path:path.join(output,'ssh-import.png')});
 await dialog.getByRole('button',{name:'关闭窗口',exact:true}).click();
 // Agent discovery leaves the input usable and surfaces partial discovery errors.
 await page.getByRole('button',{name:'主机库',exact:true}).click();
 await library.getByRole('button',{name:'添加主机',exact:true}).first().click();
 dialog=page.getByRole('dialog',{name:'添加主机',exact:true});
 await dialog.locator('select[name="auth_method"]').selectOption('agent');
 await dialog.getByRole('button',{name:'发现本机 Agent',exact:true}).click();
 await dialog.getByText('不可访问的 Agent：permission denied',{exact:true}).waitFor();
 const inputWidth=await dialog.locator('input[name="agent_socket"]').evaluate(e=>e.getBoundingClientRect().width);
 assert.ok(inputWidth>=250,`Agent input squeezed to ${inputWidth}px`);
 const agentOverflow=await dialog.locator('.agent-discovery').evaluate(e=>e.scrollWidth>e.clientWidth);
 assert.equal(agentOverflow,false);
 await dialog.getByRole('button',{name:'Secretive',exact:true}).click();
 assert.equal(await dialog.locator('input[name="agent_socket"]').inputValue(),'/fixture/secretive.sock');
 await page.screenshot({path:path.join(output,'agent-discovery-light.png')});
 await dialog.getByRole('button',{name:'关闭窗口',exact:true}).click();
 await dialog.getByRole('button',{name:'放弃更改',exact:true}).click();
 await dialog.waitFor({state:'hidden'});
 // Risk explanations appear in the task stream, alongside highlighted lines.
 await library.getByRole('button',{name:'巡检主机 A 更多操作',exact:true}).click();
 await page.locator('.popover-menu').getByRole('button',{name:'AI 任务',exact:true}).click();
 const stream=page.locator('[aria-label="任务与回放"]:not([hidden])');
 await stream.locator('.feed-item').filter({hasText:'巡检 disk'}).first().click();
 await stream.getByLabel('脚本风险提示').getByText('第 1 行，第 1 列 · 测试风险说明：涉及文件变更',{exact:true}).waitFor();
 await page.screenshot({path:path.join(output,'task-risk-light.png')});
 // Agentless file approvals show concurrency boundaries in both review surfaces.
 await page.evaluate(()=>{
   const f=window.operationsFixture;
   const job=f.jobs.find(j=>j.job_id==='file2');
   Object.assign(job,{mode:'exec',updated_at:'2026-11-28T08:00:00Z'});
   f.emit();
 });
 await stream.locator('.feed-item').filter({hasText:'文件修改 B'}).click();
 await stream.getByText(/写入前会校验原文件是否被修改，并自动留存本地加密备份（需远端已安装 Python 3）/).waitFor();
 await stream.getByRole('button',{name:'查看变更',exact:true}).waitFor();
 // Deployment uploads expose live progress without configuration backup actions.
 await page.evaluate(()=>{
   const f=window.operationsFixture;
   f.jobs.push({job_id:'upload-progress',host_id:'h1',connection_id:'c1',caller:'codex',name:'部署包上传',state:'preparing',mode:'exec',execution_digest:'upload-digest',idempotency_key:'upload-progress',created_at:'2026-12-07T08:00:00Z',updated_at:'2026-12-07T08:00:00Z',remote_exit_code:null,cancel_delivered:false,
     file_apply:{upload_id:'upload-fixture',change_id:'upload-fixture',path:'/tmp/application.jar',mode:384,size:33554432,binary:true,after_sha256:'b'.repeat(64)},
     file_evidence:{change_id:'upload-fixture',state:'not_applied',phase:'uploading',transferred_bytes:16777216,total_bytes:33554432,speed_bps:1048576}});
   f.emit();
 });
 await stream.locator('.feed-item').filter({hasText:'部署包上传'}).click();
 const uploadProgress=stream.getByRole('status',{name:'上传进度',exact:true});
 await uploadProgress.getByText('上传中',{exact:true}).waitFor();
 await uploadProgress.getByRole('progressbar').waitFor();
 assert.equal(await uploadProgress.getByRole('progressbar').getAttribute('value'),'16777216');
 await stream.locator('.job-result').getByText('/tmp/application.jar',{exact:true}).waitFor();
 await stream.locator('.job-result').getByText('32.0 MiB',{exact:true}).waitFor();
 assert.equal(await stream.getByRole('button',{name:'查看变更',exact:true}).count(),0);
 assert.equal(await stream.locator('.output-script-strip').count(),0);
 assert.equal(await stream.getByRole('button',{name:'备份与回滚',exact:true}).count(),0);
 await page.screenshot({path:path.join(output,'deployment-upload-progress.png')});
 await stream.getByRole('tab',{name:'脚本',exact:true}).click();
 await stream.getByText('文件上传',{exact:true}).waitFor();
 assert.equal(await stream.getByText(/保存前自动校验文件改动并留存本地加密备份/).count(),0);
 await page.evaluate(()=>{const f=window.operationsFixture,j=f.jobs.find(j=>j.job_id==='upload-progress');j.state='failed';j.updated_at='2026-12-07T08:01:00Z';j.error={code:'UPLOAD_STALLED',message:'上传连续 120 秒无进度，已停止；请查看文件提交状态'};f.emit();});
 await uploadProgress.getByText('上传已停止',{exact:true}).waitFor();
 await uploadProgress.getByText('目标文件未提交',{exact:true}).waitFor();
 assert.equal(await uploadProgress.getByRole('progressbar').count(),0);
 assert.equal(await stream.getByRole('button',{name:'查看变更',exact:true}).count(),0);
 // Text edits retain the diff action in both the result header and output strip.
 await page.evaluate(()=>{
   const f=window.operationsFixture,original=f.jobs.find(j=>j.job_id==='file2');
   f.jobs.push({...original,job_id:'text-diff-regression',name:'文本变更回归',state:'succeeded',file_apply:{...original.file_apply,change_id:'text-diff-regression'}});
   f.emit();
 });
 await stream.locator('.feed-item').filter({hasText:'文本变更回归'}).click();
 const textStrip=stream.locator('.output-script-strip');
 await textStrip.getByText('修改 /tmp/other',{exact:true}).waitFor();
 await textStrip.getByRole('button',{name:'查看变更',exact:true}).click();
 await stream.getByLabel('文件 Diff 审阅',{exact:true}).waitFor();
 await stream.locator('.feed-item').filter({hasText:'文件修改 B'}).click();
 // File approvals remain readable in the dark theme.
 await page.getByRole('button',{name:/^设置/}).first().click();
 dialog=page.getByRole('dialog',{name:'设置',exact:true});
 await dialog.getByRole('button',{name:'外观',exact:true}).click();
 await dialog.getByRole('radio',{name:'深色',exact:true}).check();
 await dialog.getByRole('button',{name:'关闭窗口',exact:true}).click();
 await page.getByRole('button',{name:/^AI 待审批/}).click();
 await dock.getByLabel('文件 Diff 审阅').waitFor();
 await dock.getByText(/写入前会校验原文件是否被修改，并自动留存本地加密备份/).waitFor();
 await dock.getByRole('button',{name:'执行说明',exact:true}).click();
 const execInfoPop=page.locator('.popover-menu');
 await execInfoPop.waitFor();
 const execInfoText=await execInfoPop.innerText();
 assert.ok(execInfoText.includes('远端状态未知'));
 assert.ok(!execInfoText.includes('断线超过'));
 await page.keyboard.press('Escape');
 await execInfoPop.waitFor({state:'detached'});
 assert.equal(await dock.getByText('环境变量（默认遮盖）',{exact:true}).count(),0);
 await page.screenshot({path:path.join(output,'file-review-dark.png')});
 await dock.getByRole('button',{name:'收起审批面板',exact:true}).click();
 await page.getByRole('button',{name:'AI 接入',exact:true}).click();
 await aiSetup.getByRole('region',{name:'命令行工具',exact:true}).getByRole('button',{name:'更新 CLI',exact:true}).waitFor();
 await settleLayout(page);
 await page.screenshot({path:path.join(output,'ai-setup-dark.png')});
 await page.getByRole('button',{name:'主机库',exact:true}).click();
 await page.evaluate(()=>{const f=window.operationsFixture;f.hosts[1].jump_host_id='h3';f.emit()});
 await library.locator('.lib-col-jump').filter({hasText:'项目外主机'}).waitFor();
 await page.screenshot({path:path.join(output,'host-library-wide.png')});
 await page.setViewportSize({width:860,height:760});
 await library.getByRole('button',{name:'巡检主机 A 更多操作',exact:true}).click();
 await page.screenshot({path:path.join(output,'host-library-narrow.png')});
 await page.keyboard.press('Escape');
 assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'horizontal overflow');
 await page.setViewportSize({width:720,height:760});
 await library.getByText('经 项目外主机',{exact:true}).waitFor();
 const hostTable=library.getByRole('region',{name:'主机列表'});
 assert.ok(await hostTable.evaluate(el=>el.scrollWidth<=el.clientWidth),'compact host table overflow');
 assert.equal(await hostTable.locator('.lib-row.selected .sdot').count(),1);
 await hostTable.screenshot({path:path.join(output,'host-library-compact.png')});
 // Double click restores either a closed panel or an already-open inspector.
 await page.setViewportSize({width:1280,height:900});
 await page.evaluate(()=>{
 const f=window.operationsFixture;
 f.terminals=[{id:'t1',number:1,host_id:'h1',connection_id:'c1',state:'ready',input_owner:'human',control_mode:'human',write_epoch:1,ai_authorized:false,ai_read_paused:false,read_allowed:true,created_by_ai:false,created_at:'2026-11-29T01:00:00Z'}];f.emit();});
 const inspector=page.getByRole('complementary',{name:'主机与会话检查器'});
 if(await inspector.isVisible())await inspector.getByRole('button',{name:'关闭检查器',exact:true}).click();
 const row=library.locator('.lib-row').filter({hasText:'巡检主机 A'});
 await row.getByText('巡检主机 A',{exact:true}).dblclick();
 await page.locator('.host-session-wrap:not([hidden])').waitFor();
 assert.equal(await inspector.isVisible(),false,'double click forced inspector open');
 await page.getByRole('button',{name:'主机库',exact:true}).click();
 await row.getByText('巡检主机 A',{exact:true}).click();
 assert.equal(await inspector.isVisible(),false);
 await library.getByRole('button',{name:'巡检主机 A 更多操作',exact:true}).click();
 await page.locator('.popover-menu').getByRole('button',{name:'连接与授权',exact:true}).click();
 await inspector.waitFor();
 await row.getByText('巡检主机 A',{exact:true}).dblclick();
 assert.equal(await inspector.isVisible(),true,'double click closed a previously open inspector');
 // Ending terminals with a dirty safe-edit draft protects the draft before any TerminalClose RPC.
 await page.locator('.host-session-wrap:not([hidden])').getByRole('tab',{name:'文件',exact:true}).click();
 await filesView.getByText('config',{exact:true}).waitFor();
 await filesView.getByRole('button',{name:'安全编辑 config',exact:true}).click();
 await safeEdit.waitFor();
 await safeEdit.getByLabel('安全编辑文件内容',{exact:true}).fill('protect while terminating\n');
 await safeEdit.getByRole('button',{name:'关闭',exact:true}).click();
 await safeEdit.getByRole('button',{name:'放弃草稿并关闭',exact:true}).click();
 await safeEdit.waitFor({state:'detached'});
 await page.getByRole('button',{name:'关闭会话 巡检主机 A',exact:true}).click();
 await page.getByRole('button',{name:'关闭并结束终端',exact:true}).click();
 await page.getByRole('button',{name:'关闭会话 巡检主机 A',exact:true}).waitFor({state:'detached'});
 assert.equal(await page.evaluate(()=>window.operationsFixture.calls.filter(c=>c.method==='TerminalClose').length),1);
 // A failed file job reads its exact current path without resubmitting the failed write.
 await page.evaluate(()=>{const f=window.operationsFixture;Object.assign(f.jobs[0],{state:'failed',error:{code:'FILE_CONFLICT',message:'测试：原文件已变化'}});f.emit();});
 await page.getByRole('button',{name:'任务与回放',exact:true}).click();
 const failedHistory=page.locator('[aria-label="任务与回放"]:not([hidden])');
 await failedHistory.getByRole('combobox',{name:'项目范围',exact:true}).selectOption('');
 await failedHistory.locator('.feed-item').filter({hasText:'文件修改 A'}).click();
 await failedHistory.getByRole('button',{name:'读取当前文件',exact:true}).waitFor();
 const writesBeforeCheck=await page.evaluate(()=>window.operationsFixture.calls.filter(c=>c.method==='FileCreate').length);
 await failedHistory.getByRole('button',{name:'读取当前文件',exact:true}).click();
 await safeEdit.getByLabel('安全编辑文件内容',{exact:true}).waitFor();
 assert.equal(await page.evaluate(()=>window.operationsFixture.calls.filter(c=>c.method==='FileRead').at(-1).args[0].path),'/tmp/config');
 assert.equal(await page.evaluate(()=>window.operationsFixture.calls.filter(c=>c.method==='FileCreate').length),writesBeforeCheck);
 await safeEdit.getByRole('button',{name:'关闭',exact:true}).click();
 await page.getByRole('button',{name:'主机库',exact:true}).click();
 // Empty host libraries keep host actions; AI setup has its own navigation entry.
 await page.route('**/tests/fixtures/privacy-runtime.ts*',r=>r.fulfill({contentType:'application/javascript',body:runtime.replace("const spec=", "hosts.length=0;const spec=")}));
 await page.reload();
 await page.getByText('开始使用 WingSH',{exact:true}).waitFor();
 assert.equal(await page.locator('.lib-ai-status').count(),0);
 assert.equal(await page.getByText(/把下载包里的/).count(),0);
 await page.screenshot({path:path.join(output,'host-library-empty.png')});
 await page.emulateMedia({colorScheme:'light'});
 await page.addInitScript(()=>{
  Object.defineProperty(navigator,'platform',{configurable:true,value:'Win32'});
  if(!sessionStorage.getItem('windows-theme-init')) {
   sessionStorage.setItem('windows-theme-init','1');
   localStorage.setItem('wingsh.themeMode','dark');
   localStorage.setItem('wingsh.themeId','tokyo-night');
  }
 });
 await page.reload();
 const expectTheme=dark=>page.waitForFunction(dark=>window.operationsFixture?.darkTitleBar===dark &&
  document.documentElement.dataset.theme===(dark?'dark':'light'),dark);
 await expectTheme(true);
 await page.getByRole('button',{name:/^设置/}).first().click();
 dialog=page.getByRole('dialog',{name:'设置',exact:true});
 await dialog.getByRole('button',{name:'外观',exact:true}).click();
 const themes=dialog.getByRole('radiogroup',{name:'显示模式'});
 const palettes=dialog.getByRole('radiogroup',{name:'主题配色'});
 assert.equal(await palettes.getByRole('radio').count(),4);
 assert.ok(await palettes.getByRole('radio',{name:'远山青黛'}).isChecked());
 await dialog.screenshot({path:path.join(output,'appearance-dark.png'),animations:'disabled'});
 await themes.getByRole('radio',{name:'浅色',exact:true}).check();
 await expectTheme(false);
 await dialog.screenshot({path:path.join(output,'appearance-light.png'),animations:'disabled'});
 await page.emulateMedia({colorScheme:'dark'});
 await themes.getByRole('radio',{name:'跟随系统',exact:true}).check();
 await expectTheme(true);
 await palettes.getByRole('radio',{name:'紫藤月影',exact:true}).check();
 await dialog.getByText('紫藤月影 · 月岩与藤紫',{exact:true}).waitFor();
 await page.emulateMedia({colorScheme:'light'});
 await expectTheme(false);
 assert.ok(await palettes.getByRole('radio',{name:'紫藤月影',exact:true}).isChecked());
 await dialog.getByText('紫藤月影 · 珍珠与木槿',{exact:true}).waitFor();
 assert.equal(await page.evaluate(()=>localStorage.getItem('wingsh.themeId')),'wisteria-moon');
 await dialog.screenshot({path:path.join(output,'appearance-wisteria-light.png'),animations:'disabled'});
 await themes.getByRole('radio',{name:'深色',exact:true}).check();
 await expectTheme(true);
 assert.ok(await palettes.getByRole('radio',{name:'紫藤月影',exact:true}).isChecked());
 await dialog.screenshot({path:path.join(output,'appearance-wisteria-moon.png'),animations:'disabled'});
 const seen=new Set();
 for (const mode of ['深色','浅色']) {
  await themes.getByRole('radio',{name:mode,exact:true}).check();
  for (const radio of await palettes.getByRole('radio').all()) {
   await radio.check();
   const id=await radio.getAttribute('value');
   await page.waitForFunction(id=>{
    const root=document.documentElement;
    const [bg,fg]=window.operationsFixture.titleColors;
    return root.dataset.themeId===id && localStorage.getItem('wingsh.themeId')===id &&
     bg===root.style.getPropertyValue('--bg-tabwell') && fg===root.style.getPropertyValue('--ink');
   },id);
   const preview=await dialog.locator('.appearance-panel').evaluate(panel=>{
    const styles=getComputedStyle(document.documentElement);
    const option=panel.querySelector('.settings-option:has(:checked) .theme-swatch');
    const terminal=panel.querySelector('.preview-terminal');
    const rgb=name=>{
     const hex=styles.getPropertyValue('--'+name).trim();
     return 'rgb('+hex.slice(1).match(/../g).map(pair=>parseInt(pair,16)).join(', ')+')';
    };
    return {
     terminal:getComputedStyle(terminal).backgroundColor,
     swatch:[...option.children].map(node=>getComputedStyle(node).backgroundColor),
     expected:['bg-tabwell','bg-primary','highlight'].map(rgb),
     preview:[getComputedStyle(terminal.querySelector('b')).color,getComputedStyle(terminal.querySelector('em')).color],
     sample:['preview-prompt','preview-path'].map(rgb),
    };
   });
   assert.deepEqual(preview.swatch,preview.expected,id+' swatch');
   assert.deepEqual(preview.preview,preview.sample,id+' terminal preview');
   seen.add(preview.terminal);
  }
 }
 assert.equal(seen.size,8);
 await page.setViewportSize({width:520,height:750});
 await palettes.getByRole('radio',{name:'冰川蓝'}).check();
 await page.keyboard.press('ArrowRight');
 assert.ok(await palettes.getByRole('radio',{name:'松林暮色'}).isChecked());
 assert.ok(await dialog.locator('.appearance-panel').evaluate(el=>el.scrollWidth<=el.clientWidth));
 await dialog.screenshot({path:path.join(output,'appearance-narrow.png'),animations:'disabled'});
 await page.setViewportSize({width:1280,height:900});
 await page.reload();
 await expectTheme(false);
 await page.locator('html[data-theme-id=pine-dusk]').waitFor();
 await page.getByRole('button',{name:/^设置/}).first().click();
 console.log('PASS: '+seen.size+' theme combinations, Windows caption and text, system changes, keyboard selection and saved palette');
 await dialog.getByRole('button',{name:'卸载 WingSH',exact:true}).waitFor();
 await dialog.getByText('打开 Windows 卸载向导并移除程序文件与快捷方式；主机、凭据、配置和 Skill 会保留。',{exact:true}).waitFor();
 await dialog.getByRole('button',{name:'卸载 WingSH',exact:true}).click();
 assert.equal(await page.evaluate(()=>window.operationsFixture.calls.filter(c=>c.method==='RequestUninstall').length),1);
 await page.evaluate(()=>{window.operationsFixture.uninstallFail=true;});
 await dialog.getByRole('button',{name:'卸载 WingSH',exact:true}).click();
 await dialog.getByRole('alert').getByText('卸载程序未找到',{exact:true}).waitFor();
 assert.deepEqual(errors,[]);console.log('PASS: compact host library and inspector, retained file draft, desktop save without self-approval, transport retry idempotency, confirmed success and failed draft recovery, session close guard (button/middle click/shortcut/terminal termination), rollback confirmation/cancel, PATH discovery and command copying, double-click panel preservation, onboarding, CLI/Skill install busy/error/recovery, SSH import navigation guard, Windows uninstall entry and error state, AI approval, export and narrow layouts');
} catch(err){if(page){fs.writeFileSync(path.join(output,'failure.txt'),await page.locator('body').innerText());await page.screenshot({path:path.join(output,'failure.png')});}throw err;}finally{if(browser)await browser.close();server.kill();fs.writeFileSync(path.join(output,'server.log'),log);}})().catch(e=>{console.error(e);process.exitCode=1});
