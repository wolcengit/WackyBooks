// Layout-independent helpers used by the online reader and the offline APK.
// A rounded percentage is not proof that the reader reached the end of a long chapter.
export function sectionProgress(element, index, count) {
  const range = Math.max(0, element.scrollHeight - element.clientHeight);
  const Ratio = range <= 1 || element.scrollTop >= range - 1 ? 1 : Math.max(0, element.scrollTop / range);
  const complete = index === count - 1 && Ratio === 1;
  return { Ratio, percent: complete ? 100 : Math.min(99, Math.floor(100 * (index + Ratio) / count)) };
}
export function textRange(root, quote, hint = 0) {
  if (!quote) return;
  const doc = root.ownerDocument, walker = doc.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  const nodes = [];
  let content = '';
  while (walker.nextNode()) {
    const node = walker.currentNode;
    if (!node.length || node.parentElement?.closest('style,script,noscript')) continue;
    nodes.push({ node, start: content.length });
    content += node.data;
  }
  let index = content.indexOf(quote);
  if (index < 0) return;
  if (hint > 0) {
    for (let next = content.indexOf(quote,index+1); next >= 0; next=content.indexOf(quote,next+1)) {
      if (Math.abs(next-hint) >= Math.abs(index-hint)) break;
      index=next;
    }
  }
  const end=index+quote.length;
  const a=nodes.find(x=>x.start+x.node.length>index), b=nodes.find(x=>x.start+x.node.length>=end);
  const range=doc.createRange();
  range.setStart(a.node,index-a.start);range.setEnd(b.node,end-b.start);
  return range;
}
export function selectionOffset(doc) {
  const selected=doc.getSelection();
  if(!selected?.rangeCount || selected.isCollapsed)return 0;
  const range=selected.getRangeAt(0).cloneRange();
  range.setStart(doc.querySelector('.article,.config-reader,.markdown-reader,#viewer') || doc.body,0);
  return Math.max(0,range.toString().length-selected.toString().length);
}
export async function searchSections(query,count,read,signal,cursor={index:0,offset:0}) {
  const hits=[],needle=query.trim();
  if(!needle)return {hits,next:null};
  const pattern=new RegExp(needle.replace(/[.*+?^${}()|[\]\\]/g,'\\$&'),'giu');
  for(let index=cursor.index;index<count;index++){
    signal?.throwIfAborted();
    const text=await read(index);
    signal?.throwIfAborted();
    pattern.lastIndex=index===cursor.index?cursor.offset:0;
    for(let match;(match=pattern.exec(text));){
      const offset=match.index,quote=match[0];
      if(hits.length===100)return {hits,next:{index,offset}};
      hits.push({index,offset,quote,snippet:text.slice(Math.max(0,offset-28),offset+quote.length+40)});
    }
    if(index%8===7)await new Promise(resolve=>setTimeout(resolve,0));
  }
  return {hits,next:null};
}
export function searchPDF(frame,query){
  const bar=frame?.contentWindow?.PDFViewerApplication?.findBar;
  if(!bar)return false;
  bar.findField.value=query;
  bar.open();
  bar.dispatchEvent('');
  return true;
}
export function notesText(title,marks,markdown=true) {
  return (markdown?'# ':'')+title+'\n\n'+marks.map(m=>[
    (markdown?'## ':'')+'位置 '+(m.Position+1),m.Quote && (markdown?'> ':'')+m.Quote,m.Note,
  ].filter(Boolean).join('\n')).join('\n\n');
}
export function saveText(name,text,send) {
  if(send)return send('exportText',{name,text});
  const a=document.createElement('a');a.download=name;
  a.href=URL.createObjectURL(new Blob([text],{type:'text/plain;charset=utf-8'}));
  a.click();setTimeout(()=>URL.revokeObjectURL(a.href),30000);
}
export function readAloud(text,send,rate=1) {
  if(send)return send('speak',{text:text.slice(0,60000),rate});
  if(!window.speechSynthesis)return;
  speechSynthesis.cancel();
  if(!text)return;
  const utterance=new SpeechSynthesisUtterance(text.slice(0,60000));utterance.rate=rate;speechSynthesis.speak(utterance);
}

