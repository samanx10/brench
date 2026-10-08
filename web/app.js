// Vanilla JS dashboard
const $ = id => document.getElementById(id);
const els = {
  url: $('url'), method: $('method'), body: $('body'),
  workers: $('workers'), duration: $('duration'), rps: $('rps'), rampUp: $('rampUp'), timeout: $('timeout'),
  headers: $('headers'), addHeader: $('addHeader'),
  start: $('startBtn'), stop: $('stopBtn'), reset: $('resetBtn'),
  statusLine: $('statusLine'), exportJson: $('exportJson'), exportCsv: $('exportCsv'),
  mRps: $('mRps'), mTotal: $('mTotal'), mSuccess: $('mSuccess'), mAvg: $('mAvg'), mP95: $('mP95'), mP99: $('mP99'), mErrors: $('mErrors'), mWorkers: $('mWorkers'),
  tblStatus: $('tblStatus').querySelector('tbody'),
  tblErrors: $('tblErrors').querySelector('tbody'),
  report: $('report'), reportPre: $('reportPre'),
  cRps: $('cRps'), cLat: $('cLat'),
  assertP95: $('assertP95'), assertP99: $('assertP99'), assertAvg: $('assertAvg'), assertErr: $('assertErr'),
  enableScenario: $('enableScenario'), steps: $('steps'), addStep: $('addStep'),
  profileName: $('profileName'), profileSelect: $('profileSelect'), saveProfileBtn: $('saveProfileBtn'), loadProfileBtn: $('loadProfileBtn'), shareLinkBtn: $('shareLinkBtn'),
  darkToggle: $('darkToggle'), importCurlBtn: $('importCurlBtn'), curlModal: $('curlModal'), curlInput: $('curlInput'), curlParse: $('curlParse'), curlClose: $('curlClose'),
  diffA: $('diffA'), diffB: $('diffB'), diffBtn: $('diffBtn'), diffResult: $('diffResult'),
  toast: $('toast'),
};

let currentTestId = null;
let ws = null;
let timeSeries = [];
let lastResult = null;
let rpsChart, latChart;

function addHeaderRow(k='', v=''){
  const row = document.createElement('div');
  row.className='header-row';
  const n1=document.createElement('input'); n1.placeholder='Header name'; n1.value=k;
  const n2=document.createElement('input'); n2.placeholder='Header value'; n2.value=v;
  const btn=document.createElement('button'); btn.type='button'; btn.className='mini'; btn.textContent='✕';
  btn.onclick=()=> row.remove();
  row.appendChild(n1); row.appendChild(n2); row.appendChild(btn);
  els.headers.appendChild(row);
}
function escapeHtml(s){ return String(s).replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;').replace(/"/g,'&quot;').replace(/'/g,'&#39;'); }
function collectHeaders(){
  const h={};
  [...els.headers.querySelectorAll('.header-row')].forEach(r=>{
    const ins=r.querySelectorAll('input');
    const k=ins[0].value.trim(), v=ins[1].value.trim();
    if(k) h[k]=v;
  });
  return h;
}
function setControls(running){
  els.start.disabled = running;
  els.stop.disabled = !running;
  ['url','method','body','workers','duration','rps','rampUp','timeout'].forEach(id=>$(id).disabled=running);
  [...document.querySelectorAll('.header-row input'), $('addHeader')].forEach(e=>e.disabled=running);
}

els.addHeader.onclick = ()=>addHeaderRow();
addHeaderRow('Content-Type','application/json');

function toast(msg, ok=true){
  els.toast.textContent=msg;
  els.toast.style.background= ok ? '#111827' : '#dc2626';
  els.toast.style.display='block';
  setTimeout(()=> els.toast.style.display='none', 3000);
}

