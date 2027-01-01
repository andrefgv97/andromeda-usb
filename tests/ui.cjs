// Use only a mocked native bridge. No network or devices are accessed.
const {chromium}=require('playwright');
const fs=require('node:fs');
const path=require('node:path');
const assert=require('node:assert/strict');
const src=path.resolve(__dirname,'../ui');
const output=process.env.SCREENSHOTS;
const read=name=>fs.readFileSync(path.join(src,name));
const html=read('index.html').toString().replaceAll('@@TOKEN@@','1234567890abcdef').replace('@@GALAXY@@',read('galaxy.jpg').toString('base64')).replace('@@LOGO@@',read('logo.svg').toString('base64')).replace('@@CSS@@',()=>read('styles.css').toString()).replace('@@JS@@',()=>read('main.js').toString());
const iso={arquitectura:'x86_64',version:'1.0.2',archivo:'andromeda-linux-1.0.2-x86_64.iso',tamano:6229262336,partes:[1,2,3,4],sha256:'872c4a800722f2c4f8e97472776031abee2663d9a763b67fcc3e6a5178777533'};
const armISO={arquitectura:'aarch64',version:'1.0.2',archivo:'andromeda-linux-1.0.2-aarch64.iso',tamano:5333975040,partes:[1,2,3],sha256:'d4af4625d3f2a757135ac08c947559ee9b2f630fb60dfe0b803e3fd97d1c5fb7'};
const usb={id:'b93ff2cd'.repeat(8),name:'Kingston DataTraveler 3.0',size:31000000000,letters:'E:',number:2};
const init={platform:'windows',arch:iso.arquitectura,phase:'idle',dir:'C:\\Users\\Usuario\\Downloads',iso,devices:[],error:'',scanError:'',ready:false};
(async()=>{
 const browser=await chromium.launch({executablePath:process.env.CHROMIUM||(fs.existsSync('/usr/bin/chromium')?'/usr/bin/chromium':undefined),headless:true,args:['--no-sandbox']});
 try{
 const page=await browser.newPage({viewport:{width:864,height:709},deviceScaleFactor:1});
 const errors=[];
 page.on('pageerror',e=>errors.push(e.message));
 page.on('console',m=>{if(m.type()==='error')errors.push(m.text())});
 page.setDefaultTimeout(3600);
 await page.evaluate(data=>{
  window.s=data;window.calls=[];
  window.andromeda=async(k,c,arg)=>{
   if(k!=='1234567890abcdef')throw Error('capability');
   if(c!=='state')window.calls.push([c,arg]);
   if(c==='selectISO'||c==='latest'){
    Object.assign(s,{phase:'latest',arch:c==='latest'?s.arch:arg,iso:{},ready:false,error:'',partial:false,existing:false});
   }
   if(c==='download')Object.assign(s,{phase:'download',done:2194000000,total:s.iso.tamano});
   if(c==='cancel')Object.assign(s,{phase:'idle',partial:true});
   if(c==='write')Object.assign(s,{phase:'elevate',target:s.devices.find(d=>d.id===arg)});
   if(c==='again')Object.assign(s,{phase:'idle',target:null});
   return structuredClone(s);
  };
 },init);
 await page.setContent(html);
 const grab=async(name)=>{
  await page.waitForTimeout(150);
  assert.equal(await page.evaluate(()=>document.body.scrollWidth>window.innerWidth),false,'horizontal overflow: '+name);
  if(['inicio','arm','lista','descarga','resultado','verificando'].includes(name)){
   assert.equal(await page.evaluate(()=>document.documentElement.scrollHeight<=window.innerHeight),true,'vertical overflow: '+name);
  }
  if(output)await page.screenshot({path:path.join(output,name+'.png'),fullPage:true});
 };
 const set=async changes=>{await page.evaluate(c=>Object.assign(window.s,c),changes)};
 const go=page.locator('#go'),drive=page.locator('#drive');
 const pc=page.locator('#pc'),arm=page.locator('#arm');
 const selectArch=async arch=>{
  await (arch==='x86_64'?pc:arm).check();
  await page.waitForSelector('#go:has-text("Buscando")');
  assert.equal(await go.isDisabled(),true);
  assert.equal(await arm.isDisabled(),true);
  assert.equal(await drive.inputValue(),'');
  assert.equal(await page.locator('#validated').isVisible(),false);
  assert.equal(await page.textContent('#architecture'),arch);
  assert.deepEqual(await page.evaluate(()=>window.calls.at(-1)),['selectISO',arch]);
 };
 const finishLoad=async (m,extra={})=>{
  await set({iso:m,phase:'idle',...extra});
  await page.waitForSelector('#weight:visible');
  assert.equal(await page.textContent('#parts'),m.partes.length+' partes');
 };
 await page.waitForSelector('#weight:visible');
 assert.equal(await pc.isChecked(),true);
 assert.equal(await page.locator('#quit').isVisible(),false);
 assert.equal(await page.locator('#updater').isVisible(),false);
 await grab('inicio');
 assert.equal(await drive.isDisabled(),true);
 await page.click('#details');await page.waitForSelector('#infoText:visible');
 assert.equal(await page.textContent('#checksum'),iso.sha256);
 await grab('detalles');await page.keyboard.press('Escape');
 await page.click('#guide');await grab('ayuda');await page.click('#dismiss');
 await selectArch('aarch64');await finishLoad(armISO);
 assert.equal(await arm.isChecked(),true);
 await page.mouse.move(0,0);
 await grab('arm');
 await page.click('#details');assert.equal(await page.textContent('#checksum'),armISO.sha256);
 assert.match(await page.textContent('#filename'),/aarch64/);
 await page.click('#find');await page.waitForSelector('#go:has-text("Buscando")');
 assert.equal(await arm.isChecked(),true);
 await set({phase:'idle',error:'No se pudo conectar con GitHub.'});
 await page.waitForSelector('#go:has-text("Reintentar")');
 await go.click();await page.waitForSelector('#go:has-text("Buscando")');assert.equal(await arm.isChecked(),true);
 await finishLoad(armISO,{devices:[usb],ready:true});
 assert.equal(await go.isDisabled(),true);
 await drive.selectOption(usb.id);
 assert.equal(await go.isDisabled(),false);
 assert.match(await page.textContent('#driveInfo'),/ARM64 compatibles/);
 assert.match(await page.textContent('#hint'),/máquina virtual/);
 await selectArch('x86_64');
 await set({phase:'idle',iso:armISO,ready:true}); // stale snapshot must never enable writing
 await page.waitForSelector('#go:has-text("Reintentar")');
 assert.equal(await drive.isDisabled(),true);
 assert.equal(await page.locator('#validated').isVisible(),false);
 await go.click();
 await finishLoad(iso,{devices:[]});
 await go.click();await page.waitForSelector('#progress:visible');await grab('descarga');
 assert.equal(await arm.isDisabled(),true);
 await go.click();await page.waitForSelector('#go:has-text("Reanudar")');
 await selectArch('aarch64');await finishLoad(armISO);
 await selectArch('x86_64');await finishLoad(iso,{partial:true});
 assert.match(await go.innerText(),/Reanudar/);
 await set({devices:[{...usb,id:'small',size:7900000000},usb],ready:true,partial:false});
 await page.waitForSelector('#go:has-text("Grabar USB")');
 assert.equal(await go.isDisabled(),true);assert.equal(await drive.inputValue(),'');
 assert.equal(await page.locator('#drive option').nth(1).isDisabled(),true);
 await drive.selectOption(usb.id);await grab('lista');
 assert.equal(await go.isDisabled(),false);
 await page.setViewportSize({width:560,height:500});await grab('small');
 await page.setViewportSize({width:864,height:709});
 await set({devices:[{...usb,id:'other'}]});
 await page.waitForFunction(()=>document.querySelector('#drive').value==='');
 assert.equal(await go.isDisabled(),true);
 await set({devices:[usb]});await page.waitForFunction(()=>document.querySelector('#drive').options[1].value.startsWith('b93'));
 await drive.selectOption(usb.id);
 await go.click();await page.waitForSelector('#progress:visible');
 assert.equal(await drive.isDisabled(),true);
 assert.deepEqual(await page.evaluate(()=>window.calls.at(-1)),['write',usb.id]);
 assert.equal(await arm.isDisabled(),true);
 await set({phase:'verify',done:4321000000,total:iso.tamano});await page.waitForSelector('#phase:has-text("Verificando")');await grab('verificando');
 await set({phase:'complete'});await page.waitForSelector('#success:visible');await grab('resultado');
 await go.click();await page.waitForSelector('#config:visible');assert.equal(await drive.inputValue(),'');assert.equal(await go.isDisabled(),true);
 await set({iso:{},ready:false,error:'No se pudo conectar con GitHub.'});
 await page.waitForSelector('#go:has-text("Reintentar")');
 await set({platform:'linux',noFolder:true,dir:'/home/usuario/Descargas',updater:'Hay una actualización lista para instalar al salir.'});
 await page.waitForSelector('#updater:visible');
 assert.equal(await page.locator('#change').isDisabled(),true);
 await selectArch('aarch64');await finishLoad(armISO,{devices:[{...usb,letters:'/dev/sdc'}]});
 assert.match(await page.locator('#drive option').nth(1).textContent(),/\/dev\/sdc$/);
 await grab('linux');
 await page.click('#guide');await page.waitForSelector('#armGuide:visible');
 assert.equal(await page.locator('#pcGuide').isVisible(),false);
 assert.match(await page.innerText('#guideText'),/1\.1\.0/);
 assert.doesNotMatch(await page.innerText('#guideText'),/Windows/);
 await page.click('#dismiss');
 await go.click();await page.waitForSelector('#go:has-text("Pausar")');
 assert.equal(await page.locator('#quit').isDisabled(),true);
 await set({phase:'hash'});await page.waitForSelector('#go:has-text("Cancelar")');
 assert.equal(await pc.isDisabled(),true);
 await set({phase:'idle',ready:true,platform:'darwin',devices:[{...usb,letters:'/dev/disk2'}],dir:'/Users/Usuario/Downloads',noFolder:false,updater:''});
 await page.waitForSelector('#go:has-text("Grabar USB")');
 await drive.selectOption(usb.id);
 await grab('mac');
 await go.click();await page.waitForSelector('#phase:has-text("macOS")');
 await set({phase:'complete'});await page.waitForSelector('#success:visible');
 assert.match(await page.textContent('#afterWrite'),/máquina virtual/);
 assert.doesNotMatch(await page.innerText('body'),/Windows|arranque del PC/);
 for(const width of [390,320]){
  await page.setViewportSize({width,height:740});await grab('movil-'+width);
 }
 await page.click('#quit');await page.waitForSelector('#closed:visible');
 assert.deepEqual(await page.evaluate(()=>window.calls.at(-1)),['quit','']);
 assert.deepEqual(errors,[]);
 console.log('UI OK: Windows, Linux, macOS, ISO selection, manifests, help, pause/resume, size, swap, writing, completion, updates, quit, errors.');
 }finally{await browser.close()}
})().catch(e=>{console.error(e);process.exitCode=1});
