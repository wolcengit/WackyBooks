<script setup>
import { computed, ref, watch, onUnmounted } from 'vue';
import { useAppContext } from '../context.js';
import { notesText, saveText } from '../lib/readingTools.js';
import { android, client, send } from '../platform/index.js';
const { session: { api, identity }, reader, routing } = useAppContext();
const term=ref(''), applied=ref(''), results=ref([]), more=ref(false), busy=ref(false), error=ref(''), loaded=ref(false);
const editing=ref(null), draft=ref(''), conflict=ref(null);
const directExport=computed(()=>identity.value?.annotationExport&&(!android||client.annotationExport));
let controller,cursor='',offset=0;
const rowKey=row=>row.ID+'-'+row.Mark.UID;
async function load(append=false,query=term.value.trim()) {
  controller?.abort();
  const request=controller=new AbortController();
  if(!append){
    results.value=[];applied.value=query;more.value=false;editing.value=null;conflict.value=null;cursor='';offset=0;
  }
  busy.value=true;error.value='';
  try {
    const params=new URLSearchParams({all:1,q:applied.value,...(cursor?{cursor}:{offset})});
    const data=await (await api('/api/annotations?'+params,'GET',undefined,false,request.signal)).json();
    if(request!==controller)return;
    const seen=new Set(results.value.map(rowKey));
    results.value.push(...data.items.filter(row=>!seen.has(rowKey(row))));
    offset+=data.items.length;cursor=data.next||'';more.value=data.more;loaded.value=true;
  }catch(e){if(!request.signal.aborted)error.value=e.message;}
  finally{if(controller===request)busy.value=false;}
}
function clear(){
  controller?.abort();controller=undefined;
  results.value=[];more.value=busy.value=loaded.value=false;editing.value=conflict.value=null;term.value=applied.value=draft.value=error.value='';
  cursor='';offset=0;
}
watch(()=>identity.value?.readerKey,clear);
onUnmounted(clear);
function open(row){
  reader.jumpFromLibrary({...row.Mark,ID:row.ID});
  routing.go('read',row.ID);
}
function edit(row){
  editing.value=rowKey(row);draft.value=row.Mark.Note||'';conflict.value=null;error.value='';
}
async function change(row,{remove=false,copy=false,useLatest=false}={}){
  if(remove && !confirm('删除这条书签或笔记？'))return;
  const uid=()=>crypto.getRandomValues(new Uint32Array(4)).join('-');
  const owner=identity.value?.readerKey;
  const data={...row.Mark,Note:remove?row.Mark.Note:draft.value,Delete:remove,ReaderKey:owner,MutationID:uid()};
  if(useLatest)data.Revision=conflict.value.current.Revision;
  if(copy){data.UID=uid();data.Revision=0;}
  busy.value=true;error.value='';
  try {
    await api('/api/annotations?id='+row.ID,'POST',data);
    if(owner===identity.value?.readerKey)await load(false,applied.value);
  }catch(e){
    if(owner!==identity.value?.readerKey)return;
    error.value=e.message;
    conflict.value=e.status===409?{key:rowKey(row),current:e.current,remove,version:e.version}:null;
  }
  finally{if(owner===identity.value?.readerKey)busy.value=false;}
}
const exportURL=format=>'/api/annotations/export?'+new URLSearchParams({q:applied.value,format});
async function exportNotes(format){
  const ext='书签与笔记.'+format;
  if(!identity.value?.annotationExport){
    saveText(ext,results.value.map(r=>notesText(r.Title,[r.Mark],format==='md')).join('\n\n'),client.capabilities>=3?send:null);
    return;
  }
  busy.value=true;error.value='';
  const owner=identity.value.readerKey;
  try{
    const response=await api(exportURL(format));
    if(Number(response.headers.get('Content-Length'))>5000000)throw Error('此客户端的导出上限为 5 MB，请缩小范围或升级客户端');
    const text=await response.text();
    if(owner===identity.value?.readerKey)saveText(ext,text,send);
  }catch(e){if(owner===identity.value?.readerKey)error.value=e.message;}
  finally{if(owner===identity.value?.readerKey)busy.value=false;}
}
</script>
<template>
  <details @toggle="event=>{if(event.target.open&&!loaded&&!busy)load()}">
    <summary>全库书签与笔记</summary>
    <form @submit.prevent="load()"><input v-model="term" type="search" maxlength="120" placeholder="搜索书名、笔记或摘录"><button :disabled="busy">搜索</button></form>
    <p v-if="error" role="alert">{{ error }}</p>
    <p v-if="busy">正在读取…</p>
    <p v-else-if="loaded&&!results.length">没有匹配的记录</p>
    <div v-if="results.length" class="exports">
      <template v-for="(label,format) in {md:'Markdown',txt:'TXT'}" :key="format">
        <a v-if="directExport" class="button" :href="exportURL(format)">导出全部匹配结果（{{ label }}）</a>
        <button v-else :disabled="busy" @click="exportNotes(format)">
          导出{{ identity.annotationExport?'全部匹配结果':'已加载记录' }}（{{ label }}）
        </button>
      </template>
    </div>
    <article v-for="row in results" :key="rowKey(row)">
      <button class="entry" @click="open(row)">{{ row.Title }} · 位置 {{ row.Mark.Position+1 }}</button>
      <blockquote v-if="row.Mark.Quote">{{ row.Mark.Quote }}</blockquote>
      <template v-if="editing===rowKey(row)">
        <textarea v-model="draft" aria-label="编辑笔记" maxlength="2500" />
        <button :disabled="busy" @click="change(row)">保存修改</button>
        <button :disabled="busy" @click="editing=null;conflict=null;error=''">取消</button>
      </template>
      <template v-else>
        <p v-if="row.Mark.Note">{{ row.Mark.Note }}</p>
        <button :disabled="busy" @click="edit(row)">编辑</button>
        <button :disabled="busy" @click="change(row,{remove:true})">删除</button>
      </template>
      <section v-if="conflict?.key===rowKey(row)" class="conflict" aria-label="笔记冲突">
        <p v-if="conflict.version">源文件已更新，请打开图书后重新定位旧笔记。</p>
        <template v-else>
          <p>{{ conflict.current?.UID?'服务器版本 · '+(conflict.current.Note||conflict.current.Quote||'书签'):'这条记录已被删除。' }}</p>
          <button :disabled="busy" @click="load(false,applied)">使用服务器记录</button>
          <button v-if="conflict.remove&&conflict.current?.UID" :disabled="busy" @click="change(row,{remove:true,useLatest:true})">删除服务器版本</button>
          <template v-if="!conflict.remove">
            <button v-if="conflict.current?.UID" :disabled="busy" @click="change(row,{useLatest:true})">保留本机修改</button>
            <button :disabled="busy" @click="change(row,{copy:true})">另存副本</button>
          </template>
        </template>
      </section>
    </article>
    <button v-if="more" :disabled="busy" @click="load(true)">加载更多</button>
  </details>
</template>
<style scoped>
summary{font-size:1.1rem;font-weight:600;cursor:pointer}form{display:flex;gap:8px;margin:14px 0}input,textarea{background:var(--paper);min-width:0;width:100%;padding:9px}input,textarea,button{border:1px solid var(--line);border-radius:9px;color:inherit}button{color:var(--accent-dark);padding:9px 12px;flex:none;margin-right:6px}article{border-top:1px solid var(--line);margin:14px 0;padding-top:10px}p,blockquote{white-space:pre-wrap;margin:8px 0}blockquote{color:var(--muted);border-left:3px solid var(--line);padding-left:10px}.entry{display:block;text-align:left;border:none;padding-left:0;font-weight:600}
.exports{display:flex;flex-wrap:wrap;gap:.5rem}.conflict{margin-top:.6rem;padding:.6rem;border:1px solid var(--line);border-radius:.55rem;background:var(--paper)}
</style>
