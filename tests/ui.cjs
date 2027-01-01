// Use only a mocked native bridge. No network or devices are accessed.
const {chromium}=require('playwright');
const fs=require('node:fs');
const path=require('node:path');
const assert=require('node:assert/strict');
const src=path.resolve(__dirname,'../ui');
const output=process.env.SCREENSHOTS;
const read=name=>fs.readFileSync(path.join(src,name));
const html=read('index.html').toString().replaceAll('@@TOKEN@@','1234567890abcdef').replace('@@GALAXY@@',read('galaxy.jpg').toString('base64')).replace('@@LOGO@@',read('logo.svg').toString('base64')).replace('@@CSS@@',()=>read('styles.css').toString()).replace('@@JS@@',()=>read('main.js').toString());
const iso={version:'1.0.2',archivo:'andromeda-linux-1.0.2-x86_64.iso',tamano:6229262336,partes:[1,2,3,4],sha256:'872c4a800722f2c4f8e97472776031abee2663d9a763b67fcc3e6a5178777533'};
const usb={id:'b93ff2cd'.repeat(8),name:'Kingston DataTraveler 3.0',size:31000000000,letters:'E:',number:2};
const init={phase:'idle',dir:'C:\\Users\\Usuario\\Downloads',iso,devices:[],error:'',scanError:'',ready:false};
(async()=>{
 const browser=await chromium.launch({executablePath:process.env.CHROMIUM||'chromium',headless:true,args:['--no-sandbox']});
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
   if(c==='download')Object.assign(s,{phase:'download',done:2194000000,total:s.iso.tamano});
   if(c==='cancel')Object.assign(s,{phase:'idle',partial:true});
   if(c==='write')Object.assign(s,{phase:'elevate',target:s.devices.find(d=>d.id===arg)});
   if(c==='again')Object.assign(s,{phase:'idle',target:null});
   return s;
  };
 },init);
 await page.setContent(html);
 const grab=async(name)=>{
  await page.waitForTimeout(150);
  assert.equal(await page.evaluate(()=>document.body.scrollWidth>window.innerWidth),false);
  if(output)await page.screenshot({path:path.join(output,name+'.png'),fullPage:true});
 };
 const set=async changes=>{await page.evaluate(c=>Object.assign(window.s,c),changes)};
 const go=page.locator('#go'),drive=page.locator('#drive');
 await page.waitForSelector('#weight:visible');
 await grab('inicio');
 assert.equal(await drive.isDisabled(),true);
 await page.click('#details');await page.waitForSelector('#infoText:visible');
 assert.equal(await page.textContent('#checksum'),iso.sha256);
 await grab('detalles');await page.keyboard.press('Escape');
 await page.click('#guide');await grab('ayuda');await page.click('#dismiss');
 await go.click();await page.waitForSelector('#progress:visible');await grab('descarga');
 await go.click();await page.waitForSelector('#go:has-text("Reanudar")');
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
 await set({phase:'verify',done:4321000000,total:iso.tamano});await page.waitForSelector('#phase:has-text("Verificando")');await grab('verificando');
 await set({phase:'complete'});await page.waitForSelector('#success:visible');await grab('resultado');
 await go.click();await page.waitForSelector('#config:visible');assert.equal(await drive.inputValue(),'');assert.equal(await go.isDisabled(),true);
 await set({iso:{},ready:false,error:'No se pudo conectar con GitHub.'});
 await page.waitForSelector('#go:has-text("Reintentar")');
 assert.deepEqual(errors,[]);
 console.log('UI OK: manifest, help, pause/resume, size, swap, selection, writing, completion, errors.');
 }finally{await browser.close()}
})().catch(e=>{console.error(e);process.exitCode=1});