// Scenario builder
function addStep(data={}){
  const div=document.createElement('div'); div.className='step';
  div.innerHTML=`
    <div class="stepHead"><strong>Step</strong><button type="button" class="mini">✕</button></div>
    <label>URL <input class="sUrl" placeholder="https://api.example.com/users" value="${escapeHtml(data.url||'')}"></label>
    <div class="grid2"><label>Method <select class="sMethod"><option>GET</option><option>POST</option><option>PUT</option><option>PATCH</option><option>DELETE</option><option>HEAD</option><option>OPTIONS</option></select></label><label>Weight <input class="sWeight" type="number" min="1" value="${data.weight||1}"></label></div>
    <label>Body <textarea class="sBody" rows="2" placeholder='{"id":"{{.RandInt}}"}'>${escapeHtml(data.body||'')}</textarea></label>
    <label>Extractor (jq-like .id) <input class="sExt" placeholder=".id" value="${escapeHtml(data.extractor||'')}"></label>
  `;
  div.querySelector('.sMethod').value=data.method||'GET';
  div.querySelector('button').onclick=()=> div.remove();
  els.steps.appendChild(div);
}
function collectScenario(){
  if(!els.enableScenario.checked) return null;
  const steps=[];
  [...els.steps.querySelectorAll('.step')].forEach(el=>{
    const url=el.querySelector('.sUrl').value.trim();
    if(!url) return;
    steps.push({
      method: el.querySelector('.sMethod').value,
      url,
      weight: parseInt(el.querySelector('.sWeight').value,10)||1,
      body: el.querySelector('.sBody').value,
      extractor: el.querySelector('.sExt').value.trim(),
    });
  });
  if(!steps.length) return null;
  return {steps};
}
els.addStep.onclick=()=> addStep();

// Dark mode
try{
  if(localStorage.getItem('theme')==='dark') document.documentElement.classList.add('dark');
  els.darkToggle.textContent = document.documentElement.classList.contains('dark') ? '☀️' : '🌙';
}catch{}
els.darkToggle.onclick=()=>{
  document.documentElement.classList.toggle('dark');
  const isDark=document.documentElement.classList.contains('dark');
  try{ localStorage.setItem('theme', isDark?'dark':'light'); }catch{}
  els.darkToggle.textContent=isDark?'☀️':'🌙';
};

