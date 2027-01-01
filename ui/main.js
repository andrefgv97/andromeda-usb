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
let measure;
const targetLabel = d => d.name+' · '+gb(d.size)+' · '+(d.letters ? d.letters+' · ' : '')+'Disco '+d.number;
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
  else if (target) note('Se borrará todo el contenido de la USB. ID '+target.id.slice(0,8).toUpperCase(),true);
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
    download:'Descargando la ISO',hash:'Verificando el SHA-256',elevate:'Esperando permiso de Windows',
    confirm:'Confirma el borrado en la ventana de Windows', check:'Comprobando la ISO antes de grabar',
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
  const p=s.phase, iso=s.iso, ok=Boolean(iso.version), busy=transfer(p)||writing(p), complete=p==='complete';
  latest=s;
  document.querySelector('.hero').classList.toggle('online',ok);
  text('channel',ok?'Última versión publicada':p==='latest'?'Consultando GitHub…':'Versión no disponible');
  show('version',ok);text('version',ok?'v'+iso.version:'');
  show('weight',ok);text('weight',ok?gib(iso.tamano):'');
  text('dir',s.dir);$('dir').title=s.dir;
  $('change').disabled=busy || p==='folder';
  text('change',s.ready?'Abrir carpeta':'Cambiar');
  $('details').disabled=!ok;
  $('find').disabled=p!=='idle';
  show('validated',s.ready);
  show('config',!complete);show('success',complete);
  const chosen=renderDevices(s,writing(p));
  const err=warning || s.error;
  show('error',!!err);text('error',err||'');
  show('progress',busy);
  show('footnote',!busy);
  $('footnote').classList.toggle('good',s.ready);
  if(busy) progress(s);else measure=null;
  if(complete){
    text('completed',targetLabel(s.target)+' · Grabación verificada con SHA-256.');
    text('hint','La ISO queda guardada en tu PC.');
    button('again','usb','Preparar otra USB');
  }else if(writing(p)){
    button('','usb','Grabando…',false);
  }else if(transfer(p)){
    button('cancel',p==='hash'?'close':'pause',p==='hash'?'Cancelar':'Pausar',true,true);
  }else if(s.ready){
    text('hint',chosen?'ISO verificada. Revisa la unidad antes de continuar.':'ISO verificada. Elige una memoria USB para continuar.');
    button('write','usb','Grabar USB',!!chosen && !s.scanning);
  }else if(!ok){
    text('hint',p==='latest'?'Buscando el instalador x86_64…':'Se necesita conexión a GitHub para consultar la versión.');
    button('latest','refresh',p==='latest'?'Buscando…':'Reintentar',p!=='latest');
  }else{
    text('hint',s.existing?'Se encontró la ISO en esta carpeta. Comprueba su integridad.':s.partial?'Hay una descarga parcial en esta carpeta.':'Se verificará la integridad de la ISO con SHA-256.');
    button('download',s.existing?'shield':'download',s.existing?'Verificar ISO':s.partial?'Reanudar descarga':'Descargar ISO',p==='idle');
  }
}
async function run(cmd='state',arg=''){
  if(actionInFlight || typeof window.andromeda!=='function') return;
  clearTimeout(nextPoll);
  const ticket=++tick;
  if(cmd!=='state'){
    actionInFlight=true;warning='';$('go').disabled=true;
  }
  try{
    const result=await bridge(cmd,arg);
    if(ticket===tick){actionInFlight=false;render(result)}
  }catch(e){
    if(ticket===tick){actionInFlight=false;warning=String(e);if(latest)render(latest);else {show('error',true);text('error',warning)}}
  }finally{
    if(ticket===tick) nextPoll=setTimeout(()=>run(),latest?.phase==='idle' && !latest.scanning ? 1100:275);
  }
}
async function modal(type,title) {
  text('dialogTitle',title);
  for (const block of ['guideText','infoText','legalText'])show(block,type===block);
  if(type==='infoText'){
    const iso=latest.iso;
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
$('guide').onclick=$('next').onclick=()=>modal('guideText','Cómo preparar tu USB');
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
 if(action==='again'){$('drive').value='';previousList=''}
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
