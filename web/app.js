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
};

let currentTestId = null;
let ws = null;
let timeSeries = [];
let lastResult = null;
let rpsChart, latChart;

function addHeaderRow(k='', v=''){
  const row = document.createElement('div');
  row.className='header-row';
  row.innerHTML = `<input placeholder="Header name" value="${escapeHtml(k)}"><input placeholder="Header value" value="${escapeHtml(v)}"><button type="button" class="mini">✕</button>`;
  row.querySelector('button').onclick = () => row.remove();
  els.headers.appendChild(row);
}
function escapeHtml(s){ return s.replace(/"/g,'&quot;'); }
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
  const cfg = {
    url: els.url.value.trim(),
    method: els.method.value,
    headers: collectHeaders(),
    body: els.body.value,
    workers: parseInt(els.workers.value,10),
    durationSeconds: parseInt(els.duration.value,10),
    requestsPerSecond: parseInt(els.rps.value,10),
    rampUpSeconds: parseInt(els.rampUp.value,10),
    timeoutSeconds: parseInt(els.timeout.value,10),
  };
  if(!cfg.url){ alert('URL is required'); return; }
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

$('footerInfo').textContent = new Date().toLocaleString();