// Curl import
els.importCurlBtn.onclick=()=> els.curlModal.style.display='flex';
els.curlClose.onclick=()=> els.curlModal.style.display='none';
els.curlParse.onclick=()=>{
  const txt=els.curlInput.value.trim();
  if(!txt) return;
  try{ parseCurl(txt); toast('curl imported'); els.curlModal.style.display='none'; }catch(e){ toast('parse failed: '+e.message,false); }
};
function parseCurl(cmd){
  // naive parser: extract -X, -H, -d, url
  let url='', method='GET', headers={}, body='';
  const reUrl=/(https?:\/\/[^\s'"]+)/; const mUrl=cmd.match(reUrl); if(mUrl) url=mUrl[1];
  const reMethod=/-X\s+(\w+)/i; const mM=cmd.match(reMethod); if(mM) method=mM[1].toUpperCase();
  const reH=/-H\s+['"]?([^'"]+:\s*[^'"]+)['"]?/g; let mh; while(mh=reH.exec(cmd)) { const parts=mh[1].split(':'); const k=parts[0].trim(), v=parts.slice(1).join(':').trim(); if(k) headers[k]=v; }
  const reD=/-d\s+['"]([^'"]*)['"]/; const mD=cmd.match(reD); if(mD) body=mD[1]; else { const reData=/(--data(?:-raw)?)\s+['"]([^'"]*)['"]/; const m2=cmd.match(reData); if(m2) body=m2[2]; }
  if(url) els.url.value=url;
  if(method) els.method.value=method;
  if(body) els.body.value=body;
  for(const [k,v] of Object.entries(headers)){ addHeaderRow(k,v); }
  if(!method || method==='GET'){ if(body) els.method.value='POST'; }
}

// Profiles
function collectConfig(){
  const cfg={
    url: els.url.value.trim(),
    method: els.method.value,
    headers: collectHeaders(),
    body: els.body.value,
    workers: parseInt(els.workers.value,10)||10,
    durationSeconds: parseInt(els.duration.value,10)||10,
    requestsPerSecond: parseInt(els.rps.value,10)||0,
    rampUpSeconds: parseInt(els.rampUp.value,10)||0,
    timeoutSeconds: parseInt(els.timeout.value,10)||10,
    assertions: null,
    scenario: collectScenario(),
  };
  const a={};
  const p95=parseFloat(els.assertP95.value); if(!isNaN(p95)&&els.assertP95.value!=='') a.maxP95Ms=p95;
  const p99=parseFloat(els.assertP99.value); if(!isNaN(p99)&&els.assertP99.value!=='') a.maxP99Ms=p99;
  const avg=parseFloat(els.assertAvg.value); if(!isNaN(avg)&&els.assertAvg.value!=='') a.maxAvgMs=avg;
  const err=parseFloat(els.assertErr.value); if(!isNaN(err)&&els.assertErr.value!=='') a.maxErrorRate=err;
  if(Object.keys(a).length) cfg.assertions=a;
  return cfg;
}
function applyConfig(cfg){
  if(!cfg) return;
  if(cfg.url) els.url.value=cfg.url;
  if(cfg.method) els.method.value=cfg.method;
  if(cfg.headers){ els.headers.innerHTML=''; for(const [k,v] of Object.entries(cfg.headers)) addHeaderRow(k,v); }
  if(cfg.body!==undefined) els.body.value=cfg.body;
  if(cfg.workers) els.workers.value=cfg.workers;
  if(cfg.durationSeconds) els.duration.value=cfg.durationSeconds;
  if(cfg.requestsPerSecond!==undefined) els.rps.value=cfg.requestsPerSecond;
  if(cfg.rampUpSeconds!==undefined) els.rampUp.value=cfg.rampUpSeconds;
  if(cfg.timeoutSeconds) els.timeout.value=cfg.timeoutSeconds;
  if(cfg.assertions){
    els.assertP95.value=cfg.assertions.maxP95Ms||'';
    els.assertP99.value=cfg.assertions.maxP99Ms||'';
    els.assertAvg.value=cfg.assertions.maxAvgMs||'';
    els.assertErr.value=cfg.assertions.maxErrorRate||'';
  }
  if(cfg.scenario && cfg.scenario.steps){
    els.enableScenario.checked=true;
    els.steps.innerHTML='';
    cfg.scenario.steps.forEach(s=> addStep(s));
  }
}
async function refreshProfiles(){
  // localStorage + server
  let local=[]; try{ local=JSON.parse(localStorage.getItem('profiles')||'[]'); }catch{}
  try{
    const res=await fetch('/api/profiles'); if(res.ok){ const data=await res.json(); const server=data.profiles||[]; // merge
      const map={}; [...local, ...server].forEach(p=> map[p.name]=p);
      local=Object.values(map);
    }
  }catch{}
  els.profileSelect.innerHTML='<option value="">-- saved profiles --</option>';
  local.forEach(p=>{ const opt=document.createElement('option'); opt.value=p.name; opt.textContent=p.name; els.profileSelect.appendChild(opt); });
}
els.saveProfileBtn.onclick=async()=>{
  const name=els.profileName.value.trim(); if(!name) return toast('name required',false);
  const cfg=collectConfig();
  // local
  let arr=[]; try{ arr=JSON.parse(localStorage.getItem('profiles')||'[]'); }catch{}
  arr=arr.filter(p=>p.name!==name); arr.push({name, config:cfg});
  try{ localStorage.setItem('profiles', JSON.stringify(arr)); }catch{}
  // server
  try{ await fetch('/api/profiles',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({name, config:cfg})}); }catch{}
  toast('profile saved: '+name);
  refreshProfiles();
};
els.loadProfileBtn.onclick=()=>{
  const name=els.profileSelect.value; if(!name) return;
  let arr=[]; try{ arr=JSON.parse(localStorage.getItem('profiles')||'[]'); }catch{}
  let p=arr.find(x=>x.name===name);
  // try server fallback handled in refresh, but load directly
  if(p) applyConfig(p.config);
  else toast('not found',false);
};
els.shareLinkBtn.onclick=()=>{
  const cfg=collectConfig();
  const b64=btoa(unescape(encodeURIComponent(JSON.stringify(cfg))));
  const url=location.origin+location.pathname+'?config='+b64;
  navigator.clipboard.writeText(url).then(()=> toast('share link copied'), ()=> toast(url));
};
// load from ?config
try{
  const params=new URLSearchParams(location.search);
  if(params.has('config')){
    const b64=params.get('config');
    const json=decodeURIComponent(escape(atob(b64)));
    applyConfig(JSON.parse(json));
    toast('loaded shared config');
  }
}catch{}
refreshProfiles();

// Canvas helpers - lightweight line charts without deps
function createChart(canvas){
  const ctx=canvas.getContext('2d');
  const dpr = window.devicePixelRatio||1;
  function resize(){
    const rect=canvas.getBoundingClientRect();
    canvas.width=rect.width*dpr;
    canvas.height=rect.height*dpr;
    ctx.setTransform(dpr,0,0,dpr,0,0);
  }
  resize();
  window.addEventListener('resize', resize);
  return {
    draw(series, opts={}){
      resize();
      const W=canvas.getBoundingClientRect().width, H=canvas.getBoundingClientRect().height;
      ctx.clearRect(0,0,W,H);
      // grid
      ctx.strokeStyle='#e5e7eb'; ctx.lineWidth=1;
      for(let i=0;i<4;i++){ const y=(H-20)*(i/3)+10; ctx.beginPath(); ctx.moveTo(40,y); ctx.lineTo(W-10,y); ctx.stroke(); }
      if(!series.length || series.every(s=>!s.data.length)) return;
      const allPoints = series.flatMap(s=>s.data);
      const maxY = Math.max(1, ...allPoints, opts.maxY||0);
      const minY = 0;
      const left=40, right=W-10, top=10, bottom=H-20;
      const plotW = right-left, plotH = bottom-top;
      series.forEach(s=>{
        ctx.strokeStyle=s.color; ctx.lineWidth=2; ctx.beginPath();
        s.data.forEach((v,i)=>{
          const x = left + (i/(Math.max(1, s.data.length-1))) * plotW;
          const y = bottom - ((v-minY)/(maxY-minY))*plotH;
          if(i===0) ctx.moveTo(x,y); else ctx.lineTo(x,y);
        });
        ctx.stroke();
      });
      // legend
      ctx.fillStyle='#6b7280'; ctx.font='11px system-ui';
      series.forEach((s,i)=>{ ctx.fillStyle=s.color; ctx.fillRect(left+i*90, H-10, 10,3); ctx.fillStyle='#111'; ctx.fillText(s.label, left+i*90+14, H-6); });
      // Y label
      ctx.fillStyle='#6b7280'; ctx.fillText(String(Math.round(maxY)), 4, 14);
    }
  };
}
rpsChart = createChart(els.cRps);
latChart = createChart(els.cLat);

function updateCards(s){
  $('mRps').textContent = s.requestsPerSecond.toFixed(1);
  $('mTotal').textContent = s.totalRequests.toLocaleString();
  const rate = s.totalRequests? (s.successfulRequests/s.totalRequests*100).toFixed(2)+'%':'0%';
  $('mSuccess').textContent = rate;
  $('mAvg').textContent = s.avgLatencyMs.toFixed(1)+' ms';
  $('mP95').textContent = s.p95LatencyMs.toFixed(1)+' ms';
  $('mP99').textContent = s.p99LatencyMs.toFixed(1)+' ms';
  $('mErrors').textContent = s.failedRequests.toLocaleString();
  $('mWorkers').textContent = s.activeWorkers;
}

function updateTables(s){
  // status codes
  const total = s.totalRequests||1;
  const sc = s.statusCodes||{};
  const rows = Object.entries(sc).sort((a,b)=>b[1]-a[1]).map(([code,count])=>{
    const pct = ((count/total)*100).toFixed(1)+'%';
    return `<tr><td>${code}</td><td>${count}</td><td>${pct}</td></tr>`;
  }).join('') || `<tr><td colspan="3" class="muted">No data</td></tr>`;
  els.tblStatus.innerHTML = rows;
  const errs = s.errors||{};
  const erows = Object.entries(errs).sort((a,b)=>b[1]-a[1]).map(([k,c])=>`<tr><td>${k}</td><td>${c}</td></tr>`).join('') || `<tr><td colspan="2" class="muted">No errors</td></tr>`;
  els.tblErrors.innerHTML = erows;
}

function drawCharts(){
  const rpsData = timeSeries.map(p=>p.requestsPerSecond);
  rpsChart.draw([{label:'RPS', color:'#111827', data:rpsData}]);
  latChart.draw([
    {label:'avg', color:'#059669', data: timeSeries.map(p=>p.avgLatencyMs)},
    {label:'p95', color:'#d97706', data: timeSeries.map(p=>p.p95LatencyMs)},
    {label:'p99', color:'#dc2626', data: timeSeries.map(p=>p.p99LatencyMs)},
  ]);
}

els.start.onclick = async ()=>{
  const cfg = collectConfig();
  // fallback for simple mode: if scenario not enabled, ensure url present
  if(!cfg.scenario && !cfg.url){ toast('URL is required',false); return; }
  if(cfg.scenario && cfg.scenario.steps.length===0){ toast('Scenario needs at least one step',false); return; }
  setControls(true);
  $('statusLine').textContent='Starting...';
  timeSeries=[]; lastResult=null; $('report').style.display='none';
  els.exportJson.disabled=true; els.exportCsv.disabled=true;
  try{
    const res = await fetch('/api/tests',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(cfg)});
    const data = await res.json();
    if(!res.ok){ throw new Error(data.error||'failed'); }
    currentTestId = data.id;
    $('statusLine').textContent = 'Running — '+currentTestId;
    connectWS(currentTestId);
  }catch(e){
    $('statusLine').textContent='Failed: '+e.message;
    setControls(false);
  }
};

