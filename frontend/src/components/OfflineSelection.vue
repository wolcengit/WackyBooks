<script>
import { reactive } from 'vue';
const basket = reactive(new Map());
let reader;
</script>
<script setup>
import { computed, ref, watch } from 'vue';
import { useAppContext } from '../context.js';
import { canDownload, enqueue } from '../platform/download.js';
const props=defineProps({ items:Array });
const { session }=useAppContext();
const dialog=ref(null);
const key=x=>(x.Kind?'track':'book')+'-'+x.ID;
const choices=computed(()=>props.items.filter(canDownload));
watch(()=>session.identity.value?.readerKey, owner=>{
  if(owner!==reader){basket.clear();reader=owner;}
},{immediate:true});
function add(item,yes){ if(yes)basket.set(key(item),item);else basket.delete(key(item)); }
function download(){if(enqueue([...basket.values()])){basket.clear();dialog.value.close();}}
</script>
<template>
  <button v-if="choices.length || basket.size" @click="dialog.showModal()">多选{{ basket.size ? ' · '+basket.size : '' }}</button>
  <dialog ref="dialog" class="pick" @click.self="dialog.close()">
    <header><strong>选择离线内容</strong><button @click="dialog.close()">关闭</button></header>
    <div><button @click="choices.forEach(x=>add(x,true))">全选本页</button><button @click="basket.clear()">全部清空</button></div>
    <label v-for="x in choices" :key="key(x)"><input type="checkbox" :checked="basket.has(key(x))" @change="add(x,$event.target.checked)">{{ x.DisplayName || x.Title }}</label>
    <footer><button @click="dialog.close()">跨页继续选</button><button :disabled="!basket.size" @click="download">下载所选 {{ basket.size }} 项</button></footer>
  </dialog>
</template>
<style scoped>
.pick{margin:auto;padding:0 16px;width:min(420px,94vw);max-height:80dvh;border:1px solid var(--line);border-radius:16px;background:var(--panel);color:var(--ink);overflow:auto;text-align:left}
.pick header,.pick footer,.pick label,.pick div{display:flex;align-items:center;gap:8px;min-height:44px;overflow-wrap:anywhere;white-space:normal;border-bottom:1px solid var(--line)}
.pick header,.pick footer{position:sticky;top:0;justify-content:space-between;background:var(--panel);padding:6px 0}.pick footer{top:auto;bottom:0}.pick button{font-size:14px;padding:8px;color:var(--accent-dark)}.pick footer button:last-child{background:var(--accent);color:var(--panel);border-radius:8px}.pick input{accent-color:var(--accent);flex:none;width:18px;height:18px}
</style>
