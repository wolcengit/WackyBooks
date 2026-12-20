// Layout-independent helpers used by the online reader and the offline APK.
// A rounded percentage is not proof that the reader reached the end of a long chapter.
export function sectionProgress(element, index, count) {
  const range = Math.max(0, element.scrollHeight - element.clientHeight);
  const Ratio = range <= 1 || element.scrollTop >= range - 1 ? 1 : Math.max(0, element.scrollTop / range);
  const complete = index === count - 1 && Ratio === 1;
  return { Ratio, percent: complete ? 100 : Math.min(99, Math.floor(100 * (index + Ratio) / count)) };
}
// Verify the text around a UTF-16 offset without putting an excerpt in progress records.
function textFingerprint(content, offset) {
  let hash = 2166136261;
  for (let i = Math.max(0, offset - 24); i < Math.min(content.length, offset + 24); i++) {
    hash = Math.imul(hash ^ content.charCodeAt(i), 16777619);
  }
  return hash >>> 0;
}

export function visibleTextPosition(scroller, root = scroller) {
  const doc = root.ownerDocument;
  const box = scroller.getBoundingClientRect(), body = root.getBoundingClientRect();
  const left = Math.max(0, box.left, body.left), right = Math.min(doc.documentElement.clientWidth, box.right, body.right);
  const top = Math.max(0, box.top + scroller.clientTop), bottom = Math.min(box.bottom, doc.documentElement.clientHeight);
  if (right <= left || bottom <= top) return;
  for (let y = top + 4; y < Math.min(bottom, top + 120); y += 8) {
    for (const pct of [.05, .2, .5, .8]) {
      const x = left + (right - left) * pct;
      const point = doc.caretPositionFromPoint?.(x, y);
      const legacy = point ? null : doc.caretRangeFromPoint?.(x, y);
      const node = point?.offsetNode ?? legacy?.startContainer, offset = point?.offset ?? legacy?.startOffset;
      if (node?.nodeType !== 3 || !root.contains(node) || !node.length || !node.data.trim()) continue;
      const range = doc.createRange();
      const start = Math.min(offset, node.length - 1);
      range.setStart(node, start);
      range.setEnd(node, start + 1);
      const rect = range.getBoundingClientRect();
      if (!rect.height || rect.top >= bottom || rect.bottom <= top || y < rect.top - 4 || y > rect.bottom + 4) continue;
      range.selectNodeContents(root);
      range.setEnd(node, start);
      const Offset = range.toString().length;
      return { Offset, Fingerprint: textFingerprint(root.textContent, Offset) };
    }
  }
}

export function scrollLocator(scroller, root, Ratio, Encoding) {
  return { V: 1, Ratio, Encoding, Text: Ratio > 0 && Ratio < 1 ? visibleTextPosition(scroller, root) : undefined };
}