// Use the same text colors, margins and touch zones in both reader shells.
export const paperThemes = {auto:'跟随界面',warm:'暖纸',green:'浅绿',night:'深夜',custom:'自定义'};
export const touchModes = {swipe:'滑动翻页',edges:'点击两侧翻页',reverse:'点击两侧反向翻页',none:'关闭附加手势'};
export function paperStyle(selector,theme,margin){
  const color=(k,fallback)=>{const v=localStorage.getItem(k);return /^#[0-9a-f]{6}$/i.test(v)?v:fallback;};
  const palette={custom:[color('wb-bg','#f5ebd5'),color('wb-ink','#372c20')],warm:['#f5ebd5','#372c20'],green:['#e2efdf','#253e2d'],night:['#17221f','#d3dfd5']}[theme];
  const space=[8,16,24,32].includes(+margin)?'padding-inline:'+Number(margin)+'px!important;':'';
  const colors=Array.isArray(palette)?'background:'+palette[0]+'!important;color:'+palette[1]+'!important;':'';
  return colors||space?selector+'{'+colors+space+'}':'';
}
export function touchPaging(root,signal,turn,swipe=true){
  const doc=root.ownerDocument || root,options={passive:true,signal};let start;
  root.addEventListener('touchstart',e=>{
    start=e.touches.length===1&&!e.target.closest('a,button,input,textarea,select,dialog,video,audio,[contenteditable],.reader-tools,.top') ? e.touches[0] : null;
  },options);
  root.addEventListener('touchcancel',()=>{start=null;},options);
  root.addEventListener('touchend',e=>{
    const first=start;start=null;
    if(!first||e.touches.length||doc.getSelection()?.toString())return;
    const end=e.changedTouches[0],dx=end.clientX-first.clientX,dy=end.clientY-first.clientY;
    const mode=localStorage.getItem('wb-turn')||'swipe';
    if(mode==='swipe'&&swipe&&Math.abs(dx)>72&&Math.abs(dy)<35)turn(dx<0);
    if(!['edges','reverse'].includes(mode)||Math.hypot(dx,dy)>12)return;
    const box=root.nodeType===9?{left:0,width:doc.defaultView.innerWidth}:root.getBoundingClientRect();
    const ratio=(end.clientX-box.left)/box.width;
    if(ratio<.25||ratio>.75)turn((ratio>.75)!==(mode==='reverse'));
  },options);
}

// Fetch the next chapter only after the engine finishes the current one.
let narration;
export function stopNarration(send){
  narration?.abort();narration=null;readAloud('',send);
}
export async function narrate(source,start,move,send,rate,failed){
  stopNarration(send);
  const controller=narration=new AbortController(),signal=controller.signal;
  function say(text){
    return new Promise((resolve,reject)=>{
      const token=crypto.getRandomValues(new Uint32Array(4)).join('-');
      const finish=ok=>{
        window.removeEventListener('wb:speechDone',complete);signal.removeEventListener('abort',abort);
        if(ok)resolve();else reject(Error('无法继续朗读，请检查语音包'));
      };
      const complete=e=>{if(e.detail.token===token)finish(e.detail.ok);};
      const abort=()=>finish(false);
      signal.addEventListener('abort',abort,{once:true});
      if(send){window.addEventListener('wb:speechDone',complete);send('speak',{text,rate,token});}
      else {
        const speech=new SpeechSynthesisUtterance(text);speech.rate=rate;
        speech.onend=()=>finish(true);speech.onerror=()=>finish(false);speechSynthesis.speak(speech);
      }
    });
  }
  try {
    for(let index=start;index<source.titles.length;index++){
      const text=await source.sectionText(index);signal.throwIfAborted();
      if(!text.trim())continue;
      if(index!==start)await move(index);
      for(let pos=0;pos<text.length;){
        signal.throwIfAborted();
        let end=Math.min(pos+(send?1400:220),text.length);
        if(end<text.length){
          const split=text.slice(pos,end).search(/[。！？.!?\n][^。！？.!?\n]*$/);
          if(split>=30)end=pos+split+1;
          if(/[\uD800-\uDBFF]/.test(text[end-1]))end--;
        }
        const part=text.slice(pos,end).trim();pos=end;
        if(part)await say(part);
      }
    }
  }catch(e){if(!signal.aborted)failed(e.message);}
  finally{if(narration===controller)narration=null;}
}

// One local typeface per origin. Never send font bytes to the service.
let fontBytes;
async function savedFont(value){
  const db=await new Promise((resolve,reject)=>{
    const op=indexedDB.open('wb-reader-font',1);
    op.onupgradeneeded=()=>op.result.createObjectStore('font');
    op.onsuccess=()=>resolve(op.result);op.onerror=()=>reject(op.error);
  });
  try{return await new Promise((resolve,reject)=>{
    const tx=db.transaction('font',value===undefined?'readonly':'readwrite'),store=tx.objectStore('font');
    const op=value===undefined?store.get('local'):value===null?store.delete('local'):store.put(value,'local');
    tx.oncomplete=()=>resolve(op.result);tx.onabort=()=>reject(tx.error);
  });}finally{db.close();}
}
export async function importFont(file){
  if(!file)return;
  if(!/\.(ttf|otf|woff2?)$/i.test(file.name)||!file.size||file.size>32*1024*1024)throw Error('请选择不超过 32 MB 的 TTF、OTF 或 WOFF 字体');
  const bytes=await file.arrayBuffer();
  await new FontFace('WBLocal',bytes).load();await savedFont(bytes);fontBytes=Promise.resolve(bytes);
  localStorage.setItem('wb-custom-font',file.name);localStorage.setItem('wb-font','WBLocal');
}
export async function forgetFont(){
  await savedFont(null);fontBytes=null;localStorage.removeItem('wb-custom-font');localStorage.removeItem('wb-font');
}
const loadedFonts=new WeakMap();
export function fontStyle(doc,font){
  if(font==='WBLocal'&&localStorage.getItem('wb-custom-font')){
    const bytes=fontBytes??=savedFont();
    if(loadedFonts.get(doc)!==bytes){
      loadedFonts.set(doc,bytes);
      bytes.then(async data=>{
        if(!data||!doc.defaultView)return;
        const face=await new doc.defaultView.FontFace('WBLocal',data).load();
        if(bytes!==fontBytes||!doc.defaultView)return;
        for(const old of doc.fonts)if(old.family==='WBLocal')doc.fonts.delete(old);
        doc.fonts.add(face);
      }).catch(()=>loadedFonts.delete(doc));
    }
    return 'font-family:WBLocal,serif!important;';
  }
  return ['serif','sans-serif','monospace'].includes(font)?'font-family:'+font+'!important;':'';
}