els.stop.onclick = async ()=>{
  if(!currentTestId) return;
  await fetch(`/api/tests/${currentTestId}/stop`,{method:'POST'});
  $('statusLine').textContent='Stopping...';
};

els.reset.onclick = ()=>{
  if(ws) try{ws.close()}catch{}
  currentTestId=null; timeSeries=[]; lastResult=null;
  ['mRps','mTotal','mSuccess','mAvg','mP95','mP99','mErrors','mWorkers'].forEach(id=>$(id).textContent='0');
  els.tblStatus.innerHTML='<tr><td colspan="3" class="muted">No data yet</td></tr>';
  els.tblErrors.innerHTML='<tr><td colspan="2" class="muted">No errors</td></tr>';
  $('report').style.display='none';
  $('statusLine').textContent='Idle';
  setControls(false);
  drawCharts();
};

function connectWS(id){
  const proto = location.protocol==='https:'?'wss:':'ws:';
  ws = new WebSocket(`${proto}//${location.host}/ws/tests/${id}`);
  ws.onmessage = (ev)=>{
    const msg = JSON.parse(ev.data);
    if(msg.type==='final' && msg.result){
      lastResult = msg.result;
      els.exportJson.disabled=false; els.exportCsv.disabled=false;
      showReport(lastResult);
      $('statusLine').textContent='Completed';
      setControls(false);
      try{ws.close()}catch{}
      return;
    }
    // snapshot
    if(msg.testId){
      timeSeries.push(msg);
      if(timeSeries.length>600) timeSeries.shift();
      updateCards(msg);
      updateTables(msg);
      drawCharts();
      $('statusLine').textContent = `Running — ${msg.elapsedSeconds.toFixed(1)}s • ${msg.totalRequests} req • ${msg.requestsPerSecond.toFixed(1)} rps`;
      if(msg.status==='completed'||msg.status==='cancelled'||msg.status==='failed'){
        // will get final shortly
      }
    }
  };
  ws.onclose = ()=>{
    // if not completed, poll final
    if(currentTestId && !lastResult){
      fetch(`/api/tests/${currentTestId}/results`).then(r=>r.json()).then(res=>{
        if(res.test){
          lastResult=res;
          els.exportJson.disabled=false; els.exportCsv.disabled=false;
          showReport(res);
          $('statusLine').textContent = res.test.status;
          setControls(false);
        }
      }).catch(()=>{});
    }
  };
  ws.onerror = ()=>{ $('statusLine').textContent='WebSocket error'; };
}

