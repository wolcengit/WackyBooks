<script setup>
import { ref, onUnmounted } from 'vue';
import { useAppContext } from '../context.js';
import { notesText, saveText } from '../lib/readingTools.js';
import { client, send } from '../platform/index.js';
const { session: { api, identity }, reader, routing } = useAppContext();
const term=ref(''), results=ref([]), more=ref(false), busy=ref(false), error=ref(''), loaded=ref(false);
const editing=ref(null), draft=ref('');
let controller, query='';
async function load(append=false) {
  controller?.abort();
  const request=controller=new AbortController();
  if(!append){results.value=[];query=term.value.trim();more.value=false;editing.value=null;}
  busy.value=true;error.value='';
  try {
    const params=new URLSearchParams({all:1,q:query,offset:results.value.length});
    const data=await (await api('/api/annotations?'+params,'GET',undefined,false,request.signal)).json();
    if(request!==controller)return;
    results.value.push(...data.items);more.value=data.more;loaded.value=true;
  }catch(e){if(!request.signal.aborted)error.value=e.message;}
  finally{if(controller===request)busy.value=false;}
}
onUnmounted(()=>controller?.abort());
function open(row){
  reader.jumpFromLibrary({...row.Mark,ID:row.ID});
  routing.go('read',row.ID);
}
async function change(row,remove=false,copy=false){
  if(remove && !confirm('删除这条书签或笔记？'))return;
  const uid=()=>crypto.getRandomValues(new Uint32Array(4)).join('-');
  const data={...row.Mark,Note:remove?row.Mark.Note:draft.value,Delete:remove,ReaderKey:identity.value.readerKey,MutationID:uid()};
  if(copy){data.UID=uid();data.Revision=0;}
  busy.value=true;error.value='';
  try {
    await api('/api/annotations?id='+row.ID,'POST',data);
    await load();
  }catch(e){error.value=e.message;if(e.current && !remove)editing.value.conflict=true;}
  finally{busy.value=false;}
}
function exportPage(){
  const text=results.value.map(r=>notesText(r.Title,[r.Mark])).join('\n\n');
  saveText('书签与笔记.md',text,client.capabilities>=3?send:null);
}
</script>
<template>
  <details @toggle="event=>{if(event.target.open&&!loaded&&!busy)load()}">
    <summary>全库书签与笔记</summary>
    <form @submit.prevent="load()"><input v-model="term" type="search" maxlength="120" placeholder="搜索书名、笔记或摘录"><button :disabled="busy">搜索</button></form>
    <p v-if="error" role="alert">{{ error }}</p>
    <p v-if="busy">正在读取…</p>
    <p v-else-if="loaded&&!results.length">没有匹配的记录</p>
    <button v-if="results.length" @click="exportPage">导出已加载的 {{ results.length }} 条记录</button>
    <article v-for="row in results" :key="row.ID+'-'+row.Mark.UID">
      <button class="entry" @click="open(row)">{{ row.Title }} · 位置 {{ row.Mark.Position+1 }}</button>
      <blockquote v-if="row.Mark.Quote">{{ row.Mark.Quote }}</blockquote>
      <template v-if="editing===row">
        <textarea v-model="draft" aria-label="编辑笔记" maxlength="2500" />
        <button :disabled="busy" @click="change(row)">保存修改</button>
        <button v-if="row.conflict" :disabled="busy" @click="change(row,false,true)">另存副本</button>
        <button :disabled="busy" @click="editing=null">取消</button>
      </template>
      <template v-else>
        <p v-if="row.Mark.Note">{{ row.Mark.Note }}</p>
        <button :disabled="busy" @click="editing=row;draft=row.Mark.Note">编辑</button>
        <button :disabled="busy" @click="change(row,true)">删除</button>
      </template>
    </article>
    <button v-if="more" :disabled="busy" @click="load(true)">加载更多</button>
  </details>
</template>
<style scoped>
summary{font-size:1.1rem;font-weight:600;cursor:pointer}form{display:flex;gap:8px;margin:14px 0}input,textarea{background:var(--paper);min-width:0;width:100%;padding:9px}input,textarea,button{border:1px solid var(--line);border-radius:9px;color:inherit}button{color:var(--accent-dark);padding:9px 12px;flex:none;margin-right:6px}article{border-top:1px solid var(--line);margin:14px 0;padding-top:10px}p,blockquote{white-space:pre-wrap;margin:8px 0}blockquote{color:var(--muted);border-left:3px solid var(--line);padding-left:10px}.entry{display:block;text-align:left;border:none;padding-left:0;font-weight:600}
</style>
