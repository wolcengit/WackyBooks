<script setup>
import { fontStyle, importFont, forgetFont, narrate, stopNarration, backgroundNarrate, narrationBookmark, paperThemes, touchModes, touchEdgeSizes, touchEdgeActions, touchEdgeSetting, saveTouchEdge, paperStyle, touchPaging, textRange,annotationSelection,chapterTextLayers,highlightColors,highlightPalette,paintHighlights,pdfTextLayers,watchPDFLayers,readerBrightness,readerBrightnessKey,pdfDisplayMode,pdfDisplayModes,setPDFDisplay,searchSections,searchPDF,notesText,saveText,readAloud } from '../lib/readingTools.js';
import { clock } from '../composables/useAudio.js';
import { autoScrollRate, autoScrollRateKey, autoScrollRates, startAutoScroll } from '../lib/autoScroll.js';
import { computed, onMounted, onUnmounted, ref, watch } from 'vue';
import { Bookmark, Share2 } from '@lucide/vue';
import { client, listen, send } from '../platform/index.js';
import { useAppContext } from '../context.js';
import { videoFormats, imageFormats } from '../lib/media.js';
const { session, reader, audio } = useAppContext();
const { item } = defineProps({ item: Object });
const prefetchNext=reader.prefetchNext;
const canSpeak=!!window.speechSynthesis;
const reading = !videoFormats.includes(item.Format) && !imageFormats.includes(item.Format);
const videoHistory=ref(null);
const dialog = ref(null), marks = ref([]), quote = ref(''), note = ref(''), query = ref(''), error = ref(''), color = ref('gold');
const highlights = new Map();
const api = '/api/annotations?id=' + item.ID;
const owner = session.identity.value || {};
const storageKey = 'wackybooks:shelf:' + owner.readerKey + ':book-' + item.ID;
const speechKey=storageKey+':narration-online';
const canResumeSpeech=ref(false);
const line = ref(Number(localStorage.getItem('wb-line')) || 0);
const font = ref(localStorage.getItem('wb-font') || '');
function documents() {
  const docs = [document];
  for (const doc of docs) for (const frame of doc.querySelectorAll('.reader iframe, body iframe')) {
    try { if (frame.contentDocument && !docs.includes(frame.contentDocument)) docs.push(frame.contentDocument); } catch {}
  }
  return docs;
}
const screenBrightness=ref(readerBrightness(localStorage.getItem(readerBrightnessKey)));
const pdfDisplay=ref(pdfDisplayMode());
const nativeBrightness=computed(()=>client.capabilities>0&&Number.isFinite(client.brightness));
function applyBrightness(){
  const el=document.querySelector('.reader');
  if(!el)return;
  if(reading&&!nativeBrightness.value&&screenBrightness.value<100)
    el.style.setProperty('--reader-content-filter','brightness('+screenBrightness.value/100+')');
  else el.style.removeProperty('--reader-content-filter');
}
function setBrightness(value){
  if(nativeBrightness.value)send('preferences',{brightness:value>0?value/100:-1});
  else{
    screenBrightness.value=readerBrightness(value);
    localStorage.setItem(readerBrightnessKey,screenBrightness.value);
    applyBrightness();
  }
}
function changePDFDisplay(value){
  pdfDisplay.value=value;
  setPDFDisplay(document.querySelector('.reader iframe[title="PDF 阅读器"]')?.contentWindow?.PDFViewerApplication,value);
}
watch(nativeBrightness,applyBrightness);
const gestures = new AbortController();
const installed = new WeakSet();
const touchSize=ref(touchEdgeSetting('size')),touchLeft=ref(touchEdgeSetting('left')),touchRight=ref(touchEdgeSetting('right'));
watch([touchSize,touchLeft,touchRight],([size,left,right])=>{saveTouchEdge('size',size);saveTouchEdge('left',left);saveTouchEdge('right',right);});
const paper=ref(localStorage.getItem('wb-paper')||'auto'),margin=ref(Number(localStorage.getItem('wb-margin'))||0),gesture=ref(localStorage.getItem('wb-turn')||'swipe');
watch([paper,margin,gesture],()=>{
  localStorage.setItem('wb-paper',paper.value);localStorage.setItem('wb-margin',margin.value);localStorage.setItem('wb-turn',gesture.value);decorate();
});
function gesturesFor(doc) {
  const pdf=item.Format==='pdf';
  const root=pdf?doc.querySelector('#viewerContainer'):doc===document?doc.querySelector('.reader'):doc;
  if (!root || installed.has(root) || !reading)return;
  installed.add(root);
  touchPaging(root,gestures.signal,turn,!pdf && !reader.paginatedBook.value && (!!client.capabilities || localStorage.getItem('wb-turn')==='swipe'));
}
function annotationLayers(mark) {
  if(!mark)return [];
  if(item.Format==='pdf')return pdfTextLayers(document.querySelector('.reader iframe[title="PDF 阅读器"]')?.contentDocument);
  const layers=chapterTextLayers(reader.annotationFrame,[mark.Position,mark.Position-1,mark.Position+1,...marks.value.map(m=>m.Position)],item.Format);
  const root=document.querySelector('.reader :is(.markdown-reader,.config-reader,.file-table table)');
  if(root)layers.push({root,position:mark.Position});
  return layers;
}
function decorate() {
  const mark=reader.mark();
  for(const doc of documents()) {
    gesturesFor(doc);
    if(item.Format==='pdf')continue;
    const root=doc===document?doc.querySelector('.markdown-reader,.config-reader'):doc.body;
    if(!root||!doc.head)continue;
    let style=doc.getElementById('wb-reading-style');
    if(!style){style=doc.createElement('style');style.id='wb-reading-style';doc.head.append(style);}
    const target=doc===document?'.markdown-reader,.config-reader':'body';
    style.textContent=`:is(${target}) :is(p,pre,li,blockquote),:is(${target}){${line.value?'line-height:'+line.value+' !important;':''}${fontStyle(doc,font.value)}}`+
      paperStyle(target,paper.value,margin.value);
  }
  paintHighlights(highlights,annotationLayers(mark),marks.value,mark?.ContentVersion);
}
function cache() {
  try { localStorage.setItem(storageKey, JSON.stringify({ ...JSON.parse(localStorage.getItem(storageKey) || '{}'), marks:marks.value })); } catch {}
}
async function load() {
  if (!reading || !owner?.readerExtras || !session.sync.supported()) return;
  try {
    const data = await (await session.api(api)).json();
    if (owner !== session.identity.value) return;
    marks.value = data.map(m => ({...m, ID:item.ID}));cache();decorate();
  } catch (e) { error.value = e.message; }
}
const conflictNote=ref(null), editing=ref(null), filter=ref(''), history=ref([]), hits=ref([]), nextHit=ref(null), busy=ref(false), speed=ref(1);
const visible=computed(()=>marks.value.filter(m=>[m.Note,m.Quote].join(' ').toLowerCase().includes(filter.value.toLowerCase())));
const nativeSend=()=>client.capabilities>=3?send:null;
let offset=0, selectedPosition, search,stopAuto;
const auto=ref(false), scrollSpeed=ref(autoScrollRate(localStorage.getItem(autoScrollRateKey)));
watch(scrollSpeed,value=>localStorage.setItem(autoScrollRateKey,String(autoScrollRate(value))));
const pdfReader=()=>document.querySelector('.reader iframe[title="PDF 阅读器"]')?.contentWindow?.PDFViewerApplication;
const scrollContainer=()=>reader.textReader.value||reader.chmReader.value;
function scroll(){
  if(stopAuto){stopAuto();return;}
  auto.value=true;
  dialog.value.close();
  stopAuto=startAutoScroll({
    container:scrollContainer,
    paused:()=>dialog.value?.open || reader.previewBusy.value,
    canTurn:()=>!!(pdfReader()?.pagesCount || reader.csvPageCount.value || reader.pageCount.value),
    atEnd:()=>{
      const pdf=pdfReader();
      if(pdf?.pagesCount)return pdf.page>=pdf.pagesCount;
      const size=reader.csvPageCount.value || (scrollContainer()?reader.pageCount.value:0);
      return size ? reader.position.value>=size-1 : reader.reachedEnd.value;
    },
    advance:()=>turn(true),
    rate:()=>scrollSpeed.value,
    stopped:()=>{stopAuto=undefined;auto.value=false;},
  });
}
const custom=ref(localStorage.getItem('wb-custom-font')),picker=ref(null);
const background=ref(localStorage.getItem('wb-bg')||'#f5ebd5'),ink=ref(localStorage.getItem('wb-ink')||'#372c20');
watch([background,ink],()=>{localStorage.setItem('wb-bg',background.value);localStorage.setItem('wb-ink',ink.value);decorate();});
async function typeface(event){
  try{
    if(event){const file=event.target.files[0];event.target.value='';if(!file)return;await importFont(file);}
    else await forgetFont();
    custom.value=localStorage.getItem('wb-custom-font');font.value=localStorage.getItem('wb-font')||'';decorate();
  }catch(e){error.value='无法设置字体。'+e.message;}
}
function continuous(resume=false){
  const source=reader.sections();if(!source)return;
  const start=item.Format==='txt' && source.frame?0:reader.position.value;
  audio.pause();dialog.value.close();
  narrate(source,start,reader.setPage,nativeSend(),speed.value,message=>session.notice.value=message,
    {key:speechKey,version:reader.mark()?.ContentVersion,resume});
}
const preparingSpeech=ref(false);
let readingHere=true;
async function backgroundSpeech(){
  const source=reader.sections();if(!source || preparingSpeech.value)return;
  const start=item.Format==='txt' && source.frame ? 0 : reader.position.value;
  audio.pause();stopNarration(nativeSend());preparingSpeech.value=true;
  try{
    await backgroundNarrate(source,start,send,speed.value,
      {key:speechKey,version:reader.mark()?.ContentVersion,active:()=>readingHere});
    if(readingHere)dialog.value?.close();
  }catch(e){if(readingHere)error.value=e.message;}
  finally{preparingSpeech.value=false;}
}
function speak(){
  stopNarration(nativeSend());
  const docs=documents();
  const content=quote.value || reader.textReader.value?.innerText || reader.chmReader.value?.innerText || docs.slice(1).map(d=>d.body?.innerText).filter(Boolean).join(' ');
  if(!content){error.value='请先选择要朗读的文字';return;}
  audio.pause();readAloud(content,nativeSend(),speed.value);dialog.value.close();
}
function exportMarks(ext){saveText((item.Title||'书签')+'.'+ext,notesText(item.Title,visible.value,ext==='md'),nativeSend());}
async function loadHistory(){
  try {history.value=await (await session.api('/api/progress?kind=book&history=1&id='+item.ID)).json();if(!history.value.length)error.value='尚无历史进度';}
  catch(e){error.value=e.message;}
}
function edit(m){conflictNote.value=null;editing.value=m;quote.value=m.Quote;note.value=m.Note;color.value=m.Color||'gold';offset=m.Offset||0;selectedPosition=undefined;dialog.value.scrollTop=0;}
function relocate(m) {
  const target=reader.mark();
  if(!target || !confirm('将此笔记移到新版当前位置？摘录和笔记正文会保留。'))return;
  edit({...m,Position:target.Position,Locator:target.Locator,ContentVersion:target.ContentVersion,Offset:0});
  change();
}
function show() {
  canResumeSpeech.value=!!narrationBookmark(speechKey,reader.mark()?.ContentVersion);
  editing.value=conflictNote.value=null;history.value=[];hits.value=[];nextHit.value=null;filter.value='';
  const mark=reader.mark(),selected=annotationSelection(annotationLayers(mark),mark?.Position);
  offset=selected?.Offset||0;selectedPosition=selected?.Position;
  quote.value=selected?.Quote||'';color.value='gold';
  note.value = error.value = '';dialog.value.showModal();load();
}
async function change(deleted, copy=false) {
  const mark = reader.mark();
  if (!mark) { error.value = '请等待书籍加载完成'; return; }
  const id=()=>Array.from(crypto.getRandomValues(new Uint32Array(4))).join('-');
  const data = deleted ? { UID:deleted.UID,Revision:deleted.Revision, Delete:true } : { ...(editing.value||mark), UID:copy?id():editing.value?.UID||id(), Quote:quote.value, Note:note.value, Color:color.value,Offset:offset };
  if(!deleted&&!editing.value&&selectedPosition!=null&&selectedPosition!==mark.Position){
    data.Position=selectedPosition;
    delete data.Locator;
  }
  if(copy)data.Revision=0;
  Object.assign(data,{MutationID:id(),ReaderKey:owner.readerKey});
  try { await session.api(api,'POST',data);conflictNote.value=null;note.value=quote.value='';editing.value=null;offset=0;selectedPosition=undefined;await load(); }
  catch (e) { error.value = e.message;conflictNote.value=e.status===409 ? {remote:e.current,deleted} : null; }
}
async function find(more=false) {
  const term=query.value.trim();
  if(!term)return;
  if(item.Format==='pdf'){
    dialog.value.close();
    if(!searchPDF(document.querySelector('.reader iframe[title="PDF 阅读器"]'),term)){
      error.value='请等待 PDF 加载完成';dialog.value.showModal();
    }
    return;
  }
  const source=reader.sections();
  if(source){
    search?.abort();const token=search=new AbortController();busy.value=true;error.value='';
    try {
      const batch=await searchSections(term,source.titles.length,source.sectionText,token.signal,more?nextHit.value:undefined);
      hits.value=batch.hits;nextHit.value=batch.next;
      if(!hits.value.length)error.value='正文中没有匹配结果';
    }
    catch(e){if(!token.signal.aborted)error.value=e.message;}
    finally {if(search===token)busy.value=false;}
    return;
  }
  hits.value=[];nextHit.value=null;error.value='此文件没有可检索的正文';
}
async function locate(hit){
  const source=reader.sections();if(!source)return;
  dialog.value.close();reader.markNavigation();
  if(source.open)source.open(hit.index);else if(item.Format!=='txt'||!source.frame)reader.setPage(hit.index);
  for(let attempt=0;attempt<40;attempt++){
    await new Promise(resolve=>setTimeout(resolve,75));
    if(search?.signal.aborted||!dialog.value)return;
    const root=source.frame?source.frame(hit.index)?.body:source.root?.()||reader.textReader.value||reader.chmReader.value;
    if(!root || (!source.frame && reader.position.value!==hit.index))continue;
    const r=textRange(root,hit.quote,hit.offset);if(!r)continue;
    if(source.locate)source.locate(hit.index,r);else if(source.root)r.startContainer.parentElement?.scrollIntoView({block:'center'});else root.scrollTop+=r.getBoundingClientRect().top-root.getBoundingClientRect().top-70;
    const sel=root.ownerDocument.getSelection();sel.removeAllRanges();sel.addRange(r);return;
  }
  session.notice.value='已打开对应章节，请在章节内查找';
}
function turn(forward) {
  if (!reading || dialog.value?.open) return;
  const pdf = pdfReader();
  if (pdf) pdf.page = Math.min(pdf.pagesCount, Math.max(1,pdf.page+(forward?1:-1)));
  else if (reader.csvPageCount.value) reader.changeCsvPage(Math.min(reader.csvPageCount.value-1,Math.max(0,reader.position.value+(forward?1:-1))));
  else if (reader.pageCount.value) reader.turnProse(forward);
  else reader.textReader.value?.scrollBy(0,reader.textReader.value.clientHeight*(forward ? .86 : -.86));
}
listen('previous',()=>turn(false));listen('next',()=>turn(true));
let timer;
function schedule() { clearTimeout(timer);timer=setTimeout(decorate,350); }
watch([reader.previewBusy,reader.position,reader.pageCount,reader.pdfStart],schedule);
watch([line,font],()=>{ localStorage.setItem('wb-line',line.value);localStorage.setItem('wb-font',font.value);decorate(); });
onMounted(()=>{
  send('reading',{value:reading});applyBrightness();load();document.addEventListener('load',schedule,true);
  const host=document.querySelector('.reader');
  if(item.Format==='pdf'&&host)watchPDFLayers(host,schedule,gestures.signal);
});
window.addEventListener('wb:locatorFallback',()=>{session.notice.value='原定位已失效，已按章节或页码恢复';},{signal:gestures.signal});
onUnmounted(()=>{readingHere=false;stopAuto?.();search?.abort();if(reading)stopNarration(nativeSend());gestures.abort();paintHighlights(highlights,[],[]);send('reading',{value:false});clearTimeout(timer);document.removeEventListener('load',schedule,true);document.getElementById('wb-reading-style')?.remove();document.querySelector('.reader')?.style.removeProperty('--reader-content-filter');});
function nativeVideo() {
  reader.handoffVideo();audio.pause();
  const state=reader.videoState.value;
  send('video',{id:item.ID,format:item.Format,position:reader.progress.value===100?0:reader.position.value,subtitle:state.bitmap?'':state.subtitleID,bitmap:state.bitmap?state.subtitleID:'',delay:state.delay,
    tone:state.tone?state.hdr:'',duration:state.duration,audio:state.audioID,
    mode:reader.compatibleVideo.value||state.bitmap||state.tone?'1':state.mode==='无损转封装'?'remux':state.mode==='音频转码'?'audio':''});
}
listen('videoState',s=>{if(s.id===item.ID){if(s.error){session.notice.value=s.error;if(s.fallback)reader.fallbackVideo();}else reader.nativePosition(s);}});
</script>
<template>
  <button v-if="client.capabilities" aria-label="分享书库链接" title="分享书库链接" @click="send('share',{httpsLink:owner.offlineSync>=2})"><Share2 :size="17" /></button>
  <button v-if="client.capabilities && videoFormats.includes(item.Format)" @click="nativeVideo">原生播放</button>
  <template v-if="videoFormats.includes(item.Format) && owner.offlineSync && session.sync.supported()">
    <button @click="history=[];error='';videoHistory.showModal();loadHistory()">观看历史</button>
    <dialog class="marks" ref="videoHistory"><header><h2>观看历史</h2><button @click="videoHistory.close()">关闭</button></header>
      <p v-if="error">{{ error }}</p>
      <button class="jump" v-for="h in history" :key="h.Revision" @click="reader.seekVideo(h.Position);videoHistory.close()">{{ clock(h.Position) }} · {{ new Date(h.Opened).toLocaleString() }} · {{ h.Device }}</button>
    </dialog>
  </template>
  <button v-if="reading && owner.readerExtras && session.sync.supported()" title="书签、笔记与阅读设置" aria-label="书签、笔记与阅读设置" @mousedown.prevent @click="show"><Bookmark :size="17" /></button>
  <dialog ref="dialog" class="marks" @click.self="dialog.close()">
    <header><h2>书签与笔记</h2><button aria-label="关闭" @click="dialog.close()">关闭</button></header>
    <form @submit.prevent="find()"><input v-model="query" @input="search?.abort(); hits=[]; nextHit=null" placeholder="查找正文" type="search"><button>查找</button></form>
    <p v-if="busy">正在搜索正文… <button @click="search?.abort()">停止</button></p>
    <div class="results" v-if="hits.length"><small>本批 {{ hits.length }} 处</small>
      <button class="jump" v-for="h in hits" :key="h.index+'-'+h.offset" @click="locate(h)">{{ h.index+1 }} · {{ h.snippet }}</button>
      <button v-if="nextHit" :disabled="busy" @click="find(true)">继续搜索</button>
    </div>
    <section class="wrap"><select v-model.number="speed" aria-label="朗读速度"><option v-for="n in [0.5,1,1.5,2]" :key="n" :value="n">{{ n }}×</option></select>
      <button v-if="client.capabilities>=3 || canSpeak" @click="speak">朗读</button><button v-if="(client.narration || !client.capabilities && canSpeak) && reader.sections()" @click="continuous()">从本章连续朗读</button>
      <button v-if="client.backgroundNarration && reader.sections()" :disabled="preparingSpeech" @click="backgroundSpeech">{{ preparingSpeech ? '正在准备朗读…' : '后台朗读或继续' }}</button>
      <button v-if="client.backgroundNarration" @click="send('narrationStop')">停止后台朗读</button>
      <button v-if="canResumeSpeech && (client.narration || !client.capabilities && canSpeak) && reader.sections()" @click="continuous(true)">继续上次朗读</button><button v-if="client.capabilities>=3 || canSpeak" @click="stopNarration(nativeSend())">停止朗读</button>
      <select v-model.number="scrollSpeed" aria-label="自动翻阅速度"><option v-for="(label,value) in autoScrollRates" :key="value" :value="Number(value)">{{ label }}</option></select>
      <button @click="scroll">{{ auto?'停止自动翻阅':'自动翻阅' }}</button>
    </section>
    <section class="wrap">
      <label>{{ nativeBrightness?'屏幕亮度':'阅读区亮度' }}
        <input type="range" :min="nativeBrightness?0:25" max="100"
          :value="nativeBrightness?Math.max(0,Math.round(client.brightness*100)):screenBrightness"
          @change="setBrightness(Number($event.target.value))">
      </label>
      <button @click="setBrightness(nativeBrightness?0:100)">{{ nativeBrightness?'跟随系统':'恢复默认亮度' }}</button>
      <select v-if="item.Format==='pdf'" aria-label="PDF 显示方式" :value="pdfDisplay" @change="changePDFDisplay($event.target.value)">
        <option v-for="(label,key) in pdfDisplayModes" :key="key" :value="key">{{ label }}</option>
      </select>
    </section>
    <section v-if="item.Format !== 'pdf'">
      <select v-model="font" aria-label="字体"><option value="">默认字体</option><option value="serif">衬线</option><option value="sans-serif">无衬线</option><option value="monospace">等宽</option><option v-if="custom" value="WBLocal">{{ custom }}</option></select>
      <select v-model.number="line" aria-label="行距"><option :value="0">默认行距</option><option v-for="n in [1.4,1.7,2,2.4]" :key="n" :value="n">{{ n }} 倍行距</option></select>
    </section>
    <section v-if="item.Format!=='pdf'" class="wrap">
      <template v-if="!client.capabilities || client.fontPicker">
        <input hidden ref="picker" type="file" accept=".ttf,.otf,.woff,.woff2" @change="typeface">
        <button @click="picker.click()">导入字体</button><button v-if="custom" @click="typeface()">移除字体</button>
      </template>
      <label v-if="['epub','chm'].includes(item.Format) || reader.configPreview.value?.chunked">
        <input v-model="prefetchNext" type="checkbox"> 预取下一章
      </label>
      <select v-model="paper" aria-label="阅读主题"><option v-for="(name,key) in paperThemes" :value="key" :key="key">{{ name }}</option></select>
      <template v-if="paper==='custom'"><label>背景 <input type="color" v-model="background"></label><label>文字 <input type="color" v-model="ink"></label></template>
      <select v-model.number="margin" aria-label="左右边距"><option :value="0">默认边距</option><option v-for="v in [8,16,24,32]" :key="v" :value="v">{{ v }} px</option></select>

    </section>
    <section class="wrap">
      <select v-model="gesture" aria-label="翻页手势"><option v-for="(name,key) in touchModes" :value="key" :key="key">{{ name }}</option></select>
      <select v-if="['edges','reverse','custom'].includes(gesture)" v-model="touchSize" aria-label="点击区宽度">
        <option v-for="(label,key) in touchEdgeSizes" :value="key" :key="key">{{ label }}</option>
      </select>
      <template v-if="gesture==='custom'">
        <label>左侧动作 <select v-model="touchLeft"><option v-for="(label,key) in touchEdgeActions" :value="key" :key="key">{{ label }}</option></select></label>
        <label>右侧动作 <select v-model="touchRight"><option v-for="(label,key) in touchEdgeActions" :value="key" :key="key">{{ label }}</option></select></label>
      </template>
    </section>
    <textarea v-model="quote" placeholder="选中文字后打开，或输入摘录" maxlength="1000" />
    <textarea v-model="note" placeholder="写下想法，留空可保存为书签" maxlength="2500" />
    <section><select v-model="color" aria-label="高亮颜色"><option v-for="(label,key) in highlightColors" :key="key" :value="key">{{ label }}</option></select>
      <button class="primary" @click="change()">{{ editing ? '保存修改' : note || quote ? '保存笔记' : '添加书签' }}</button></section>
    <p v-if="error" role="alert">{{ error }}</p>
    <div v-if="conflictNote">
      <p>服务器 · {{ conflictNote.remote?.Note || conflictNote.remote?.Quote || (conflictNote.remote?.UID?'书签':'已删除或无正文') }}</p>
      <button v-if="!conflictNote.deleted" @click="change(undefined,true)">另存本机副本</button>
      <button @click="show()">使用服务器记录</button>
    </div>
    <section class="wrap"><button v-if="owner.offlineSync" @click="loadHistory">进度历史</button><button v-if="marks.length" @click="exportMarks('md')">导出 Markdown</button><button v-if="marks.length" @click="exportMarks('txt')">导出 TXT</button></section>
    <div v-if="history.length" class="results"><button class="jump" v-for="h in history" :key="h.Revision" @click="reader.jump({...h,ID:item.ID});dialog.close()">{{ new Date(h.Opened).toLocaleString() }} · {{ h.Device }} · 位置 {{ h.Position+1 }}</button></div>
    <input v-if="marks.length" v-model="filter" type="search" placeholder="搜索笔记和摘录">
    <article v-for="m in visible" :key="m.UID">
      <button class="jump" :disabled="m.ContentVersion !== reader.mark()?.ContentVersion" @click="reader.jump(m);dialog.close()">
        <small>位置 {{ m.Position+1 }}{{ m.ContentVersion !== reader.mark()?.ContentVersion ? ' · 旧版本' : '' }}</small>
        <span v-if="m.Quote" :style="{background:highlightPalette[m.Color]}">{{ m.Quote }}</span>{{ m.Note }}
      </button><button v-if="m.ContentVersion===reader.mark()?.ContentVersion" @click="edit(m)">编辑</button>
      <button v-else-if="reader.mark()" @click="relocate(m)">移到当前位置</button>
      <button @click="change(m)">删除</button>
    </article>
  </dialog>
</template>
<style scoped>
.wrap{flex-wrap:wrap}.wrap label{display:flex;align-items:center;gap:4px}.wrap input[type=color]{width:42px;padding:3px;height:36px}.results{max-height:26dvh;overflow:auto}.results button{margin:3px 0}.marks{width:min(440px,94vw);max-height:85dvh;padding:20px;border-radius:16px;background:var(--panel);color:inherit;overflow:auto;margin:auto}
header,form,section,article{display:flex;align-items:center;justify-content:space-between;gap:8px;margin:8px 0}h2{font-size:18px}button,select,input,textarea{padding:8px;border:1px solid var(--line);border-radius:8px;min-width:0;color:inherit;background:var(--paper)}textarea,input,.jump{width:100%;font-size:15px}.jump{text-align:left;display:block;overflow-wrap:anywhere}.jump span,small{display:block}button:not(.jump){flex:none}.primary{background:var(--accent);color:var(--panel)}small{color:var(--muted)}
</style>