function showReport(res){
  $('report').style.display='block';
  const m=res.metrics||res.Metrics||{};
  const lat=res.latency||{};
  const lines=[
    `Target: ${res.test.config.url}`,
    `Method: ${res.test.config.method}`,
    `Duration: ${res.durationSec.toFixed(1)}s`,
    `Total Requests: ${res.metrics.totalRequests}`,
    `Successful: ${res.metrics.successfulRequests}`,
    `Failed: ${res.metrics.failedRequests}`,
    `Success Rate: ${res.successRate.toFixed(2)}%`,
    `Throughput: ${res.throughput.toFixed(1)} req/sec`,
    ``,
    `Latency:`,
    `  Min     ${lat.min!=undefined?lat.min.toFixed(1):m.minLatencyMs?.toFixed(1)} ms`,
    `  Average ${(lat.avg||m.avgLatencyMs||0).toFixed(1)} ms`,
    `  P50     ${(lat.p50||m.p50LatencyMs||0).toFixed(1)} ms`,
    `  P90     ${(lat.p90||m.p90LatencyMs||0).toFixed(1)} ms`,
    `  P95     ${(lat.p95||m.p95LatencyMs||0).toFixed(1)} ms`,
    `  P99     ${(lat.p99||m.p99LatencyMs||0).toFixed(1)} ms`,
    `  Max     ${(lat.max||m.maxLatencyMs||0).toFixed(1)} ms`,
    ``,
    `Status Codes: ${JSON.stringify(res.statusCodes)}`,
    `Errors: ${JSON.stringify(res.errors)}`,
  ];
  if(res.assertions){
    lines.push(``,`Assertions: ${res.assertions.passed?'✅ PASSED':'❌ FAILED'}`);
    (res.assertions.failures||[]).forEach(f=> lines.push(`  - ${f}`));
  }
  $('reportPre').textContent = lines.join('\n');
}