export function restoreTextPosition(scroller, root, locator, fallback = 0) {
  const location = locator?.Text;
  if (location && Number.isSafeInteger(location.Offset) && location.Offset >= 0) {
    const content = root.textContent;
    if (location.Offset < content.length && location.Fingerprint === textFingerprint(content, location.Offset)) {
      const doc = root.ownerDocument, walker = doc.createTreeWalker(root, NodeFilter.SHOW_TEXT);
      let offset = location.Offset;
      while (walker.nextNode()) {
        const node = walker.currentNode;
        if (offset < node.length) {
          const range = doc.createRange();
          range.setStart(node, offset);
          range.setEnd(node, offset + 1);
          const rect = range.getBoundingClientRect();
          if (rect.height) {
            scroller.scrollTop += rect.top - scroller.getBoundingClientRect().top - scroller.clientTop;
            return true;
          }
          break;
        }
        offset -= node.length;
      }
    }
  }
  const anchor = locator?.Anchor && root.querySelector('[data-anchor="' + CSS.escape(locator.Anchor) + '"]');
  if (anchor) {
    scroller.scrollTop += anchor.getBoundingClientRect().top - scroller.getBoundingClientRect().top - scroller.clientTop;
    return true;
  }
  scroller.scrollTop = locator ? (locator.Ratio ?? 0) * Math.max(0, scroller.scrollHeight - scroller.clientHeight) : fallback;
  return false;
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
export const highlightColors={gold:'淡黄',mint:'薄荷绿',rose:'浅红'};
export const highlightPalette={gold:'#ead15f80',mint:'#61bf9680',rose:'#e894a080'};

export function pdfTextLayers(doc){
  return Array.from(doc?.querySelectorAll('#viewer > .page[data-page-number] .textLayer')||[],root=>({
    root,position:Number(root.closest('.page').dataset.pageNumber)-1,
  })).filter(({position})=>Number.isInteger(position)&&position>=0);
}
export function chapterTextLayers(frame,positions,format){
  if(!frame)return [];
  const indexes=format==='txt'?[0]:new Set(positions);
  return Array.from(indexes,index=>{
    const root=frame(index)?.body;
    return root?{root,position:index,wholeDocument:format==='txt'}:null;
  }).filter(Boolean);
}
export function annotationSelection(layers,fallback){
  for(const {root,position,wholeDocument} of layers){
    const selection=root.ownerDocument.getSelection();
    if(!selection?.rangeCount||selection.isCollapsed)continue;
    const range=selection.getRangeAt(0);
    // Persist one page or chapter per annotation.
    if(!root.contains(range.startContainer)||!root.contains(range.endContainer))continue;
    const text=range.toString(),Quote=text.trim().slice(0,1000);
    if(!Quote)continue;
    const preceding=range.cloneRange();
    preceding.selectNodeContents(root);
    preceding.setEnd(range.startContainer,range.startOffset);
    return {Quote,Offset:preceding.toString().length+text.length-text.trimStart().length,Position:wholeDocument?fallback:position};
  }
  return null;
}
export function paintHighlights(index,layers,marks,version){
  const byDoc=new Map(), byPosition=new Map();
  for(const mark of marks){
    if(!mark.Quote||mark.ContentVersion!==version)continue;
    if(!byPosition.has(mark.Position))byPosition.set(mark.Position,[]);
    byPosition.get(mark.Position).push(mark);
  }
  for(const layer of layers){
    const {root,position,wholeDocument}=layer,doc=root.ownerDocument,win=doc.defaultView;
    if(!win?.CSS?.highlights||!win.Highlight)continue;
    if(!byDoc.has(doc))byDoc.set(doc,Object.fromEntries(Object.keys(highlightColors).map(color=>[color,new win.Highlight()])));
    for(const mark of (wholeDocument?Array.from(byPosition.values()).flat():byPosition.get(position)||[])){
      const range=textRange(root,mark.Quote,mark.Offset);
      if(range)byDoc.get(doc)[Object.hasOwn(highlightColors,mark.Color)?mark.Color:'gold'].add(range);
    }
  }
  for(const [doc,highlights] of byDoc){
    if(!index.has(doc)){
      const style=doc.createElement('style');
      style.textContent=Object.entries(highlightPalette).map(([key,color])=>'::highlight(wb-'+key+'){background:'+color+'}').join('');
      doc.head.append(style);index.set(doc,style);
    }
    for(const [key,highlight] of Object.entries(highlights))doc.defaultView.CSS.highlights.set('wb-'+key,highlight);
  }
  for(const [doc,style] of index)if(!byDoc.has(doc)){
    for(const key of Object.keys(highlightColors))doc.defaultView?.CSS?.highlights?.delete('wb-'+key);
    style.remove();index.delete(doc);
  }
}
export function watchPDFLayers(container,update,signal){
  const connected=new WeakSet();
  const attach=async frame=>{
    const app=frame?.contentWindow?.PDFViewerApplication;
    if(!app||connected.has(app))return;
    connected.add(app);
    try { await app.initializedPromise; } catch { return; }
    if(signal.aborted||!container.contains(frame))return;
    for(const name of ['textlayerrendered','pagesdestroy']){
      app.eventBus.on(name,update);
      signal.addEventListener('abort',()=>app.eventBus.off(name,update),{once:true});
    }
    update();
  };
  document.addEventListener('webviewerloaded',event=>{
    const frame=Array.from(container.querySelectorAll('iframe')).find(f=>f.contentWindow===event.detail?.source);
    if(frame)void attach(frame);
  },{signal});
  for(const frame of container.querySelectorAll('iframe'))void attach(frame);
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
export const touchModes = {swipe:'滑动翻页',edges:'点击两侧翻页',reverse:'点击两侧反向翻页',custom:'自定义点击区',none:'关闭附加手势'};
export function paperStyle(selector,theme,margin){
  const color=(k,fallback)=>{const v=localStorage.getItem(k);return /^#[0-9a-f]{6}$/i.test(v)?v:fallback;};
  const palette={custom:[color('wb-bg','#f5ebd5'),color('wb-ink','#372c20')],warm:['#f5ebd5','#372c20'],green:['#e2efdf','#253e2d'],night:['#17221f','#d3dfd5']}[theme];
  const space=[8,16,24,32].includes(+margin)?'padding-inline:'+Number(margin)+'px!important;':'';
  const colors=Array.isArray(palette)?'background:'+palette[0]+'!important;color:'+palette[1]+'!important;':'';
  return colors||space?selector+'{'+colors+space+'}':'';
}
export const touchEdgeSizes={10:'两侧各 10%',15:'两侧各 15%',20:'两侧各 20%',25:'两侧各 25%',30:'两侧各 30%',35:'两侧各 35%'};
export const touchEdgeActions={previous:'上一页',next:'下一页',none:'不操作'};
export function touchEdgeSetting(side){
  if(side==='size'){
    const size=localStorage.getItem('wb-turn-size');
    return Object.hasOwn(touchEdgeSizes,size)?size:'25';
  }
  const value=localStorage.getItem('wb-turn-'+side);
  return Object.hasOwn(touchEdgeActions,value)?value:side==='left'?'previous':'next';
}
export function saveTouchEdge(side,value){
  const options=side==='size'?touchEdgeSizes:touchEdgeActions;
  if(['size','left','right'].includes(side)&&Object.hasOwn(options,value))localStorage.setItem('wb-turn-'+side,value);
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
    const end=Array.from(e.changedTouches).find(t=>t.identifier===first.identifier);if(!end)return;
    const dx=end.clientX-first.clientX,dy=end.clientY-first.clientY;
    const mode=localStorage.getItem('wb-turn')||'swipe';
    if(mode==='swipe'&&swipe&&Math.abs(dx)>72&&Math.abs(dy)<35)turn(dx<0);
    if(!['edges','reverse','custom'].includes(mode)||Math.hypot(dx,dy)>12)return;
    const box=root.nodeType===9?{left:0,width:doc.defaultView.innerWidth}:root.getBoundingClientRect();
    if(box.width<=0)return;
    const ratio=(end.clientX-box.left)/box.width;
    if(ratio<0||ratio>1)return;
    const size=Number(touchEdgeSetting('size'))/100;
    const side=ratio<size?'left':ratio>1-size?'right':'';
    if(!side)return;
    const action=mode==='custom'?touchEdgeSetting(side):
      (side==='right')!==(mode==='reverse')?'next':'previous';
    if(action!=='none')turn(action==='next');
  },options);
}

// Fetch the next chapter only after the engine finishes the current one.
let narration;
export function stopNarration(send){
  narration?.abort();narration=null;readAloud('',send);
}
export function narrationBookmark(key,version){
  if(!key || !version)return null;
  try {
    const saved=JSON.parse(localStorage.getItem(key));
    return saved?.version===version && Number.isInteger(saved.index) && saved.index>=0 &&
      Number.isInteger(saved.offset) && saved.offset>=0 && typeof saved.fingerprint==='string' ? saved : null;
  } catch {return null;}
}
function narrationPart(text,pos,limit){
  let end=Math.min(pos+limit,text.length);
  const newline=text.indexOf('\n',pos);
  if(newline>=pos && newline<end)end=newline+1;
  else if(end<text.length){
    const split=text.slice(pos,end).search(/[。！？.!?\n][^。！？.!?\n]*$/);
    if(split>=30)end=pos+split+1;
    if(/[\uD800-\uDBFF]/.test(text[end-1]))end--;
  }
  return end;
}

function backgroundCursor(send,key,version){
  return new Promise(resolve=>{
    const request=crypto.getRandomValues(new Uint32Array(4)).join('-');
    const finish=cursor=>{clearTimeout(timer);window.removeEventListener('wb:narrationBookmark',result);resolve(cursor);};
    const result=e=>{if(e.detail.request===request)finish(e.detail.cursor);};
    const timer=setTimeout(()=>finish(null),1500);
    window.addEventListener('wb:narrationBookmark',result);
    send('narrationBookmark',{request,key,version});
  });
}

export async function backgroundNarrate(source,start,send,rate,{key,version,active=()=>true}){
  if(!source || !key || !version)throw Error('找不到可朗读的正文或文件版本');
  const saved=await backgroundCursor(send,key,version);
  const first=Number.isInteger(saved?.index)&&saved.index<source.titles.length&&saved.index>=0?saved.index:start;
  const parts=[];
  let chars=0,tail=null;
  outer:for(let index=first;index<source.titles.length;index++){
    if(!active())return;
    if(index-first>=16){tail={index,offset:0,fingerprint:'0'};break;}
    const text=await source.sectionText(index);
    if(!active())return;
    const offset=index===saved?.index && Number.isInteger(saved.offset) && saved.offset>=0 && saved.offset<=text.length &&
      saved.fingerprint===String(textFingerprint(text,saved.offset)) ? saved.offset : 0;
    for(let pos=offset;pos<text.length;){
      const end=narrationPart(text,pos,1400),part=text.slice(pos,end).trim();
      if(part){
        const cursor={index,offset:pos,fingerprint:String(textFingerprint(text,pos))};
        if(parts.length>=350 || chars+part.length>80000){tail=cursor;break outer;}
        parts.push({...cursor,text:part});chars+=part.length;
      }
      pos=end;
    }
  }
  if(!parts.length)throw Error('当前位置没有可朗读的正文');
  if(active())send('narrationQueue',{key,version,rate,parts,tail});
}

export async function narrate(source,start,move,send,rate,failed,{key,version,resume=false}={}){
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
  const restored=resume?narrationBookmark(key,version):null;
  const first=restored?.index<source.titles.length ? restored.index : start;
  function checkpoint(index,offset,text) {
    try {
      if(key && version)localStorage.setItem(key,JSON.stringify({version,index,offset,fingerprint:String(textFingerprint(text,offset))}));
    } catch { /* Continue reading if local storage is full. */ }
  }
  try {
    for(let index=first;index<source.titles.length;index++){
      const text=await source.sectionText(index);signal.throwIfAborted();
      if(!text.trim())continue;
      if(index!==start)await move(index);
      const offset=index===restored?.index && restored.offset<=text.length &&
        restored.fingerprint===String(textFingerprint(text,restored.offset)) ? restored.offset : 0;
      for(let pos=offset;pos<text.length;){
        signal.throwIfAborted();
        const end=narrationPart(text,pos,send?1400:220);
        const part=text.slice(pos,end).trim();
        if(part){
          checkpoint(index,pos,text);
          await say(part);
          signal.throwIfAborted();
        }
        pos=end;
        checkpoint(index,pos,text);
      }
    }
    try {if(key && version)localStorage.removeItem(key);} catch {}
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

// Browser brightness applies to the reading surface and leaves the controls legible.
export const readerBrightnessKey='wb-reader-brightness';
export function readerBrightness(value){
  const n=Number(value);
  return value==null||!Number.isFinite(n)?100:Math.max(25,Math.min(100,Math.round(n)));
}

export const pdfDisplayModes={auto:'自动缩放','page-fit':'适合整页','page-width':'适合页宽','page-actual':'实际大小'};
const pdfDisplayKey='wb-pdf-display';
export function pdfDisplayMode(){
  const value=localStorage.getItem(pdfDisplayKey);
  return Object.hasOwn(pdfDisplayModes,value)?value:'auto';
}
export function setPDFDisplay(app,value,persist=true){
  if(!Object.hasOwn(pdfDisplayModes,value))return;
  if(persist)localStorage.setItem(pdfDisplayKey,value);
  if(app?.pdfDocument && app.pdfViewer)app.pdfViewer.currentScaleValue=value;
}
export function restorePDFDisplay(app){
  if(localStorage.getItem(pdfDisplayKey)!=null)setPDFDisplay(app,pdfDisplayMode(),false);
}
