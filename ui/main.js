(() => {
'use strict';
const $ = id => document.getElementById(id);
const key = document.querySelector('meta[name="bridge"]').content;
document.querySelector('meta[name="bridge"]').remove();
const bridge = (cmd, arg='') => window.andromeda(key, cmd, arg);
const gib = n => (n/1073741824).toLocaleString('es-ES',{minimumFractionDigits:2,maximumFractionDigits:2})+' GiB';
const gb = n => (n/1e9).toLocaleString('es-ES',{maximumFractionDigits:1})+' GB';
const writing = phase => ['elevate','confirm','check','write','verify'].includes(phase);
const transfer = phase => ['download','hash'].includes(phase);
const svg = name => {
  const el = document.createElementNS('http://www.w3.org/2000/svg','svg');
  const use=document.createElementNS(el.namespaceURI,'use');
  use.setAttribute('href','#'+name);el.append(use);return el;
};
const show = (id,visible) => {$(id).hidden=!visible};
const text = (id,value) => {if ($(id).textContent!==value) $(id).textContent=value};
const setIcon = (el,name) => el.querySelector('use').setAttribute('href','#'+name);
let latest, previousList='', action='', actionInFlight=false, warning='', nextPoll, tick=0;
let measure, closed=false;
const isARM = s => s.arch==='aarch64';
const supported = s => ['x86_64','aarch64'].includes(s.arch);
const matches = s => supported(s) && s.arch===s.iso.arquitectura && !!s.iso.version;
const resetSelection = () => { $('drive').value=''; previousList='' };
const osNames = {windows:'Windows',darwin:'macOS',linux:'Linux'};

const targetLabel = d => {
  const identity=d.letters?.startsWith('/dev/') ? d.letters : (d.letters ? d.letters+' · ' : '')+'Disco '+d.number;
  return d.name+' · '+gb(d.size)+' · '+identity;
};
const note = (msg,warning=false) => {
  if ($('driveInfo').textContent===msg) return;
  $('driveInfo').replaceChildren(svg(warning?'warn':'info'),document.createTextNode(msg));
  $('driveInfo').classList.toggle('caution',warning);
};
function renderDevices(s,locked) {
  const list=s.devices || [], el=$('drive');
  const signature=JSON.stringify([list,s.scanning && !list.length,s.iso.tamano]);
  if(signature!==previousList) {
    const selected=el.value;
    const options=[new Option(list.length?'Selecciona una memoria USB':s.scanning?'Buscando memorias USB…':'No se detectaron memorias USB','')];
    options[0].disabled=true;
    for (const d of list) {
      const tooSmall=d.size<Math.max(15e9,s.iso.tamano||0);
      const opt=new Option(targetLabel(d)+(tooSmall?' · Insuficiente':''),d.id);
      opt.disabled=tooSmall;
      options.push(opt);
    }
    el.replaceChildren(...options);
    el.value=options.some(o=>o.value===selected&&!o.disabled)?selected:'';
    previousList=signature;
  }
  const target=list.find(d=>d.id===el.value);
  el.classList.toggle('empty',!target);
  el.disabled=!list.length || locked || s.scanning;
  $('scan').disabled=locked || s.scanning;
  $('scan').classList.toggle('busy',s.scanning);
  if (s.scanError) note(s.scanError,true);
  else if (writing(s.phase)) note('No desconectes la memoria hasta que termine la verificación.',true);
  else if (target) note('Se borrará toda la USB (ID '+target.id.slice(0,8).toUpperCase()+').'+(isARM(s)?' Solo para equipos ARM64 compatibles.':''),true);
  else if (isARM(s)) note('USB opcional para equipos ARM64 compatibles. En Mac con Apple silicon, usa una máquina virtual.');
  else if (list.length) note('Elige una USB de 16 GB o más. Su contenido se borrará al grabar.',true);
  else note('Conecta una memoria USB extraíble de 16 GB o más.');
  return target;
}
function button(cmd,icon,label,enabled=true,subtle=false) {
  action=cmd;
  const go=$('go');
  go.className=subtle?'secondary':'primary';
  if (go.textContent!==label) go.querySelector('span').textContent=label;
  setIcon(go,icon);go.disabled=!enabled || actionInFlight;
  go.hidden=!cmd;
}
function progress(s) {
  const phaseNames={
    download:'Descargando la ISO',hash:'Verificando el SHA-256',elevate:'Esperando permiso de '+(osNames[s.platform]||'administrador'),
    confirm:'Confirma el borrado de la memoria USB', check:'Comprobando la ISO antes de grabar',
    write:'Grabando la memoria USB',verify:'Verificando la USB'
  };
  text('phase',phaseNames[s.phase]||'');
  if (!s.total) {
    text('percent','');$('bar').removeAttribute('value');
    text('rate',s.phase==='confirm'?'Comprueba el disco, su capacidad y su identificador.':'La grabación requiere permisos de administrador.');
    return;
  }
  const pc=Math.min(100,100*s.done/s.total);
  $('bar').value=pc;text('percent',Math.floor(pc)+' %');
  const now=performance.now();
  if(!measure || measure.phase!==s.phase || s.done<measure.bytes)measure={phase:s.phase,when:now,bytes:s.done,info:''};
  if(now-measure.when>1600) {
    const rate=(s.done-measure.bytes)*1000/(now-measure.when);
    measure.bytes=s.done;measure.when=now;
    measure.info=rate>0?'  ·  '+(rate/1048576).toLocaleString('es-ES',{maximumFractionDigits:1})+' MiB/s':'';
  }
  text('rate',gib(s.done)+' de '+gib(s.total)+measure.info);
}
function render(s) {
  const p=s.phase, iso=s.iso, ok=matches(s) && p!=='latest', busy=transfer(p)||writing(p), complete=p==='complete';
  const arm=isARM(s), ready=ok && s.ready, idle=p==='idle';
  if (!latest || latest.arch!==s.arch || p==='latest' || !ok) resetSelection();
  latest=s;
  $('pc').checked=s.arch==='x86_64';
  $('arm').checked=arm;
  $('types').disabled=!idle || actionInFlight;
  show('quit',s.platform==='linux'||s.platform==='darwin');
  document.querySelector('.quitLink').hidden=$('quit').hidden;
  $('quit').disabled=!idle && !complete;
  show('updater',!!s.updater);
  text('updateText',s.updater||'');
  show('armGuide',arm);show('pcGuide',!arm);
  text('architecture',supported(s)?s.arch:'');
  show('parts',ok);
  text('parts',ok?iso.partes.length+(iso.partes.length===1?' parte':' partes'):'');
  document.querySelector('.hero').classList.toggle('online',ok);
  text('channel',ok?'Última versión publicada':p==='latest'?'Consultando GitHub…':'Versión no disponible');
  show('version',ok);text('version',ok?'v'+iso.version:'');
  show('weight',ok);text('weight',ok?gib(iso.tamano):'');
  text('dir',s.dir);$('dir').title=s.dir;
  $('change').disabled=!idle || (!ready && !!s.noFolder);
  $('change').title=!ready && s.noFolder?'El selector de carpetas no está disponible en este sistema.':'';
  text('change',ready?'Abrir carpeta':'Cambiar');
  $('details').disabled=!ok;
  $('find').disabled=p!=='idle';
  show('validated',ready);
  show('config',!complete);show('success',complete);
  const chosen=renderDevices(s,writing(p) || !ok || p==='folder');
  const err=warning || s.error || (iso.version && !ok && idle?'La ISO no coincide con el tipo seleccionado. Vuelve a consultar GitHub.':'');
  show('error',!!err);text('error',err||'');
  show('progress',busy);
  show('footnote',!busy);
  $('footnote').classList.toggle('good',ready);
  if(busy) progress(s);else measure=null;
  if(complete){
    text('completed',targetLabel(s.target)+' · Grabación verificada con SHA-256.');
    text('afterWrite',arm?'Úsala solo con un equipo ARM64 compatible. En un Mac con Apple silicon, monta la ISO en una máquina virtual.':'Selecciona la USB en el menú de arranque del PC.');
    text('nextLabel',arm?'Cómo usar la ISO ARM64':'Cómo arrancar el instalador');
    text('hint','La ISO queda guardada en tu equipo.');
    button('again','usb','Preparar otra USB');
  }else if(writing(p)){
    button('','usb','Grabando…',false);
  }else if(transfer(p)){
    button('cancel',p==='hash'?'close':'pause',p==='hash'?'Cancelar':'Pausar',true,true);
  }else if(ready){
    if(arm) text('hint',chosen?'En Mac con Apple silicon, usa la ISO en una máquina virtual.':'ISO verificada. Ya puedes montarla en tu máquina virtual ARM64.');
    else text('hint',chosen?'ISO verificada. Revisa la unidad antes de continuar.':'ISO verificada. Elige una memoria USB para continuar.');
    button('write','usb','Grabar USB',idle && !!chosen && !s.scanning && !s.scanError);
  }else if(!ok){
    text('hint',p==='latest'?'Buscando el instalador '+s.arch+'…':'Se necesita conexión a GitHub para consultar la versión.');
    button('latest','refresh',p==='latest'?'Buscando…':'Reintentar',p!=='latest');
  }else{
    text('hint',s.existing?'Se encontró la ISO en esta carpeta. Comprueba su integridad.':s.partial?'Hay una descarga parcial en esta carpeta.':'Se unirán las partes y se verificará la ISO con SHA-256.');
    button('download',s.existing?'shield':'download',s.existing?'Verificar ISO':s.partial?'Reanudar descarga':'Descargar ISO',p==='idle');
  }
}
async function run(cmd='state',arg=''){
  if(closed || actionInFlight || typeof window.andromeda!=='function') return;
  clearTimeout(nextPoll);
  const ticket=++tick;
  if(cmd!=='state'){
    actionInFlight=true;warning='';$('go').disabled=true;
    $('types').disabled=true;
    $('quit').disabled=true;
    if(cmd==='selectISO' || cmd==='latest'){
      resetSelection();
      $('drive').disabled=$('change').disabled=$('details').disabled=true;
      show('validated',false);
    }
  }
  try{
    const result=await bridge(cmd,arg);
    if(ticket===tick && cmd==='quit'){
      closed=true;
      $('modal').close();
      document.querySelector('.page').hidden=true;
      show('closed',true);
      return;
    }
    if(ticket===tick){actionInFlight=false;render(result)}
  }catch(e){
    if(ticket===tick){actionInFlight=false;warning=String(e);if(latest)render(latest);else {show('error',true);text('error',warning)}}
  }finally{
    if(ticket===tick && !closed) nextPoll=setTimeout(()=>run(),latest?.phase==='idle' && !latest.scanning ? 1100:275);
  }
}
async function modal(type,title) {
  text('dialogTitle',title);
  for (const block of ['guideText','infoText','legalText'])show(block,type===block);
  if(type==='infoText'){
    const iso=latest.iso;
    text('isoType',isARM(latest)?'ARM64 (aarch64) · Máquinas virtuales ARM':'PC (x86_64) · Gráficos Intel o AMD');
    text('filename',iso.archivo);
    text('size',gib(iso.tamano)+' · '+iso.tamano.toLocaleString('es-ES')+' bytes · '+iso.partes.length+' partes');
    text('checksum',iso.sha256);
  }
  if(type==='legalText')text('legal',await bridge('notices'));
  const box=$('modal');
  if(!box.open)box.showModal();
  box.scrollTop=0;
  $('dismiss').focus();
}
$('guide').onclick=$('next').onclick=()=>modal('guideText','Cómo usar Andromeda USB');
$('quit').onclick=()=>run('quit');
$('types').onchange=event=>{
 const arch=event.target.value;
 if(!latest || latest.phase!=='idle' || actionInFlight || arch===latest.arch) return;
 run('selectISO',arch);
};
$('details').onclick=()=>modal('infoText','Detalles de la ISO');
$('licenses').onclick=()=>modal('legalText','Créditos y licencias');
$('dismiss').onclick=()=>$('modal').close();
$('source').onclick=$('online').onclick=()=>run('source');
$('find').onclick=()=>{$('modal').close();run('latest')};
$('change').onclick=()=>run(latest.ready?'show':'folder');
$('scan').onclick=()=>run('refresh');
$('drive').onchange=()=>{warning='';render(latest)};
$('go').onclick=()=>{
 if(!action||$('go').disabled)return;
 const id=action==='write'?$('drive').value:'';
 if(action==='write' && (!id || !latest.ready || latest.phase!=='idle' || !matches(latest) ||
    document.querySelector('input[name="arch"]:checked')?.value!==latest.arch))return;
 if(action==='again')resetSelection();
 run(action,id);
};
for (const type of ['dragover','drop','contextmenu'])window.addEventListener(type,e=>e.preventDefault());
window.addEventListener('keydown',e=>{if(e.key==='F5'||(e.ctrlKey&&e.key.toLowerCase()==='r'))e.preventDefault()});
function boot(){
 if(typeof window.andromeda==='function')run();
 else setTimeout(boot,60);
}
boot();
})();