// export
$('exportJson').onclick = ()=>{
  if(!lastResult) return;
  const blob=new Blob([JSON.stringify(lastResult,null,2)],{type:'application/json'});
  const a=document.createElement('a'); a.href=URL.createObjectURL(blob); a.download=`benchmark-${currentTestId}.json`; a.click();
};
$('exportCsv').onclick = ()=>{
  if(!lastResult||!lastResult.timeSeries) return;
  const header='timestamp,elapsedSeconds,totalRequests,rps,avgLatency,p50,p95,p99,errors\n';
  const rows=lastResult.timeSeries.map(s=>`${s.timestamp},${s.elapsedSeconds},${s.totalRequests},${s.requestsPerSecond},${s.avgLatencyMs},${s.p50LatencyMs},${s.p95LatencyMs},${s.p99LatencyMs},${s.failedRequests}`).join('\n');
  const blob=new Blob([header+rows],{type:'text/csv'});
  const a=document.createElement('a'); a.href=URL.createObjectURL(blob); a.download=`benchmark-${currentTestId}.csv`; a.click();
};

// History sidebar
let historyOffset = 0;
const historyLimit = 20;
async function fetchHistory(){
  try{
    const res = await fetch(`/api/tests?limit=${historyLimit}&offset=${historyOffset}`);
    const data = await res.json();
    renderHistory(data.tests||[], data.total||0);
    const total = data.total||0;
    if(total===0){ $('historyInfo').textContent='0 / 0'; }
    else { $('historyInfo').textContent = `${historyOffset+1}-${Math.min(historyOffset+historyLimit, total)} / ${total}`; }
  }catch(e){ $('historyList').innerHTML = `<div class="muted">failed to load: ${escapeHtml(e.message)}</div>`; }
}
function renderHistory(tests, total){
  const list = $('historyList');
  if(!tests.length){ list.innerHTML='<div class="muted" style="font-size:12px">No runs yet</div>'; return; }
  list.innerHTML='';
  tests.forEach(t=>{
    const cfg = t.test.config || t.config || {};
    const when = t.test.createdAt ? new Date(t.test.createdAt).toLocaleString() : '';
    const status = t.test.status || t.status || '';
    const rps = (t.throughput||t.metrics?.requestsPerSecond||0).toFixed(1);
    const id = t.test.id || t.testId || t.id;
    const div=document.createElement('div'); div.className='histItem'; div.dataset.id=id;
    const top=document.createElement('div'); top.className='hTop';
    const left=document.createElement('span'); left.textContent=`${cfg.method||'GET'} ${cfg.url||''}`;
    const right=document.createElement('span'); right.textContent=status; right.style.color=status==='completed'?'#059669':status==='failed'?'#dc2626':'#6b7280';
    top.appendChild(left); top.appendChild(right);
    const meta1=document.createElement('div'); meta1.className='hMeta'; meta1.textContent=`${when} • ${rps} rps • ${(t.successRate||0).toFixed(1)}% ok • ${(t.latency?.p95||t.metrics?.p95LatencyMs||0).toFixed(1)}ms p95`;
    const meta2=document.createElement('div'); meta2.className='hMeta'; meta2.textContent=`ID: ${id}`;
    const actions=document.createElement('div'); actions.className='hActions';
    const b1=document.createElement('button'); b1.className='mini'; b1.textContent='Load'; b1.onclick=()=> loadHistory(id);
    const a1=document.createElement('a'); a1.className='mini'; a1.href=`/api/tests/${encodeURIComponent(id)}/report.html`; a1.target='_blank'; a1.textContent='Report'; a1.style.cssText='text-decoration:none;border:1px solid #e5e7eb;border-radius:6px;padding:4px 6px;background:#fff';
    const b2=document.createElement('button'); b2.className='mini'; b2.textContent='Delete'; b2.style.color='#dc2626'; b2.onclick=()=> deleteHistory(id);
    actions.appendChild(b1); actions.appendChild(a1); actions.appendChild(b2);
    div.appendChild(top); div.appendChild(meta1); div.appendChild(meta2); div.appendChild(actions);
    list.appendChild(div);
  });
}
window.loadHistory = async (id)=>{
  try{
    const res = await fetch(`/api/tests/${encodeURIComponent(id)}/results`);
    if(!res.ok) throw new Error('not found');
    const data = await res.json();
    lastResult = data;
    currentTestId = id;
    timeSeries = (data.timeSeries || []).map(s=> ({...s, timestamp: s.timestamp}));
    // update charts/cards from result
    if(data.metrics){
      updateCards({...data.metrics, activeWorkers:0});
      updateTables(data.metrics);
      drawCharts();
    }
    showReport(data);
    $('statusLine').textContent = `Loaded ${id} — ${data.test.status}`;
    els.exportJson.disabled=false; els.exportCsv.disabled=false;
    document.querySelectorAll('.histItem').forEach(el=> el.classList.toggle('active', el.dataset.id===id));
  }catch(e){ alert('load failed: '+e.message); }
};
window.deleteHistory = async (id)=>{
  if(!confirm('Delete run '+id+'?')) return;
  await fetch(`/api/tests/${encodeURIComponent(id)}`,{method:'DELETE'});
  fetchHistory();
};
$('refreshHistory').onclick = fetchHistory;
$('prevPage').onclick = ()=>{ historyOffset=Math.max(0,historyOffset-historyLimit); fetchHistory(); };
$('nextPage').onclick = ()=>{ historyOffset+=historyLimit; fetchHistory(); };
// auto-refresh history after test completes and on load
fetchHistory();
let _historyRefreshTimer=null;
function scheduleHistoryRefresh(){ clearTimeout(_historyRefreshTimer); _historyRefreshTimer=setTimeout(fetchHistory, 900); }
const _origConnectWS = connectWS;
connectWS = function(id){
  _origConnectWS(id);
  // ws is set inside _origConnectWS; hook close + final message
  if(ws){
    ws.addEventListener('close', scheduleHistoryRefresh);
    const origOnMsg = ws.onmessage;
    ws.onmessage = (ev)=>{
      if(origOnMsg) origOnMsg(ev);
      try{ const m=JSON.parse(ev.data); if(m.type==='final') scheduleHistoryRefresh(); }catch{}
    };
  }
};
// also refresh periodically (30s, less chatty)
setInterval(fetchHistory, 30000);

