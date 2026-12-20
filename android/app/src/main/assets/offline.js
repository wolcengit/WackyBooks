import { restoreTextPosition, scrollLocator, sectionProgress, visibleTextPosition, fontStyle, importFont, forgetFont, narrate, stopNarration, backgroundNarrate, narrationBookmark, paperThemes, touchModes, touchEdgeSizes, touchEdgeActions, touchEdgeSetting, saveTouchEdge, paperStyle, touchPaging, textRange, annotationSelection, chapterTextLayers, highlightColors, paintHighlights, pdfTextLayers, watchPDFLayers, pdfDisplayMode, pdfDisplayModes, restorePDFDisplay, setPDFDisplay, searchSections, searchPDF, notesText, saveText, readAloud } from './readingTools.js';
import { zoomText } from './readerZoom.js';
import { autoScrollRate, autoScrollRateKey, autoScrollRates, startAutoScroll } from './autoScroll.js';
const host = window.OfflineHost;
const send = (action, data={}) => host.postMessage(JSON.stringify({action,...data}));
const audio = (action, data={}) => send('audio',{command:{action,...data}});
const $ = q => document.querySelector(q);
const main=$('main'), footer=$('footer'), tools=$('#tools'), back=$('#back'), title=$('strong');
const read = (k,def=null) => {try {return JSON.parse(localStorage.getItem(k) ?? 'null') ?? def;} catch {return def;}};
const write = (key,value) => {try {localStorage.setItem(key,JSON.stringify(value));} catch {title.textContent='本机空间不足，无法保存记录';}};
const uuid=()=>[...crypto.getRandomValues(new Uint32Array(4))].join('-');
const node=(tag,text='',className='')=>Object.assign(document.createElement(tag),{textContent:text,className});
const button=(text,onclick,cls)=>Object.assign(node('button',text,cls),{onclick});
const size=n=>n<1048576?Math.ceil(n/1024)+' KB':n>1073741824?(n/1073741824).toFixed(1)+' GB':(n/1048576).toFixed(1)+' MB';
const clock=n=>Math.floor(n/60)+':'+String(Math.floor(n%60)).padStart(2,'0');
const storeKey=e=>'wackybooks:shelf:'+e.reader+':'+e.key;
const progressKey=e=>e.kind==='local'?storeKey(e)+':position':'wackybooks:progress:'+e.reader+':offline-'+e.key;
const prefs=e=>({favorite:e.favorite,tags:e.tags||[],marks:e.marks||[],lists:e.lists,...read(storeKey(e))});
const change=(e,patch)=>write(storeKey(e),{...prefs(e),...patch});
const dialog=$('dialog');
dialog.addEventListener('close',()=>queueMicrotask(syncNow));
function panel(label,...children){
  delete dialog.dataset.integrity;delete dialog.dataset.storageMove;
  const heading=Object.assign(node('h2',label),{id:'offline-dialog-title'});
  dialog.replaceChildren(heading,...children,button('关闭',()=>dialog.close()));
  if(!dialog.open)dialog.showModal();
}
function directoryControl({items, page, count, jump, navigate, titleAt, current, signal}) {
  let selected, cached;
  const open=button('目录',async()=>{
    const body=node('section'), label=node('p'), choices=node('ol','','outline');
    label.setAttribute('role','status');
    const goIndex=i=>{selected=null;dialog.close();jump(i);};
    // Keep large books accessible without creating thousands of page buttons.
    const form=node('form'), field=node('input'), submit=node('button','前往');
    field.type='number';field.min=1;field.max=count();field.required=true;
    field.value=page()+1;field.setAttribute('aria-label','章节或页码');
    form.className='row';form.append(field,submit);
    form.onsubmit=event=>{event.preventDefault();goIndex(field.valueAsNumber-1);};
    panel('目录',label,form,body);
    body.textContent='正在读取目录…';
    submit.disabled=!count();
    let tree;
    try {
      cached??=Promise.resolve(typeof items==='function'?items():items);
      tree=await cached;
    } catch { cached=null; }
    if(signal.aborted||!dialog.open||!body.isConnected)return;
    const index=page(), countNow=count();
    field.max=countNow;field.value=index+1;submit.disabled=!countNow;
    label.textContent='当前位置 · '+(titleAt?.(index)||'第 '+(index+1)+' 项')+(countNow?' · '+(index+1)+' / '+countNow:'');
    body.replaceChildren();
    let active=current?.(tree)??(selected?.index===index?selected:undefined);
    const entries=[];
    function list(items, target, parents=[], depth=0) {
      for(const item of items||[]){
        if(entries.length>=5000||depth>16)break;
        const row=node('li'), summary=node('div'), group=node('ol');
        const details=node('details');
        if(item.children?.length){details.append(node('summary',item.title),group);row.append(details);}
        const enabled=Number.isInteger(item.index)&&item.index>=0&&item.index<countNow;
        const action=enabled?button(item.children?.length?'前往 '+item.title:item.title,()=>{
          selected=item;dialog.close();navigate(item);
        }):node('span',item.children?.length?'':item.title);
        if(enabled||!item.children?.length)summary.append(action);
        if(item.children?.length){details.insertBefore(summary,group);}else row.append(summary);
        entries.push({item,action,parents,details:item.children?.length?details:null});
        target.append(row);
        if(item.children?.length)list(item.children,group,[...parents,details],depth+1);
      }
    }
    if(tree?.length)list(tree,choices);
    if(!tree?.length||!entries.some(({item})=>item.index===index)){
      const start=countNow<=200?0:Math.max(0,index-15),end=countNow<=200?countNow:Math.min(countNow,index+16);
      list(Array.from({length:end-start},(_,i)=>({index:start+i,title:titleAt?.(start+i)||'第 '+(start+i+1)+' 项'})),choices);
    }
    active=entries.find(({item})=>item===active)||entries.find(({item})=>item.index===index);
    if(active){
      active.action.setAttribute('aria-current','location');
      for(const details of active.parents)details.open=true;
      if(active.details)active.details.open=true;
      requestAnimationFrame(()=>{if(body.isConnected)active.action.scrollIntoView({block:'nearest'});});
    }
    body.append(choices);
  });
  tools.append(open);
}

function markdownDirectory(article){
  const items=[],stack=[];
  for(const element of article.querySelectorAll('h1,h2,h3,h4,h5,h6')){
    const level=Number(element.tagName[1]);
    while(stack.length&&stack.at(-1).level>=level)stack.pop();
    const item={level,index:0,title:element.textContent.trim(),element,children:[]};
    if(!item.title)continue;
    (stack.at(-1)?.children||items).push(item);stack.push(item);
  }
  return items;
}

async function pdfDirectory(app,signal){
  const doc=app.pdfDocument;
  let seen=0;
  async function convert(items,depth=0){
    const tree=[];
    for(const item of items||[]){
      signal.throwIfAborted();
      if(++seen>2500||depth>12)break;
      const dest=item.dest;
      let index;
      if(dest){
        try{
          const target=typeof dest==='string'?await doc.getDestination(dest):dest;
          const ref=target?.[0];
          index=Number.isInteger(ref)?ref:ref?await doc.getPageIndex(ref):undefined;
        }catch{/* Leave unreadable bookmarks as labels. */}
      }
      tree.push({title:item.title,index,target:dest,children:await convert(item.items,depth+1)});
    }
    return tree;
  }
  return convert(await doc.getOutline());
}
const extraKey=(e,key)=>'wackybooks:offline:'+e.reader+':'+key;
const collectionKey=e=>extraKey(e,'collection-'+e.key);
const migrationKey=e=>storeKey(e)+':version-change';
function mergeMarks(e,remote) {
  const marks=new Map(remote.map(m=>[m.UID,m]));
  for(const key of Object.keys(localStorage)){
    if(!key.startsWith(extraKey(e,'note-')))continue;
    const m=read(key);
    if(m?.ID===e.id){if(m.Delete)marks.delete(m.UID);else marks.set(m.UID,m);}
  }
  return [...marks.values()];
}
function positionLabel(e,record){
  if(e.media || e.kind==='track')return clock(record.Position);
  if(e.format==='pdf')return '第 '+(record.Position+1)+' 页';
  if(e.offsets || ['epub','chm','cbz','mobi','azw','azw3','fb2'].includes(e.format))return '第 '+(record.Position+1)+' 节';
  return record.Progress!=null ? record.Progress+'%' : '位置 '+record.Position;
}
let awaitingTrackResolution;
function versionConflict(e,local,remote,discard){
  const current=e.record.ContentVersion!==local.ContentVersion && !e.outdated &&
    (!remote || e.record.ContentVersion===remote.ContentVersion);
  const location=positionLabel(e,local);
  const buttons=[];
  if(current){
    const choose=review=>{
      if(e.kind==='track'&&!e.conflict)return;
      if(!review)localStorage.removeItem(migrationKey(e));
      if(review){
        const version=e.record.ContentVersion;
        write(migrationKey(e),{label:location,version});
        if(read(migrationKey(e))?.version!==version)return;
      }
      if(!discard()){if(review)localStorage.removeItem(migrationKey(e));return;}
      if(e.kind==='track')awaitingTrackResolution={key:e.key,mutation:local.MutationID,review};
      dialog.close();
      if(e.kind!=='track'){
        if(review)show(e);
        else {localStorage.removeItem(migrationKey(e));send('list');}
      }
    };
    buttons.push(button('打开新版并重新定位',()=>choose(true),'primary'));
    buttons.push(button('使用服务器位置',()=>choose(false)));
  }else{
    buttons.push(button('下载新版文件',()=>{dialog.close();send('batch',{keys:[e.key],remove:false});},'primary'));
  }
  panel('《'+e.title+'》文件版本已变化',
    node('p','旧版停在 '+location+'。下载新版后，可参照旧位置重新定位。'),
    ...buttons);
}
function collection(e,patch){
  const old=prefs(e);change(e,patch);
  if(e.kind==='local')return;
  const k=collectionKey(e),data=read(k,{ID:e.id,Kind:e.kind,Title:e.title,ReaderKey:e.reader,ContentVersion:e.record.ContentVersion,Collection:true,Add:[],Remove:[]});
  if('favorite' in patch)data.Favorite=patch.favorite;
  if(patch.lists){
    const changes=new Map(Object.entries(data.ListMembership||{}));
    for(const [name,member] of Object.entries(patch.lists)){
      if(member!==old.lists?.[name])changes.set(name,member);
    }
    data.ListMembership=Object.fromEntries(changes);
  }
  if(patch.tags){
    const add=new Set(data.Add),remove=new Set(data.Remove);
    for(const t of old.tags||[])if(!patch.tags.includes(t)){add.delete(t);remove.add(t);}
    for(const t of patch.tags)if(!old.tags?.includes(t)){remove.delete(t);add.add(t);}
    data.Add=[...add];data.Remove=[...remove];
  }
  write(k,data);blocked.delete(k);retryAfter.delete(k);mutations++;syncNow();
}
function saveMark(e,mark,Delete=false){
  const data={...mark,ID:e.id,Title:e.title,ReaderKey:e.reader,Delete,MutationID:uuid()};
  const key=extraKey(e,'note-'+data.UID);
  const marks=(prefs(e).marks||[]).filter(m=>m.UID!==data.UID);
  if(!Delete)marks.unshift(data);
  change(e,{marks});
  if(e.kind!=='local'){write(key,data);blocked.delete(key);retryAfter.delete(key);mutations++;syncNow();}
}
function highlightPicker(value){
  const picker=select(highlightColors,value,()=>{});
  picker.setAttribute('aria-label','高亮颜色');
  return picker;
}
function markList(e,here){
  const entries=node('div'),query=Object.assign(node('input'),{type:'search',placeholder:'搜索笔记或摘录'});
  const draw=()=>{
    entries.replaceChildren();
    for(const m of prefs(e).marks||[]){
      if(![m.Note,m.Quote].join(' ').toLowerCase().includes(query.value.toLowerCase()))continue;
      const row=node('section');row.append(node('small','位置 '+(m.Position+1)),node('p',[m.Quote,m.Note].filter(Boolean).join(' · ')||'书签'));
      if(m.ContentVersion===here.ContentVersion && !e.outdated)row.append(button('跳转',()=>{dialog.close();show(e,{...here,Position:m.Position,Locator:m.Locator});}),button('编辑',()=>{
        const text=Object.assign(node('textarea'),{value:m.Note||'',maxLength:2500});
        const color=highlightPicker(m.Color||'gold');
        panel('编辑笔记',text,...(m.Quote?[color]:[]),button('保存',()=>{saveMark(e,{...m,Note:text.value,Color:color.value});markList(e,here);},'primary'));
      }));
      if(m.ContentVersion!==here.ContentVersion || e.outdated){
        row.append(node('small','旧版本 · '+positionLabel(e,m)));
        if(e.outdated)row.append(button('下载新版文件',()=>{dialog.close();send('batch',{keys:[e.key],remove:false});}));
        else row.append(button('移到当前位置',()=>{
          panel('重新定位旧版笔记',node('p','原位置 '+positionLabel(e,m)+' · 新位置 '+positionLabel(e,here)),
            node('p','保留摘录和笔记，使用新版当前位置。'),
            button('确认迁移',()=>{saveMark(e,{...m,Position:here.Position,Locator:here.Locator,Offset:0,ContentVersion:here.ContentVersion});markList(e,here);},'primary'));
        }));
      }
      row.append(button('删除',()=>{if(confirm('删除这条书签或笔记？')){saveMark(e,m,true);draw();}}));entries.append(row);
    }
    if(!entries.children.length)entries.append(node('p','没有匹配的书签或笔记'));
  };
  const exportAs=ext=>saveText(e.title+'.'+ext,notesText(e.title,prefs(e).marks||[],ext==='md'),send);
  query.oninput=draw;draw();panel('书签与笔记',query,button('导出 Markdown',()=>exportAs('md')),button('导出 TXT',()=>exportAs('txt')),entries);
}
let refreshOpenHighlights, drawShelf, pulling, pullQueue=[], pullId=0, mutations=0;
function pullNext(){
  if(pulling || !navigator.onLine || !pullQueue.length)return;
  const e=pullQueue.shift(), request=++pullId;
  const timeout=setTimeout(()=>{if(pulling?.request===request){pulling=null;pullNext();}},45000);
  pulling={request,timeout,mutations};send('pull',{kind:e.kind,id:e.id,request});
}
function pull(){pullQueue=entries.filter(e=>e.kind!=='local');pullNext();}
function merge(e,p){
  if(!p || p.reader && p.reader!==e.reader)return;
  if(p.version!==e.record.ContentVersion){e.outdated=true;if(!opened)drawShelf?.();}
  const latest=p.progress;
  if(latest?.ContentVersion===e.record.ContentVersion && latest.Revision>=e.record.Revision){
    // Never change the base revision of a local edit or jump in an open reader.
    e.record=latest;e.outdated=false;
  }
  const patch={};
  const pending=read(collectionKey(e));
  if(!pending){
    if(typeof p.favorite==='boolean')patch.favorite=p.favorite;
    if(Array.isArray(p.tags))patch.tags=p.tags;
  }
  if(p.lists)patch.lists={...p.lists,...pending?.ListMembership};
  if(e.kind==='book'&&Array.isArray(p.marks)){
    patch.marks=mergeMarks(e,p.marks);
  }
  change(e,patch);if(!opened)drawShelf?.();else if(opened.key===e.key)refreshOpenHighlights?.();
}
function position(e) {
  const p=e.pending || read(progressKey(e))?.data;
  return p?.ContentVersion===e.record.ContentVersion ? p : e.record;
}
function select(options,value,change) {
  const el=node('select');
  for(const [k,v] of Object.entries(options)) el.add(new Option(v,k));
  el.value=value;el.onchange=()=>change(el.value);return el;
}
function artwork(e) {
  if(!e.cover) return node('div',e.format.toUpperCase(),'art');
  return Object.assign(node('img','','art'),{src:'/art/'+e.key,loading:'lazy',alt:''});
}
let entries=[],opened,view,media,wake,generation=0,flush,player,playing,items,query='',category='all',sort='recent',favoriteList='';
let list=read('wackybooks-list-mode',false),brightness=0;
const dark=localStorage.getItem('wackybooks-color-mode');
document.documentElement.classList.toggle('dark',dark==='dark'||(!dark&&matchMedia('(prefers-color-scheme: dark)').matches));
let stopAuto, decorationTimer;
function close() {
  refreshOpenHighlights=null;stopAuto?.();clearTimeout(decorationTimer);
  if(opened)stopNarration(send);
  media?.flush?.();
  flush?.();flush=null;generation++;wake?.abort();
  if(media){media.pause();media.removeAttribute('src');media.load();}
  media=null;view?.destroy?.();view=opened=player=null;
  footer.hidden=tools.hidden=true;tools.replaceChildren();main.replaceChildren();main.className='';send('reading',{value:false});
}
function leave() {if(!opened)return send('online');close();send('list');}
back.onclick=leave;
function finished(e,p) {
  if(e.kind==='track')return p.Duration>0 && p.Position>=p.Duration;
  if(p.Progress!==100 || p.Changed)return false;
  // Older clients reported 100% at the beginning of the last chunk.
  if(e.offsets)return p.Position===e.offsets.length-2 && p.Locator?.Ratio===1;
  return p.Locator?.Ratio==null || p.Locator.Ratio===1;
}
function canClean(e,p) {
  if(p.Changed || p.ContentVersion!==e.record.ContentVersion || !finished(e,p))return false;
  if(e.kind==='track' || e.image || e.offsets)return true;
  if(e.format==='md' && p.Locator?.Ratio===1)return true;
  // Older clients rounded a location near the end to 100%. Use a locally
  // confirmed end position for formats without an unambiguous end locator.
  const proof=prefs(e).completedEnd;
  return !!proof && proof.version===p.ContentVersion && proof.position===p.Position &&
    (proof.cfi||null)===(p.Locator?.CFI||null);
}
const integrityLabels={ok:'校验通过',legacy:'旧副本缺少完整摘要',damaged:'文件或附件已损坏',missing:'主文件缺失',unavailable:'存储卷不可用',failed:'暂时无法校验'};
let integrityCheck=null;
const integrityReports=new Map();
const integrityVersion=e=>e.key+'@'+e.saved;
function maintainFiles(items,encrypt=false){
  if(integrityCheck||!items.length)return;
  if(encrypt&&!confirm('加密所选 '+items.length+' 项的主文件和附件？加密完成前请保留当前页面，操作需要额外存储空间。'))return;
  const request=uuid();
  integrityCheck={request,items:[...items],encrypt};
  panel(encrypt?'加密离线文件':'完整性检查',node('p',encrypt?
    '正在加密 '+items.length+' 项离线文件…':'正在读取 '+items.length+' 项文件及附件…'));
  dialog.dataset.integrity=request;
  drawShelf?.();
  send('maintain',{request,keys:items.map(e=>e.key),...(encrypt?{encrypt:true}:{})});
}
function repairFiles(items){
  if(!items.length||!confirm('联网后重新下载 '+items.length+' 项服务器副本？'))return;
  dialog.close();
  send('batch',{keys:items.map(e=>e.key),remove:false});
}
function integrityPanel(items,results){
  const repair=items.filter(e=>e.kind!=='local'&&['missing','damaged','legacy'].includes(results[e.key]));
  const rows=node('ul');
  for(const e of items){
    const result=results[e.key]||'failed';
    const help=result==='unavailable'?'，请重新连接存储卷':
      e.kind==='local'&&['missing','damaged'].includes(result)?'，可从原文件或备份重新导入':'';
    rows.append(node('li',e.title+' · '+integrityLabels[result]+help));
  }
  panel('完整性检查结果',rows,...(repair.length?[button('重新下载 '+repair.length+' 项',()=>repairFiles(repair),'primary')]:[]));
}
let storageMove;
function moveFiles(items,volumes){
  if(storageMove || !items.length || volumes.length<2)return;
  const destination=node('select');
  destination.setAttribute('aria-label','目标存储卷');
  destination.replaceChildren(...volumes.map(v=>new Option(v.label+(v.free==null?'':' · 可用 '+size(v.free)),v.id)));
  destination.value=volumes.find(v=>items.some(e=>e.volume!==v.id))?.id||volumes[0].id;
  panel('迁移所选文件',node('p','迁移主文件会先校验新副本，原有进度和附件保留。请在当前页面等待操作完成。'),destination,
    button('开始迁移',()=>{
      const changed=items.filter(e=>e.volume!==destination.value);
      if(!changed.length){alert('所选文件已在目标存储卷。');return;}
      const request=uuid();
      storageMove={request,items:changed};
      panel('迁移所选文件',node('p','正在迁移 '+changed.length+' 项…'));
      dialog.dataset.storageMove=request;
      drawShelf?.();
      send('moveStorage',{request,destination:destination.value,entries:changed.map(e=>({key:e.key,saved:e.saved}))});
    },'primary'));
}
let cleaning=false, storageReport='';
function cleanStorage(entries){
  if(!entries.length||cleaning)return;
  cleaning=true;
  send('cleanStorage',{entries:entries.slice(0,500).map(({key,saved})=>({key,saved}))});
}
function linkedCopy(local) {
  const binding=local.kind==='local' && prefs(local).association;
  if(!binding)return null;
  return entries.find(e=>e.kind==='book' && e.reader===local.reader && e.id===binding.id &&
    e.record.ContentVersion===binding.version && !e.outdated && !e.integrity &&
    !['damaged','missing','unavailable'].includes(integrityReports.get(integrityVersion(e))) &&
    (!read(progressKey(e))?.data?.ContentVersion || read(progressKey(e)).data.ContentVersion===binding.version)) || null;
}
function render(result) {
  if(Number.isFinite(result.brightness))brightness=Math.max(0,Math.round(100*result.brightness));
  entries=result.items;title.textContent='离线书架';back.textContent='返回在线书库';main.replaceChildren();
  for(const e of entries)if(e.kind==='book' && Array.isArray(e.marks) && !read(storeKey(e))){
    change(e,{marks:mergeMarks(e,e.marks)});
  }
  main.style.fontSize='';
  const nav=node('nav'),search=Object.assign(node('input'),{placeholder:'搜索标题、作者、专辑或标签',type:'search',value:query});
  search.oninput=()=>{query=search.value;draw();};
  nav.append(search,button(list?'卡片':'列表',e=>{list=!list;write('wackybooks-list-mode',list);e.target.textContent=list?'卡片':'列表';draw();}),button('明暗',()=>{
    const dark=document.documentElement.classList.toggle('dark');localStorage.setItem('wackybooks-color-mode',dark?'dark':'light');
  }));
  const filters=node('nav');
  const selection=new Set();let choosing=false;
  const manage=button('管理',()=>{choosing=!choosing;if(choosing){blocked.clear();retryAfter.clear();syncNow();}manage.textContent=choosing?'完成':'管理';selection.clear();draw();});
  const operations=node('nav');nav.append(manage,button('导入文件',()=>send('importLocal')));
  const batch=(keys,remove)=>{
    if(!keys.length || !confirm((remove?'移除':'重新下载')+'所选 '+keys.length+' 个服务器文件？'))return;
    send('batch',{keys,remove});selection.clear();choosing=false;manage.textContent='管理';draw();
  };
  const reader=result.reader||entries[0]?.reader;
  const policyKey='wackybooks:shelf:'+reader+':cleanup';
  const policy=read(policyKey,{cap:0,days:0});
  const waiting=new Set();
  for(const key of Object.keys(localStorage)){
    if(!key.startsWith('wackybooks:offline:'+reader+':')&&!key.startsWith('wackybooks:progress:'+reader+':'))continue;
    const value=read(key);
    const kind=value?.Kind||value?.kind||value?.data?.Kind;
    const id=value?.ID??value?.id??value?.data?.ID;
    if(id!=null){waiting.add((kind||'book')+'-'+id);if(!kind)waiting.add('track-'+id);}
  }
  const usage=e=>e.storageBytes??e.bytes??0;
  const bindings=new Set(entries.map(linkedCopy).filter(Boolean).map(e=>e.key));
  const candidates=entries.filter(e=>!bindings.has(e.key)&&!e.integrity&&!e.outdated&&e.kind!=='local'&&!read(migrationKey(e))&&!waiting.has(e.key)&&
    !prefs(e).favorite&&!Object.values(prefs(e).lists||{}).includes(true)&&!read(progressKey(e))&&!e.pending&&
    !read(collectionKey(e))&&!(e.kind==='track'&&playing?.item.ID===e.id)&&canClean(e,position(e)))
    .sort((a,b)=>(prefs(a).last||a.saved)-(prefs(b).last||b.saved));
  const available=candidates.reduce((n,e)=>n+usage(e),0);
  const limit=Number(policy.cap)*1048576;
  let used=result.used;
  const expired=candidates.filter(e=>{
    if((limit && used>limit) || (policy.days && Date.now()-(prefs(e).last||e.saved)>policy.days*86400000)){used-=usage(e);return true;}
    return false;
  });
  if(expired.length && !result.afterClean)cleanStorage(expired);
  const cleanup=button('存储管理',()=>{
    const cap=Object.assign(node('input'),{type:'number',min:0,max:1048576,step:1,value:policy.cap});
    const capLabel=node('label','容量目标（MB，0 为不限）');capLabel.append(cap);
    const days=select({0:'不限时间',1:'1 天',7:'7 天',30:'30 天'},policy.days,x=>policy.days=+x);
    const volumes=node('ul');
    for(const v of result.volumes||[])volumes.append(node('li',`${v.label} · 已用 ${size(v.used)}${v.free==null?'':' · 可用 '+size(v.free)}`));
    const clear=button(`清理 ${Math.min(candidates.length,500)} 个已完成副本`,()=>{
      if(!confirm('清理可重新下载的已完成副本？'))return;
      dialog.close();cleanStorage(candidates);
    });
    clear.disabled=!candidates.length||cleaning;
    panel('存储管理',volumes,node('p',`已用 ${size(result.used)}，可清理 ${size(available)}。`),
      ...(result.otherBytes?[node('p','未归入书架项目的占用 '+size(result.otherBytes)+'，包括未完成下载和其他文件。')]:[]),
      ...(limit>0 && result.used>limit?[node('p',`超过容量目标 ${size(result.used-limit)}。${result.used-available>limit?'其余内容保留，可手动移除不再需要的项目或调高目标。':''}`)]:[]),
      node('p','自动清理只处理可重新下载且已确认读完或播完的副本。只记录了 100% 的旧副本可能需要重新翻到末页。收藏、待同步和本机导入件会保留。'),
      capLabel,node('p','完成后按最近打开时间保留'),days,clear,button('保存',()=>{
        if(!cap.reportValidity()||!reader)return;
        policy.cap=Number(cap.value);write(policyKey,policy);dialog.close();send('list');
      },'primary'));
  });
  nav.append(button('同步',()=>{blocked.clear();retryAfter.clear();syncNow();pull();flushTracks();send('list');}));
  filters.append(select({all:'所有内容',book:'图书',track:'音频',video:'视频',image:'图片',star:'我的收藏',unfinished:'未读完',finished:'已读完'},category,x=>{category=x;draw();}),
    select({recent:'最近打开',saved:'最近下载',name:'按名称',album:'按专辑'},sort,x=>{sort=x;draw();}));
  const lastQueue=read('wackybooks:shelf:'+entries[0]?.reader+':queue');
  const last=entries.find(e=>e.kind==='track'&&e.id===lastQueue?.id);
  if(last)filters.append(button('继续收听',()=>{items=lastQueue.ids.filter(id=>entries.some(e=>e.kind==='track'&&e.id===id));show(last);}));
  const grid=node('div');
  const listFilter=Object.assign(node('select'),{onchange:()=>{favoriteList=listFilter.value;draw();}});
  listFilter.setAttribute('aria-label','收藏清单筛选');filters.append(listFilter);
  nav.append(cleanup);
  main.append(nav,filters,operations,node('p',`共 ${entries.length} 项 · 已用 ${size(result.used)} · 可用 ${size(result.free)}`),
    ...(storageReport?[node('p',storageReport)]:[]),grid);
  function draw(){
    const names=[...new Set(entries.flatMap(e=>Object.keys(prefs(e).lists||{})))].sort((a,b)=>a.localeCompare(b));
    if(!names.includes(favoriteList))favoriteList='';
    listFilter.replaceChildren(new Option('所有收藏清单',''),...names.map(name=>new Option(name,name)));
    listFilter.value=favoriteList;listFilter.hidden=!names.length;
    operations.hidden=!choosing;operations.replaceChildren();
    if(choosing){
      const chosen=entries.filter(e=>selection.has(e.key));
      const verify=button('校验 '+Math.min(chosen.length,500)+' 项',()=>maintainFiles(chosen.slice(0,500)));
      verify.disabled=!chosen.length||!!integrityCheck;
      const sealable=chosen.filter(e=>!(e.vault&&e.attachmentVault&&e.sealedMetadata)&&!e.integrity).slice(0,500);
      const seal=button('加密 '+sealable.length+' 项文件',()=>maintainFiles(sealable,true));
      seal.disabled=!sealable.length||!!integrityCheck;
      if(result.volumes?.length>1){
        const movable=chosen.filter(e=>e.kind!=='local'&&!e.integrity).slice(0,500);
        const move=button('迁移 '+movable.length+' 项',()=>moveFiles(movable,result.volumes));
        move.disabled=!movable.length||!!storageMove;
        operations.append(move);
      }
      operations.append(button('移除 '+chosen.filter(e=>e.kind!=='local').length,()=>batch(chosen.filter(e=>e.kind!=='local').map(e=>e.key),true)),button('重新下载',()=>batch(chosen.filter(e=>e.kind!=='local').map(e=>e.key),false)),verify,seal);
    }
    grid.className=list?'grid list':'grid';grid.replaceChildren();
    const data=entries.map(e=>{
      const local=prefs(e), p=position(e), type=e.kind==='track'||e.audio?'track':e.media?'video':e.image?'image':'book';
      const percent=finished(e,p)?100:Math.min(99,type==='track'&&p.Duration?Math.floor(p.Position*100/p.Duration):p.Progress||0);
      return {e,local,type,percent};
    }).filter(({e,local,type,percent})=>(!favoriteList||local.lists?.[favoriteList]===true)&&[e.title,e.artist,e.album,...(local.tags||[])].join(' ').toLowerCase().includes(query.trim().toLowerCase()) &&
      (category==='all'||category===type||category==='star'&&local.favorite||category==='finished'&&percent>=100||category==='unfinished'&&percent<100));
    data.sort((a,b)=>sort==='name'?a.e.title.localeCompare(b.e.title):sort==='album'?(a.e.album||'').localeCompare(b.e.album||'')||a.e.order-b.e.order:
      (sort==='recent'&&((b.local.last||0)-(a.local.last||0)))||b.e.saved-a.e.saved);
    items=data.filter(x=>x.e.kind==='track').map(x=>x.e.id);
    if(!data.length)grid.append(node('p',entries.length?'没有符合条件的内容':'联网后在书架、阅读器或播放器中选择“保存离线”。'));
    for(const {e,local,percent} of data){
      const card=node('article'),open=button('',()=>show(linkedCopy(e)||e),'cover');
      if(e.kind==='local'&&local.association){
        open.append(node('small',linkedCopy(e)?'已关联服务器副本':'关联副本不可用，将打开本机原件'));
      }
      open.append(artwork(e),node('b',e.title),node('small',[e.artist,e.album,...(local.tags||[])].filter(Boolean).join(' · ')),node('small',`${e.format.toUpperCase()} · ${percent}% · ${size(e.bytes||0)}`));
      const actions=node('div','','actions');
      const changeKey=collectionKey(e),pendingCollection=read(changeKey);
      const reviewCollection=read(storeKey(e)+':collection-version');
      if(pendingCollection && reviewCollection && pendingCollection.ContentVersion!==reviewCollection){
        actions.append(button('处理收藏与标签',()=>collectionConflict(e,changeKey,pendingCollection,reviewCollection)));
      }
      if(e.kind!=='local'&&Object.keys(local.lists||{}).length)actions.append(button('收藏清单',()=>{
        const choices=Object.entries(local.lists).sort(([a],[b])=>a.localeCompare(b)).map(([name,member])=>{
          const checkbox=Object.assign(node('input'),{type:'checkbox',checked:member});
          const row=node('section');const label=node('label');label.append(checkbox,document.createTextNode(name));row.append(label);
          return {name,checkbox,row};
        });
        panel(e.title+' · 收藏清单',...choices.map(x=>x.row),button('保存清单',()=>{
          collection(e,{lists:Object.fromEntries(choices.map(({name,checkbox})=>[name,checkbox.checked]))});dialog.close();draw();
        },'primary'));
      }));
      const localProgress=e.pending || read(progressKey(e))?.data;
      const versionChanged=localProgress?.ContentVersion && (e.outdated || localProgress.ContentVersion!==e.record.ContentVersion ||
        e.conflict && e.conflict.ContentVersion!==localProgress.ContentVersion);
      if(versionChanged && e.kind!=='local'){
        const resolveVersion=()=>{
          const discard=()=>{
            if(e.kind==='track'){
              if(!e.conflict)return false;
              send('resolveTrack',{id:e.id,mutation:localProgress.MutationID,revision:e.conflict.Revision,keep:false,version:e.record.ContentVersion});
              return true;
            }
            if(read(progressKey(e))?.data?.MutationID!==localProgress.MutationID)return false;
            localStorage.removeItem(progressKey(e));blocked.delete(progressKey(e));return true;
          };
          versionConflict(e,localProgress,e.conflict,discard);
        };
        if(localProgress.ContentVersion!==e.record.ContentVersion)open.onclick=resolveVersion;
        actions.append(button('处理版本冲突',resolveVersion));
      }else if(e.conflict && e.pending)actions.append(button('处理收听冲突',()=>{
        const remote=e.conflict,local=e.pending;
        const resolve=keep=>{dialog.close();send('resolveTrack',{id:e.id,mutation:local.MutationID,revision:remote.Revision,keep});};
        panel(e.title+' · 收听冲突',node('p','本机 '+clock(local.Position)+' · 服务器 '+clock(remote.Position)),
          button('使用服务器位置',()=>resolve(false)),button('保留本机位置',()=>resolve(true),'primary'));
      }));
      const status=e.integrity||integrityReports.get(integrityVersion(e));
      if(status)open.append(node('small',integrityLabels[status]));
      if(['damaged','missing','unavailable'].includes(status)){
        open.onclick=()=>integrityPanel([e],{[e.key]:status});
      }
      if(e.vault)open.append(node('small',e.attachmentVault?'已加密':'主文件已加密'));
      if(e.outdated){open.append(node('small','服务器已有新版'));actions.append(button('更新文件',()=>batch([e.key],false)));}
      actions.append(button(local.favorite?'★ 已收藏':'☆ 收藏',()=>{collection(e,{favorite:!local.favorite});draw();}),button('标签',()=>{
        const text=prompt('标签，用逗号分隔',(local.tags||[]).join('，'));if(text!==null){collection(e,{tags:[...new Set(text.split(/[,，]/).map(x=>x.trim()).filter(Boolean))]});draw();}
      }),button('移除',()=>{if(confirm('移除本机文件《'+e.title+'》？')){if(playing?.item.ID===e.id&&e.kind==='track')audio('close');if(e.kind==='local'){localStorage.removeItem(progressKey(e));localStorage.removeItem(storeKey(e)+':narration-offline');}localStorage.removeItem(storeKey(e));localStorage.removeItem(migrationKey(e));send('remove',{key:e.key});}}));
      if(e.kind==='local'&&!e.image&&!e.media){
        actions.append(button(local.association?'重新关联':'关联',()=>{
          const id=Number(prompt('输入在线阅读链接 #read/ 后的图书编号。将联网校验文件，保留导入原件。',local.association?.id||''));
          if(Number.isSafeInteger(id)&&id>0){title.textContent='正在核对文件…';send('associate',{key:e.key,id});}
        }));
        if(local.association)actions.append(button('解除关联',()=>{
          if(!confirm('解除关联后重新打开本机原件。原件和服务器记录都会保留。'))return;
          change(e,{association:null});drawShelf?.();
        }));
      }
      if(choosing||status)actions.append(button('校验',()=>maintainFiles([e])));
      if(e.kind!=='local'&&['damaged','missing','legacy'].includes(status))actions.append(button('修复',()=>repairFiles([e])));
      if(choosing){
        const pick=Object.assign(node('input'),{type:'checkbox',checked:selection.has(e.key)});
        pick.onchange=()=>{if(pick.checked)selection.add(e.key);else selection.delete(e.key);draw();};
        const label=node('label','选择 ');label.append(pick);card.append(label);
      }
      card.append(open,actions);grid.append(card);
    }
  }
  drawShelf=draw;draw();
}
let syncing, syncStamp=0;
const blocked=new Set(), retryAfter=new Map();
function collectionConflict(e,key,value,version){
  const review=storeKey(e)+':collection-version';
  const choose=apply=>{
    if(JSON.stringify(read(key))!==JSON.stringify(value)||read(review)!==version)return;
    if(!apply && !confirm('放弃此文件未同步的收藏和标签修改？'))return;
    if(apply){
      write(key,{...value,ContentVersion:version});
      if(read(key)?.ContentVersion!==version)return;
    }else{
      localStorage.removeItem(key);
      const {favorite,tags,lists,...rest}=prefs(e);
      write(storeKey(e),rest);
    }
    localStorage.removeItem(review);blocked.delete(key);retryAfter.delete(key);dialog.close();syncNow();pull();drawShelf?.();
  };
  const changes=[
    value.Favorite==null?'':value.Favorite?'加入我的收藏':'移出我的收藏',
    ...Object.entries(value.ListMembership||{}).map(([name,member])=>(member?'加入清单 ':'移出清单 ')+name),
    ...(value.Add||[]).map(name=>'添加标签 '+name),...(value.Remove||[]).map(name=>'移除标签 '+name)
  ];
  panel('《'+e.title+'》收藏与标签需要确认',
    node('p','服务器已有新版。可以对新版应用以下修改，也可以放弃本机修改。'),
    ...changes.map(change=>node('p',change)),
    button('应用到新版',()=>choose(true),'primary'),button('放弃本机修改',()=>choose(false)));
}
function conflict(key,value,p){
  const data=value.data||value;
  const e=entries.find(x=>x.key==='book-'+data.ID);
  const remote=p.current;
  blocked.add(key);
  if(!remote || !e){title.textContent=p.error||'记录待同步';return;}
  const discard=()=>{if(JSON.stringify(read(key))!==JSON.stringify(value))return false;localStorage.removeItem(key);blocked.delete(key);dialog.close();return true;};
  const note=!!data.UID;
  if(note && p.version && data.ContentVersion!==p.version){
    e.outdated=e.record.ContentVersion!==p.version;
    const buttons=e.outdated?[button('下载新版文件',()=>{dialog.close();send('batch',{keys:[e.key],remove:false});},'primary')]:[];
    panel('《'+e.title+'》笔记需要重新定位',node('p','本机笔记已保留。打开新版，前往目标位置并在书签列表中选择「移到当前位置」。'),...buttons);
    return;
  }
  if(!note && remote.ContentVersion!==data.ContentVersion){
    e.outdated=e.record.ContentVersion!==remote.ContentVersion;
    drawShelf?.();
    versionConflict(e,data,remote,discard);
    return;
  }
  const info=note?'本机 · '+(data.Note||data.Quote||'书签')+'　服务器 · '+(remote.Note||remote.Quote||(remote.UID?'书签':'已删除')):'本机 '+positionLabel(e,data)+' · 服务器 '+positionLabel(e,remote);
  const adopt=()=>{
    const marks=(prefs(e).marks||[]).filter(m=>m.UID!==data.UID);
    if(remote.UID&&!remote.Delete)marks.unshift(remote);
    change(e,{marks});
  };
  const buttons=[button('使用服务器记录',()=>{if(!discard())return;if(note){adopt();pull();}else{if(remote.ContentVersion===e.record.ContentVersion)e.record=remote;else e.outdated=true;drawShelf?.();}syncNow();})];
  if(note && !data.Delete)buttons.push(button('另存本机副本',()=>{if(discard()){adopt();saveMark(e,{...data,UID:uuid(),Revision:0});pull();}}));
  if(!note && remote.ContentVersion===data.ContentVersion)buttons.push(button('保留本机位置',()=>{
    if(!discard())return;write(key,{...value,data:{...data,BaseRevision:remote.Revision,MutationID:uuid()}});syncNow();
  },'primary'));
  panel('《'+e.title+'》同步冲突',node('p',info),...buttons);
  dialog.onclose=()=>{dialog.onclose=null;syncNow();};
}
function syncNow() {
  const reader=entries[0]?.reader;
  if(dialog.open||!reader||!navigator.onLine||document.hidden||syncing&&Date.now()-syncStamp<60000)return;
  if(syncing){retryAfter.set(syncing.key,Date.now()+30000);syncing=null;}
  const key=Object.keys(localStorage).find(k=>!blocked.has(k)&&!(retryAfter.get(k)>Date.now())&&
    (k.startsWith('wackybooks:offline:'+reader+':')||k.startsWith('wackybooks:progress:'+reader+':offline-book-')&&k!==progressKey(opened||{}))&&read(k)&&
    !entries.some(e=>e.kind==='book'&&progressKey(e)===k&&read(k)?.data?.ContentVersion!==e.record.ContentVersion ||
      collectionKey(e)===k&&read(storeKey(e)+':collection-version')&&read(k)?.ContentVersion!==read(storeKey(e)+':collection-version')));
  if(!key)return;
  const value=read(key);if(!value)return;
  syncStamp=Date.now();syncing={key,value,request:uuid()};send('sync',{key,request:syncing.request,data:value.data||value});
}
function flushTracks(){if(navigator.onLine&&!document.hidden)send('flushTracks');}
setInterval(()=>{syncNow();flushTracks();},30000);
window.addEventListener('online',()=>{syncNow();pull();flushTracks();});
host.onmessage=({data})=>{
  const result=JSON.parse(data);
  if(['speechDone','narrationBookmark'].includes(result.action)){
    window.dispatchEvent(new CustomEvent('wb:'+result.action,{detail:result}));return;
  }
  if(result.action==='associated'){
    const e=entries.find(x=>x.key===result.key&&x.kind==='local'),target=result.entry;
    const record=target?.record;
    if(!e||opened||target?.kind!=='book'||target.reader!==e.reader||target.key!=='book-'+target.id||
      !Number.isSafeInteger(target.id)||!record?.ContentVersion)return;
    const local=position(e),marks=prefs(e).marks||[];
    const bind=copy=>{
      change(e,{association:{id:target.id,version:record.ContentVersion}});
      if(copy){
        const data={ID:target.id,ReaderKey:e.reader,BaseRevision:record.Revision,ContentVersion:record.ContentVersion,Device:'Android 导入',MutationID:uuid(),Position:local.Position,Progress:local.Progress,Locator:local.Locator};
        if(!read(progressKey(target)))write(progressKey(target),{kind:'book',id:target.id,title:e.title,data});
        for(const mark of marks)saveMark(target,{...mark,UID:uuid(),Revision:0,ContentVersion:record.ContentVersion});
      }
      dialog.close();send('list');
    };
    title.textContent='离线书架';
    panel('绑定服务器副本',node('p','文件一致。关联后，从本机导入件入口打开时使用服务器副本的进度和笔记。原件会保留。'),
      button('关联并保留在线进度',()=>bind(false),'primary'),button('关联并复制本机记录',()=>bind(true)));
    return;
  }
  if(result.action==='maintained'){
    if(result.request!==integrityCheck?.request)return;
    const {items,encrypt}=integrityCheck;integrityCheck=null;
    if(encrypt){
      const rows=node('ul');
      let count=0;
      for(const e of items){
        const ok=result.results[e.key]==='encrypted';
        if(ok)count++;
        rows.append(node('li',e.title+' · '+(ok?'已加密':'加密未完成，请检查剩余空间、存储卷和文件状态')));
      }
      if(!opened){
        if(dialog.open&&dialog.dataset.integrity===result.request)
          panel('加密结果',node('p','已加密 '+count+' / '+items.length+' 项文件。'),rows);
        send('list');
      }
      return;
    }
    for(const e of items)integrityReports.set(integrityVersion(e),result.results[e.key]||'failed');
    if(!opened){drawShelf?.();if(dialog.open&&dialog.dataset.integrity===result.request)integrityPanel(items,result.results);}
    return;
  }
  if(result.action==='storageMoved'){
    if(result.request!==storageMove?.request)return;
    const {items}=storageMove;storageMove=null;
    const labels={moved:'迁移完成',duplicate:'已切换存储卷，原卷副本删除失败',same:'已在目标卷',busy:'文件正在使用或已更新',unavailable:'存储卷不可用',missing:'主文件缺失',space:'目标卷空间不足',busyOrFailed:'迁移未完成，原副本保留'};
    const rows=node('ul');
    for(const e of items)rows.append(node('li',e.title+' · '+(labels[result.results[e.key]]||labels.busyOrFailed)));
    if(!opened){
      if(dialog.open&&dialog.dataset.storageMove===result.request)panel('迁移结果',rows);
      send('list',{afterClean:true});
    }
    return;
  }
  if(result.action==='storageCleaned'){
    cleaning=false;
    storageReport=`已清理 ${result.removed} 项`+(result.removed<result.requested?'，其余项目仍受保护或状态已变化。':'。');
    if(!opened)send('list',{afterClean:true});
    return;
  }
  if(result.action==='refresh'&&!opened){send('list');return;}
  if(result.items && !opened){render(result);syncNow();pull();flushTracks();return;}
  if(result.action==='pulled'){
    if(!pulling || result.request!==pulling.request)return;
    const current=pulling;pulling=null;clearTimeout(current.timeout);
    const e=entries.find(x=>x.key===result.key);
    if(e && current.mutations===mutations)merge(e,result.record);
    else if(e && result.record)pullQueue.push(e);
    pullNext();return;
  }
  if(result.action==='trackConflict'){
    const e=entries.find(x=>x.key==='track-'+result.id && x.reader===result.data?.ReaderKey);
    if(e){e.pending=result.data;e.conflict=result.conflict;if(!opened)drawShelf?.();}return;
  }
  if(result.action==='trackResolved'){
    const request=awaitingTrackResolution;
    if(!request || request.key!=='track-'+result.id || request.mutation!==result.mutation)return;
    awaitingTrackResolution=null;
    const e=entries.find(x=>x.key===request.key);
    if(!e)return;
    if(!result.ok){localStorage.removeItem(migrationKey(e));title.textContent='同步记录已变化，请刷新后重试';send('list');return;}
    delete e.pending;delete e.conflict;
    if(request.review && !opened)show(e);
    else if(!opened)send('list');
    return;
  }
  if(result.action==='trackSynced'){
    const e=entries.find(x=>x.key==='track-'+result.id);
    if(e){if(result.record.ContentVersion===e.record.ContentVersion&&result.record.Revision>=e.record.Revision)e.record=result.record;
      delete e.pending;delete e.conflict;if(!opened)drawShelf?.();}return;
  }
  if(result.action==='connected'||result.action==='foreground'){syncNow();pull();flushTracks();return;}
  if(result.action==='synced'&&syncing&&result.key===syncing.key&&result.request===syncing.request){
    const {key,value}=syncing;syncing=null;
    const p=result.record;
    if(!p?.ok && p?.Revision==null){
      if(value.Collection && p?.version && value.ContentVersion!==p.version && JSON.stringify(read(key))===JSON.stringify(value)){
        const e=entries.find(x=>x.key===value.Kind+'-'+value.ID);
        if(e){
          e.outdated=e.record.ContentVersion!==p.version;
          write(storeKey(e)+':collection-version',p.version);drawShelf?.();
          if(!dialog.open)collectionConflict(e,key,value,p.version);
        }
        retryAfter.set(key,Date.now()+30000);
      } else if(p?.missingList && value.ListMembership && JSON.stringify(read(key))===JSON.stringify(value)){
        delete value.ListMembership[p.missingList];
        const e=entries.find(x=>x.key===value.Kind+'-'+value.ID);
        if(e){const lists={...prefs(e).lists};delete lists[p.missingList];change(e,{lists});}
        if(Object.keys(value.ListMembership).length||value.Favorite!=null||value.Add?.length||value.Remove?.length)write(key,value);
        else localStorage.removeItem(key);
        title.textContent='收藏清单已删除：'+p.missingList;drawShelf?.();
      } else if(p?.current && !dialog.open && JSON.stringify(read(key))===JSON.stringify(value))conflict(key,value,p);
      else {if(p?.error)title.textContent=p.error;retryAfter.set(key,Date.now()+30000);}
      syncNow();return;
    }
    retryAfter.delete(key);mutations++;
    if(p.Revision!=null){const e=entries.find(x=>x.key==='book-'+value.id);if(e&&e.record.ContentVersion===p.ContentVersion&&p.Revision>=e.record.Revision)e.record=p;}
    const fresh=read(key);
    if(JSON.stringify(fresh)===JSON.stringify(value))localStorage.removeItem(key);
    else if(p.Revision!=null&&fresh?.data&&fresh.data.ContentVersion===p.ContentVersion){fresh.data.BaseRevision=p.Revision;write(key,fresh);}
    if(p.mark && value.UID){
      const e=entries.find(x=>x.key==='book-'+value.ID);
      if(fresh && fresh.MutationID!==value.MutationID)write(key,{...fresh,Revision:p.mark.Revision});
      if(e)change(e,{marks:(prefs(e).marks||[]).map(m=>m.UID===value.UID?{...m,Revision:p.mark.Revision}:m)});
    }
    if(p.tags && !read(key)){const e=entries.find(x=>x.key===value.Kind+'-'+value.ID);if(e){change(e,{favorite:p.favorite,tags:p.tags,...(p.lists?{lists:p.lists}:{})});if(!opened)drawShelf?.();}}
    syncNow();return;
  }
  if(result.type==='videoState'&&opened?.id===result.id){media?.native?.(result);return;}
  if(result.action==='compatibleVideo'&&opened?.key===result.key){media?.compatibleResult?.(result);return;}
  if(result.type==='audioClosed'){playing=null;if(!opened)send('list');return;}
  if(result.type==='audioState'){playing=result;player?.(result);return;}
  if(result.action==='back')return dialog.open?dialog.close():leave();
  if(result.action==='pause'){media?.pause();media?.flush?.();flush?.();audio('flush');}
  if(result.action==='previous'||result.action==='next')turn(result.action==='next');
};
function play(e) {
  const frame=node('div','','player'),art=artwork(e),name=node('h2',e.title),info=node('p'),bar=Object.assign(node('input'),{type:'range',min:0,step:1}),status=node('p');
  let seeking=false;
  bar.oninput=()=>{seeking=true;};bar.onchange=()=>{audio('seek',{value:+bar.value});seeking=false;};
  const controls=node('div','','row'),toggle=button('播放',()=>audio(playing?.playing?'pause':'play'),'primary');
  controls.append(button('上一首',()=>audio('step',{delta:-1})),toggle,button('下一首',()=>audio('step',{delta:1})));
  const options=node('div','','row');
  const rate=select({'0.75':'0.75×',1:'正常速度',1.25:'1.25×',1.5:'1.5×',2:'2×'},read('wb-rate',1),x=>{write('wb-rate',+x);audio('rate',{value:+x});});
  const mode=select({order:'顺序播放',loop:'列表循环',one:'单曲循环',random:'随机播放'},read('wb-mode','order'),x=>{write('wb-mode',x);audio('mode',{value:x});});
  const sleep=select({0:'定时关闭',15:'15 分钟',30:'30 分钟',60:'60 分钟'},0,x=>audio('sleep',{value:+x}));
  options.append(rate,mode,sleep);frame.append(art,name,info,bar,status,controls,options);main.append(frame);
  const remember=id=>write('wackybooks:shelf:'+e.reader+':queue',{id,ids:items});
  let current=e.id;remember(current);
  const queue=node('details');queue.append(node('summary','播放队列 · '+items.length));
  items.forEach((id,index)=>{const t=entries.find(entry=>entry.kind==='track'&&entry.id===id);if(t)queue.append(button((index+1)+' · '+t.title,()=>audio('jump',{index})));});frame.append(queue);
  const resolve=node('div');frame.append(resolve);
  let conflictKey;
  player=s=>{
    if(s.reader!==e.reader)return;
    const key=s.conflictVersionChanged || s.conflict
      ? [s.item.ID,s.conflict?.ContentVersion,s.conflict?.Revision,s.conflictVersionChanged].join(':') : null;
    if(key!==conflictKey){
      conflictKey=key;
      resolve.replaceChildren();
      if(s.conflictVersionChanged){
        resolve.append(node('p','音频文件已更新。请在离线书架处理旧位置。'),
          button('返回离线书架',()=>{audio('close');leave();}));
      }else if(s.conflict)resolve.append(node('p','服务器已听到 '+clock(s.conflict.Position)),
        button('采用服务器位置',()=>audio('resolve',{keep:false})),
        button('保留本机位置',()=>audio('resolve',{keep:true})));
    }
    if(current!==s.item.ID){current=s.item.ID;remember(current);const next=entries.find(a=>a.kind==='track'&&a.id===current);if(next){frame.firstChild.replaceWith(artwork(next));change(next,{last:Date.now()});}}
    title.textContent=name.textContent=s.item.Title;info.textContent=[s.item.Artist,s.item.Album,`${s.index+1} / ${s.total}`].filter(Boolean).join(' · ');
    if(!seeking){bar.max=s.duration||1;bar.value=s.position;}toggle.textContent=s.playing?'暂停':'播放';
    status.textContent=clock(s.position)+' / '+clock(s.duration)+(s.pending?' · 待同步':'')+(s.error?' · '+s.error:'');if(!s.sleeping)sleep.value='0';
  };
  if(playing?.item.ID===e.id&&playing.offlineQueue)player(playing);else audio('load',{id:e.id,queue:items,rate:+rate.value,mode:mode.value,autoplay:read(migrationKey(e))?.version!==e.record.ContentVersion});
}
function turn(forward){if(view?.turn)view.turn(forward);else if(opened&&!opened.media)main.scrollBy(0,main.clientHeight*(forward ? .86 : -.86));}
$('#prev').onclick=()=>turn(false);$('#next').onclick=()=>turn(true);
async function show(e,override) {
  close();opened=e;change(e,{last:Date.now()});wake=new AbortController();
  const session=generation;let refreshHighlights=()=>{};main.className='reading';title.textContent=e.title;back.textContent='离线书架';
  const reference=read(migrationKey(e));
  if(reference?.version===e.record.ContentVersion){
    const hint=node('p','旧版停在 '+reference.label+'。请在新版确认位置后翻页、滚动或拖动进度。');
    const dismiss=button('关闭旧位置提示',()=>{localStorage.removeItem(migrationKey(e));hint.remove();dismiss.remove();});
    main.append(hint,dismiss);
  }
  if(e.kind==='track')return play(e);
  const {id,reader,key}=e,url='/local/'+key,p=override||position(e);
  let format=e.format;
  let fallbackStatus;
  function reportLocatorFallback() {
    if(fallbackStatus)return;
    fallbackStatus=node('small','原定位已失效，已按已有位置恢复');
    fallbackStatus.setAttribute('role','status');tools.append(fallbackStatus);
  }
  main.addEventListener('wb:locatorFallback',reportLocatorFallback,{signal:wake.signal});
  let here=p,zoom=read('wackybooks-reader-zoom',100);
  function save(Position,Progress,Locator,completed){
    if(session!==generation)return;
    here={Position,Progress,Locator,ID:id,ReaderKey:reader,Device:'Android 离线',BaseRevision:p.BaseRevision??p.Revision,ContentVersion:p.ContentVersion,MutationID:uuid()};
    write(progressKey(e),{kind:'book',id,title:e.title,data:here});
    if(completed)change(e,{completedEnd:{version:p.ContentVersion,position:Position,cfi:Locator?.CFI}});
    else if(completed===false && prefs(e).completedEnd)change(e,{completedEnd:null});
    refreshHighlights();
  }
  const Visit=uuid();let last=performance.now(),ElapsedMS=0;
  flush=()=>{const now=performance.now();if(last!=null)ElapsedMS=Math.min(86400000,ElapsedMS+Math.min(30000,Math.round(now-last)));last=document.hidden?null:now;
    if(ElapsedMS && e.kind!=='local')write('wackybooks:offline:'+reader+':time-'+Visit,{Visit,ID:id,ElapsedMS,ReaderKey:reader,ContentVersion:p.ContentVersion});};
  const checkpoint=()=>{media?.flush?.();flush?.();};
  document.addEventListener('visibilitychange',()=>{if(document.hidden)checkpoint();else flush?.();},{signal:wake.signal});
  window.addEventListener('pagehide',checkpoint,{signal:wake.signal});
  const timer=setInterval(flush,5000);wake.signal.onabort=()=>clearInterval(timer);
  const scale=doc=>{if(doc?.documentElement)zoomText(doc,zoom);};
  const setZoom=value=>{
    const article=main.querySelector(':scope > .article');
    const Text=article && visibleTextPosition(main,article);
    zoom=Math.max(50,Math.min(200,value));write('wackybooks-reader-zoom',zoom);main.style.fontSize=zoom+'%';
    for(const frame of main.querySelectorAll('iframe'))if(frame.contentDocument)scale(frame.contentDocument);
    view?.relayout?.();
    if(Text)restoreTextPosition(main,article,{...here.Locator,Text});
  };
  const resize=d=>setZoom(zoom+d);
  main.style.fontSize=zoom+'%';
  if(!e.media){
    send('reading',{value:true});tools.hidden=false;
    const gestureDocs=new WeakSet();
    if(format!=='pdf')touchPaging(main,wake.signal,turn);
    const sections=()=>view?.sectionText?view:e.offsets?{
      titles:{length:e.offsets.length-1},sectionText:async i=>{
        const text=await (await fetch(url+'?part='+i,{signal:wake.signal})).text();
        return format==='chm'?new DOMParser().parseFromString(JSON.parse(text),'text/html').body.textContent:text;
      }}:null;
    const root=()=>view?.frame?.(format==='txt'?0:here.Position)?.body||main.querySelector('.article')||main.querySelector('iframe')?.contentDocument?.body;
    async function search(){
      const q=prompt('查找正文');if(!q?.trim())return;
      if(format==='pdf'){
        if(!searchPDF(main.querySelector('iframe'),q))alert('请等待 PDF 加载完成');
        return;
      }
      const source=sections()||(root()?{titles:{length:1},sectionText:()=>root().textContent}:null);
      if(!source){alert('此文件没有可检索的正文');return;}
      const controller=new AbortController();dialog.addEventListener('close',()=>controller.abort(),{once:true});
      const list=node('div');panel('搜索正文',list);
      const load=async cursor=>{
        list.replaceChildren(node('p','正在搜索…'));
        try{
          const {hits,next}=await searchSections(q,source.titles.length,source.sectionText,controller.signal,cursor);
          if(controller.signal.aborted||generation!==session)return;
          list.replaceChildren(node('p',hits.length?'本批 '+hits.length+' 处':'正文中没有匹配结果'));
          for(const h of hits)list.append(button((h.index+1)+' · '+h.snippet,async()=>{
            dialog.close();if(format!=='txt'||!source.frame)await view?.go?.(h.index);
            for(let i=0;i<40;i++){
              await new Promise(resolve=>setTimeout(resolve,75));if(generation!==session)return;
              const el=source.frame?source.frame(h.index)?.body:root();if(!el)continue;
              const r=textRange(el,h.quote,h.offset);if(!r)continue;
              if(source.locate)source.locate(h.index,r);else main.scrollTop+=r.getBoundingClientRect().top-main.getBoundingClientRect().top-50;
              const sel=el.ownerDocument.getSelection();sel.removeAllRanges();sel.addRange(r);return;
            }
          }));
          if(next)list.append(button('继续搜索',()=>load(next)));
        }catch{if(!controller.signal.aborted)list.replaceChildren(node('p','无法读取章节'));}
      };
      await load();
    }
    const speechKey=storeKey(e)+':narration-offline';
    function continuous(resume=false){
      const source=sections();
      if(!source)return;
      const start=format==='txt'&&source.frame?0:here.Position;
      audio('pause');dialog.close();
      narrate(source,start,i=>view.go(i),send,Number(read('wb-read-rate',1)),message=>alert(message),
        {key:speechKey,version:p.ContentVersion,resume});
    }
    let preparingSpeech=false;
    async function backgroundSpeech(){
      const source=sections();if(!source || preparingSpeech)return;
      const generation=session;
      const start=format==='txt'&&source.frame?0:here.Position;
      audio('pause');stopNarration(send);preparingSpeech=true;
      try{
        await backgroundNarrate(source,start,send,Number(read('wb-read-rate',1)),{
          key:speechKey,version:p.ContentVersion,active:()=>generation===session
        });
        if(generation===session)dialog.close();
      }catch(e){if(generation===session)alert(e.message);}
      finally{preparingSpeech=false;}
    }
    const options=()=>{
      const brightnessLabel=node('label','屏幕亮度');
      const slider=Object.assign(node('input'),{type:'range',min:0,max:100,value:brightness});
      const onBrightness=value=>{brightness=value;send('readingBrightness',{value:value>0?value/100:-1});};
      slider.onchange=()=>onBrightness(Number(slider.value));brightnessLabel.append(slider);
      const system=button('跟随系统',()=>{slider.value='0';onBrightness(0);});
      const pdfLayout=select(pdfDisplayModes,pdfDisplayMode(),value=>
        setPDFDisplay(main.querySelector('iframe')?.contentWindow?.PDFViewerApplication,value));
      pdfLayout.setAttribute('aria-label','PDF 显示方式');
      const speed=select({'0.5':'0.5×',1:'1×',1.5:'1.5×',2:'2×'},read('wb-read-rate',1),v=>write('wb-read-rate',+v));
      speed.setAttribute('aria-label','朗读速度');
      const autoRate=select(autoScrollRates,autoScrollRate(read(autoScrollRateKey,1)),v=>write(autoScrollRateKey,autoScrollRate(v)));
      autoRate.setAttribute('aria-label','自动翻阅速度');
      const custom=localStorage.getItem('wb-custom-font');
      const picker=Object.assign(node('input'),{type:'file',accept:'.ttf,.otf,.woff,.woff2',hidden:true});
      picker.onchange=async()=>{try{await importFont(picker.files[0]);options();decorate();}catch(e){alert('无法设置字体。'+e.message);}};
      const colors=node('div');
      for(const [key,label,fallback] of [['wb-bg','背景','#f5ebd5'],['wb-ink','文字','#372c20']]){
        const input=Object.assign(node('input'),{type:'color',value:localStorage.getItem(key)||fallback});
        input.oninput=()=>{localStorage.setItem(key,input.value);decorate();};colors.append(node('span',label),input);
      }
      colors.hidden=localStorage.getItem('wb-paper')!=='custom';
      const font=select({'':'默认字体',serif:'衬线','sans-serif':'无衬线',monospace:'等宽',...(custom?{WBLocal:custom}:{})},localStorage.getItem('wb-font')||'',v=>{localStorage.setItem('wb-font',v);decorate();});
      const line=select({0:'默认行距',1.4:'1.4 倍',1.7:'1.7 倍',2:'2 倍',2.4:'2.4 倍'},read('wb-line',0),v=>{write('wb-line',+v);decorate();});
      const paper=select(paperThemes,localStorage.getItem('wb-paper')||'auto',v=>{localStorage.setItem('wb-paper',v);colors.hidden=v!=='custom';decorate();});
      paper.setAttribute('aria-label','阅读主题');
      const margin=select({0:'默认边距',8:'8 px',16:'16 px',24:'24 px',32:'32 px'},read('wb-margin',0),v=>{write('wb-margin',+v);decorate();});
      const touchOptions=node('div');
      const gesture=select(touchModes,localStorage.getItem('wb-turn')||'swipe',v=>{
        localStorage.setItem('wb-turn',v);drawTouch(v);
      });
      gesture.setAttribute('aria-label','翻页手势');
      function drawTouch(mode){
        touchOptions.replaceChildren();
        if(['edges','reverse','custom'].includes(mode)){
          const width=select(touchEdgeSizes,touchEdgeSetting('size'),v=>saveTouchEdge('size',v));
          width.setAttribute('aria-label','点击区宽度');touchOptions.append(width);
        }
        if(mode==='custom')for(const [side,label] of [['left','左侧动作'],['right','右侧动作']]){
          const action=select(touchEdgeActions,touchEdgeSetting(side),v=>saveTouchEdge(side,v));
          action.setAttribute('aria-label',label);touchOptions.append(action);
        }
      }
      drawTouch(gesture.value);
      panel('阅读设置',brightnessLabel,system,...(format==='pdf'?[pdfLayout]:[font,picker,button('导入字体',()=>picker.click()),...(custom?[button('移除字体',async()=>{await forgetFont();options();decorate();})]:[]),line,paper,colors,margin]),gesture,touchOptions,node('p','朗读速度'),speed,button('朗读',()=>{
        const text=root()?.innerText;if(!text)return alert('当前内容没有可朗读的文字');audio('pause');stopNarration(send);readAloud(text,send,+speed.value);dialog.close();
      }),...(sections()?[button('从本章连续朗读',()=>continuous()),button('后台朗读或继续',backgroundSpeech),
        button('停止后台朗读',()=>send('narrationStop')),
        ...(narrationBookmark(speechKey,p.ContentVersion)?[button('继续上次朗读',()=>continuous(true))]:[])]:[]),button('停止朗读',()=>stopNarration(send)),autoRate,button(stopAuto?'停止自动翻阅':'自动翻阅',()=>{
        dialog.close();
        if(stopAuto){stopAuto();return;}
        stopAuto=startAutoScroll({
          container:()=>main.querySelector(':scope > .article')?main:null,
          atEnd:()=>view?.atEnd?.()===true,
          canTurn:()=>!!view?.turn,
          advance:()=>turn(true),
          paused:()=>dialog.open || session!==generation || view?.loading?.(),
          rate:()=>read(autoScrollRateKey,1),
          stopped:()=>{stopAuto=null;},
        });
      }));
    };
    const highlights=new Map();
    function annotationLayers(){
      if(format==='pdf')return pdfTextLayers(main.querySelector('iframe')?.contentDocument);
      const layers=chapterTextLayers(view?.frame,[here.Position,here.Position-1,here.Position+1,...(prefs(e).marks||[]).map(m=>m.Position)],format);
      const body=main.querySelector('.article');
      if(body)layers.push({root:body,position:here.Position});
      return layers;
    }
    function decorate(){
      if(session!==generation)return;
      const el=format==='pdf'?null:root();
      if(el){
        const doc=el.ownerDocument;
        let style=doc.getElementById('offline-style');
        if(!style){style=doc.createElement('style');style.id='offline-style';doc.head.append(style);}
        const line=read('wb-line',0),font=localStorage.getItem('wb-font'),selector=doc===document?'.article':'body';
        if(doc!==document&&!gestureDocs.has(doc)){gestureDocs.add(doc);touchPaging(doc,wake.signal,turn,false);}
        style.textContent=paperStyle(selector,localStorage.getItem('wb-paper'),read('wb-margin',0))+selector+','+selector+' :is(p,pre,li){'+(line>0?'line-height:'+Number(line)+'!important;':'')+fontStyle(doc,font)+'}';
      }
      paintHighlights(highlights,annotationLayers(),prefs(e).marks||[],here.ContentVersion);
    }
    const decorateSoon=()=>{clearTimeout(decorationTimer);decorationTimer=setTimeout(decorate,120);};
    refreshOpenHighlights=refreshHighlights=decorateSoon;
    const signal=wake.signal;
    if(format==='pdf')watchPDFLayers(main,()=>{
      const reader=main.querySelector('iframe')?.contentDocument?.querySelector('#viewerContainer');
      if(reader&&!gestureDocs.has(reader)){gestureDocs.add(reader);touchPaging(reader,signal,turn,false);}
      decorateSoon();
    },signal);
    main.addEventListener('load',decorateSoon,{capture:true,signal});dialog.addEventListener('close',decorateSoon,{signal});
    const observer=new MutationObserver(decorateSoon);
    observer.observe(main,{childList:true,subtree:true});
    signal.addEventListener('abort',()=>{observer.disconnect();paintHighlights(highlights,[],[]);},{once:true});
    const zoomGroup=node('div','','reader-zoom');zoomGroup.setAttribute('role','group');zoomGroup.setAttribute('aria-label','阅读缩放');
    const smaller=button('−',()=>{resize(-10);updateZoom();}),larger=button('+',()=>{resize(10);updateZoom();});
    const reset=button('',()=>{setZoom(100);updateZoom();});
    smaller.setAttribute('aria-label','缩小');larger.setAttribute('aria-label','放大');
    function updateZoom(){smaller.disabled=zoom<=50;larger.disabled=zoom>=200;reset.textContent=zoom+'%';reset.setAttribute('aria-label','当前缩放 '+zoom+'%，恢复至 100%');}
    zoomGroup.append(smaller,reset,larger);updateZoom();
    const add=button('记一笔',()=>{
      const selected=annotationSelection(annotationLayers(),here.Position);
      const text=Object.assign(node('textarea'),{placeholder:'输入笔记，留空保存书签',maxLength:2500});
      const color=highlightPicker('gold');
      const Position=selected?.Position??here.Position;
      const Locator=Position===here.Position?here.Locator:undefined;
      panel('添加书签或笔记',...(selected?[node('p',selected.Quote),color]:[]),text,button('保存',()=>{
        saveMark(e,{UID:uuid(),Note:text.value,Quote:selected?.Quote||'',Offset:selected?.Offset||0,Color:color.value,
          Position,Locator,ContentVersion:p.ContentVersion});
        dialog.close();decorateSoon();
      },'primary'));
    });
    add.onmousedown=event=>event.preventDefault();
    tools.append(...(format==='pdf'?[]:[zoomGroup]),button('查找',search),button('设置',options),add,button('书签',()=>markList(e,here)));

  }
  try {
    if(e.media){
      audio('pause');const el=media=node(e.audio?'audio':'video');el.controls=true;el.src=url;
      let resume=p.Progress===100?0:p.Position||0;
      let watching=false,native=false,stamp=0,lastPoint;
      const restore=(position)=>{
        resume=position;
        watching=false;lastPoint=null;
        if(el.readyState>=1){
          resume=resume<el.duration?resume:0;
          el.currentTime=resume;
        }
      };
      let compatible, timer, failure;
      function fallback(message){
        if(!failure){failure=node('p');failure.setAttribute('role','status');tools.append(failure);tools.hidden=false;}
        failure.textContent=message;
        if(e.kind!=='local'&&!compatible){
          const control=button('下载兼容副本',()=>{
            if(!navigator.onLine){failure.textContent='恢复网络后可下载兼容副本，当前副本会保留。';return;}
            compatible.request=uuid();control.disabled=true;failure.textContent='正在加入下载队列…';
            send('compatibleVideo',{key,request:compatible.request,enqueue:true});
          });
          compatible={control};tools.append(control);
        }
      }
      function prepareNative(){
        if(native)return;
        el.pause();
        el.flush();
        const at=el.ended || here.Progress===100 ? 0 : el.readyState>=1 ? el.currentTime : resume;
        native=true;
        send('video',{id,position:Math.floor(at)});
      }
      if(e.kind!=='local'){tools.hidden=false;tools.append(button('原生播放',prepareNative));}
      if(e.sdrFrom==='PQ'||e.sdrFrom==='HLG'){tools.hidden=false;tools.append(node('small','HDR 转 SDR · '+e.sdrFrom));}
      const checkCompatible=()=>send('compatibleVideo',{key,request:compatible.request,saved:e.saved});
      wake.signal.addEventListener('abort',()=>clearTimeout(timer),{once:true});
      el.compatibleResult=result=>{
        if(!compatible||result.request!==compatible.request)return;
        clearTimeout(timer);
        if(result.status==='ready'&&result.item?.key===key){
          const item=result.item;
          failure.textContent='兼容副本下载完成。';compatible.control.remove();
          tools.append(button('打开兼容副本',()=>show(item,item.record.ContentVersion===here.ContentVersion?here:undefined),'primary'));
        }else if(['queued','running','waiting','wifi'].includes(result.status)){
          failure.textContent=result.status==='wifi'?'等待 Wi-Fi 下载兼容副本…':'正在下载兼容副本，原副本仍可用。';
          timer=setTimeout(checkCompatible,2500);
        }else{
          failure.textContent='兼容副本未下载完成。'+(result.error||'可在联网后重试。');
          compatible.control.disabled=false;
        }
      };
      el.native=s=>{
        native=!s.closed;
        if(Number.isFinite(s.position))save(s.position,s.progress,undefined,s.progress===100);
        if(s.closed)restore(here.Progress===100?0:here.Position||0);
        if(s.offlineFailure)fallback('原生播放器打不开当前副本。可以尝试页面播放或下载兼容副本。');
      };
      if(e.subtitle)el.append(Object.assign(node('track'),{kind:'subtitles',src:'/sub/'+key,default:true,label:e.subtitleLabel||'离线字幕'}));
      for(const t of e.subtitles||[])el.append(Object.assign(node('track'),{kind:'subtitles',src:'/sub/'+key+'?index='+t.index,label:t.label}));
      el.onloadedmetadata=()=>restore(resume);
      el.onplaying=()=>{if(!native){watching=true;el.flush();}};
      el.flush=()=>{
        if(native||el.readyState<1||!Number.isFinite(el.currentTime))return;
        // Restoring the last position can also fire seeking and timeupdate.
        const at=el.currentTime;
        if(!watching&&Math.abs(at-resume)<0.05)return;
        watching=true;
        const position=Math.floor(at),progress=el.ended?100:Number.isFinite(el.duration)&&el.duration>0?Math.min(99,Math.floor(100*at/el.duration)):null;
        stamp=Date.now();
        if(lastPoint?.[0]===position&&lastPoint[1]===progress)return;
        save(position,progress,undefined,el.ended);lastPoint=[position,progress];
      };
      el.onpause=el.onended=el.onseeking=el.onseeked=el.flush;
      el.ontimeupdate=()=>{if(Date.now()-stamp>5000)el.flush();};
      el.onerror=()=>{if(opened===e)fallback(e.kind==='local'?'设备无法解码此文件，请转换为兼容格式后重新导入。':'页面播放器打不开当前副本。可尝试原生播放或下载兼容副本。');};main.append(el);return;
    }
    if(e.image){const img=Object.assign(node('img','','image'),{src:url});img.onload=()=>save(0,100);main.append(img);return;}
    if(format==='pdf'){
      const frame=node('iframe');document.addEventListener('webviewerloaded',event=>{
        if(event.detail.source!==frame.contentWindow)return;
        const app=frame.contentWindow.PDFViewerApplication;
        app.initializedPromise.then(()=>app.eventBus.on('documentinit',()=>{
          restorePDFDisplay(app);
          app.page=Math.min(app.pagesCount,p.Position+1);view={atEnd:()=>app.page>=app.pagesCount,
            turn:f=>{app.page=Math.min(app.pagesCount,Math.max(1,app.page+(f?1:-1)));}};
          app.eventBus.on('pagechanging',({pageNumber})=>{
            const complete=pageNumber===app.pagesCount;
            save(pageNumber-1,complete?100:Math.min(99,Math.floor(100*pageNumber/app.pagesCount)),{V:1},complete);
          },{signal:wake.signal});
          directoryControl({items:()=>pdfDirectory(app,wake.signal),page:()=>app.page-1,count:()=>app.pagesCount,
            titleAt:i=>'第 '+(i+1)+' 页',jump:i=>{app.page=i+1;},navigate:item=>{
              if(item.target)void app.pdfLinkService.goToDestination(item.target);
              else app.page=item.index+1;
            },signal:wake.signal});
        }));
      },{signal:wake.signal});frame.src='/vendor/pdfjs/web/viewer.html?file='+encodeURIComponent(url)+'#page='+(p.Position+1);main.append(frame);return;
    }
    const article=node('div','','article');
    if(e.offsets||format==='csv'){
      let rows,index=-1,pages=e.offsets?.length-1,load=0;
      if(!e.offsets){const {default:Papa}=await import('/vendor/readers/csv.js');rows=Papa.parse(await (await fetch(url)).text(),{delimiter:',',skipEmptyLines:'greedy'}).data;pages=Math.max(1,Math.ceil((rows.length-1)/50));}
      if(session!==generation)return;
      let lastTop=0;
      const go=async (i, fragment, resume)=>{
        if(i<0||i>=pages)return;const step=++load;
        if(i!==index&&rows){const table=node('table');for(const row of [rows[0],...rows.slice(i*50+1,i*50+51)]){const tr=node('tr');for(const text of row)tr.append(node('td',text));table.append(tr);}article.replaceChildren(table);}
        else if(i!==index){const part=await fetch(url+'?part='+i);const text=await part.text();if(session!==generation||step!==load)return;
          if(format==='chm'){const {purify}=await import('/vendor/readers/prose.js');if(session!==generation||step!==load)return;article.innerHTML=purify.sanitize(JSON.parse(text),{FORBID_TAGS:['style','iframe','form','object','embed']});}
          else article.replaceChildren(node('pre',text));}
        const Anchor=fragment?.slice(0,256);
        if(!restoreTextPosition(main,article,resume??(Anchor?{Anchor}:null))&&(resume?.Text||resume?.Anchor||Anchor))reportLocatorFallback();
        lastTop=main.scrollTop;
        if(index>=0){
          const {Ratio,percent}=sectionProgress(main,i,pages);
          save(rows?i*50:i,percent,{...scrollLocator(main,article,Ratio,e.encoding),Anchor},i===pages-1 && Ratio===1);
        }
        index=i;footer.querySelector('span').textContent=(i+1)+' / '+pages;
      };
      article.onclick=ev=>{const a=ev.target.closest('[data-chapter]');if(a){ev.preventDefault();choose(+a.dataset.chapter,a.dataset.fragment);}};
      let changing=0;
      async function choose(...args){changing++;try{return await go(...args);}finally{changing--;}}
      main.append(article);view={go:choose,atEnd:()=>index===pages-1,loading:()=>changing>0,turn:f=>choose(index+(f?1:-1))};
      if(rows){view.titles={length:pages};view.sectionText=i=>[rows[0],...rows.slice(i*50+1,i*50+51)].flat().join('');}
      directoryControl({items:e.outline,page:()=>Math.max(0,index),count:()=>pages,
        titleAt:i=>e.titles?.[i]||(rows?'第 '+(i+1)+' 页':'第 '+(i+1)+' 节'),
        jump:choose,navigate:item=>choose(item.index,item.fragment),signal:wake.signal});
      const start=Math.max(0,Math.min(pages-1,rows?Math.floor(p.Position/50):p.Position));
      await go(start,undefined,p.Locator);
      if(session===generation){
        footer.hidden=false;
        main.addEventListener('scroll',()=>{
          if(main.scrollTop===lastTop)return;
          lastTop=main.scrollTop;
          const {Ratio,percent}=sectionProgress(main,index,pages);
          save(rows?index*50:index,percent,scrollLocator(main,article,Ratio,e.encoding),index===pages-1 && Ratio===1);
        },{signal:wake.signal});
      }
      return;
    }
    let response=await fetch(url,{signal:wake.signal});if(!response.ok||session!==generation)throw Error();
    if(['docx','pptx','xlsx','odt','odp','ods','cbt'].includes(format)){
      const signal=wake.signal,docs=await import('./documents.js');
      if(format==='cbt'){response=await docs.comic(response,signal);format='cbz';}
      else {response=new Response(await docs.officeText(response,format,signal));format='text';title.textContent=e.title+' · 文本预览';}
      if(session!==generation)return;
    }
    if(!['epub','txt','cbz','mobi','fb2','azw','azw3'].includes(format)){
      const text=await response.text();if(format==='md'){const {renderMarkdown}=await import('/vendor/readers/markdown.js');article.innerHTML=renderMarkdown(text);}else article.append(node('pre',text));
      if(session!==generation)return;
      main.append(article);
      if(!restoreTextPosition(main,article,p.Locator,p.Position)&&p.Locator?.Text)reportLocatorFallback();
      let lastTop=main.scrollTop;
      if(format==='md'){
        const headings=markdownDirectory(article);
        if(headings.length)directoryControl({items:headings,page:()=>0,count:()=>1,jump:()=>{main.scrollTop=0;},
          titleAt:()=> 'Markdown 标题',
          current(tree){
            let item;
            const y=main.getBoundingClientRect().top+16;
            function scan(entries){for(const e of entries){if(e.element.getBoundingClientRect().top<=y)item=e;scan(e.children);}}
            scan(tree);return item;
          },navigate:item=>{item.element.scrollIntoView({block:'start'});},signal:wake.signal});
      }
      main.addEventListener('scroll',()=>{
        if(main.scrollTop===lastTop)return;
        lastTop=main.scrollTop;
        const {Ratio,percent}=sectionProgress(main,0,1);
        save(Math.round(main.scrollTop),percent,scrollLocator(main,article,Ratio,e.encoding));
      },{signal:wake.signal});
      return;
    }
    let moved=false,currentIndex=p.Position,count=0,reachedEnd=false;
    for(const type of ['pointerdown','touchstart','keydown'])main.addEventListener(type,()=>{moved=true;},{signal:wake.signal,passive:true});
    const update=(i,n,percent,cfi,complete)=>{if(session!==generation)return;currentIndex=i;count=n;reachedEnd=complete===true;footer.querySelector('span').textContent=(i+1)+' / '+n;if(moved)save(i,complete?100:Math.min(99,percent),{V:1,CFI:cfi,Encoding:e.encoding},complete);};
    const fail=()=>{if(session===generation)main.append(node('p','无法加载章节'));};
    const reader=['txt','epub'].includes(format)?await (await import('/prose-reader.js')).openProse(main,response,format,p.Position,wake.signal,update,fail,scale,p.Locator?.CFI):
      await (await import('/vendor/readers/foliate.js')).openFoliate(main,response,p.Position,(i,n,f,cfi)=>update(i,n,Math.round(f*100),cfi,i===n-1 && f>=1),fail,wake.signal,format,scale,p.Locator?.CFI);
    if(session!==generation){reader.destroy();return;}
    directoryControl({items:reader.outline,page:()=>currentIndex,count:()=>count,
      titleAt:i=>format==='txt'?'第 '+(i+1)+' 页':reader.titles?.[i]||'第 '+(i+1)+' 项',
      jump:i=>{moved=true;reader.go(i);},
      navigate:item=>{moved=true;if(item.target!=null)reader.goOutline(item.target);else reader.go(item.index);},
      signal:wake.signal});
    view={...reader,atEnd:()=>reachedEnd,go:i=>{moved=true;reader.go(i);},locate:reader.locate?((i,r)=>{moved=true;reader.locate(i,r);}):undefined,turn:f=>{moved=true;reader.turn(f);}};footer.hidden=false;refreshHighlights();
  } catch {if(session===generation)main.append(node('p','文件无法打开，请联网后重新下载或使用兼容播放。'));}
}
send('list');