// Diff: populate selects and compare
function refreshDiffOptions(tests){
  const opts = tests.map(t=> {
    const id=t.test.id||t.testId||t.id;
    const when=t.test.createdAt? new Date(t.test.createdAt).toLocaleTimeString():'';
    return {id, label: `${id.slice(0,6)} ${when} ${t.test.status} ${(t.throughput||0).toFixed(0)}rps`};
  });
  // keep current selection
  const curA=els.diffA.value, curB=els.diffB.value;
  els.diffA.innerHTML='<option value="">Pick A</option>';
  els.diffB.innerHTML='<option value="">Pick B</option>';
  opts.forEach(o=>{
    const oa=document.createElement('option'); oa.value=o.id; oa.textContent=o.label; els.diffA.appendChild(oa);
    const ob=document.createElement('option'); ob.value=o.id; ob.textContent=o.label; els.diffB.appendChild(ob);
  });
  if(curA) els.diffA.value=curA;
  if(curB) els.diffB.value=curB;
}
const _origRenderHistory = renderHistory;
renderHistory = function(tests,total){
  _origRenderHistory(tests,total);
  refreshDiffOptions(tests);
};
els.diffBtn.onclick = async()=>{
  const a=els.diffA.value, b=els.diffB.value;
  if(!a||!b) return toast('pick two runs',false);
  if(a===b) return toast('pick different runs',false);
  try{
    const [ra,rb]=await Promise.all([fetch(`/api/tests/${encodeURIComponent(a)}/results`).then(r=>r.json()), fetch(`/api/tests/${encodeURIComponent(b)}/results`).then(r=>r.json())]);
    const dRps = (ra.throughput - rb.throughput).toFixed(1);
    const dP95 = (ra.latency.p95 - rb.latency.p95).toFixed(1);
    const dErr = ((ra.successRate||0) - (rb.successRate||0)).toFixed(2);
    els.diffResult.innerHTML=`<table style="width:100%;font-size:12px"><tr><th></th><th>A (${a.slice(0,6)})</th><th>B (${b.slice(0,6)})</th><th>Δ</th></tr>
      <tr><td>RPS</td><td>${ra.throughput.toFixed(1)}</td><td>${rb.throughput.toFixed(1)}</td><td>${dRps}</td></tr>
      <tr><td>p95 ms</td><td>${ra.latency.p95.toFixed(1)}</td><td>${rb.latency.p95.toFixed(1)}</td><td>${dP95}</td></tr>
      <tr><td>Success%</td><td>${(ra.successRate||0).toFixed(1)}%</td><td>${(rb.successRate||0).toFixed(1)}%</td><td>${dErr}%</td></tr></table>`;
    // overlay charts
    const aSeries = (ra.timeSeries||[]).map(s=>s.requestsPerSecond);
    const bSeries = (rb.timeSeries||[]).map(s=>s.requestsPerSecond);
    rpsChart.draw([{label:'A '+a.slice(0,4), color:'#111827', data:aSeries},{label:'B '+b.slice(0,4), color:'#059669', data:bSeries}]);
  }catch(e){ toast('diff failed: '+e.message,false); }
};

$('footerInfo').textContent = new Date().toLocaleString();
