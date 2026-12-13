<script setup>
import { computed, ref, watch } from 'vue';
import { ChevronLeft, ChevronRight, Film, Play, Search } from '@lucide/vue';
import { useAppContext } from '../context.js';
import { link, bookURL } from '../format.js';
import { clock } from '../composables/useAudio.js';
import MediaActions from '../components/MediaActions.vue';

const {
  session: { catalog, catalogLoaded, catalogError, loadCatalog, imageVersion, admin },
  routing: { parts, go },
} = useAppContext();
const library = computed(() => parts.value[1] || '');
const tab = computed(() => parts.value[2] === 'recent' ? 'recent' : 'all');
const format = computed(() => parts.value[3] || '');
const query = computed(() => parts.value[4] || '');
const page = computed(() => Math.max(1, parseInt(parts.value[5], 10) || 1));
const search = ref(query.value);
watch(query, value => { search.value = value; });
const libraries = computed(() => catalog.value.libraries.filter(l => l.Formats?.some(f => ['mp4', 'webm'].includes(f))));
const names = computed(() => new Map(libraries.value.map(l => [l.ID, l.Name])));
function browse({ lib = library.value, view = tab.value, type = format.value, q = query.value, number = 1 } = {}) {
  go('video', lib, view, type, q, number);
}
</script>

<template>
  <main class="content videos">
    <div class="page-heading">
      <h1>视频</h1>
      <form @submit.prevent="browse({ q:search.trim() })">
        <select aria-label="视频书库" :value="library" @change="browse({ lib:$event.target.value })">
          <option value="">全部书库</option>
          <option v-for="lib in libraries" :key="lib.ID" :value="String(lib.ID)">{{ lib.Name }}</option>
        </select>
        <select aria-label="视频格式" :value="format" @change="browse({ type:$event.target.value })">
          <option value="">全部格式</option><option value="mp4">MP4</option><option value="webm">WebM</option>
        </select>
        <input v-model="search" type="search" aria-label="视频关键词" maxlength="240" placeholder="搜索视频、目录…" @search="!search && browse({ q:'' })">
        <button title="搜索视频" aria-label="搜索视频"><Search :size="17" /></button>
      </form>
    </div>
    <nav class="video-tabs" aria-label="视频分类">
      <button v-for="[key,label] of [['all','全部视频'],['recent','继续观看']]" :key="key" :aria-current="tab===key?'page':null" @click="browse({ view:key })">{{ label }}</button>
    </nav>
    <p v-if="catalogError" class="error" role="alert">{{ catalogError }} <button @click="loadCatalog">重试</button></p>
    <p v-else-if="!catalogLoaded" class="empty" role="status">正在加载视频…</p>
    <template v-else>
      <div v-if="catalog.books.length" class="video-grid">
        <article v-for="item in catalog.books" :key="item.ID">
        <a :href="link('read',item.ID)" :title="item.Path">
          <div class="poster">
            <Film :size="44" :stroke-width="1.3" />
            <img :key="imageVersion" :src="bookURL(item,'cover')+'?v='+imageVersion" alt="" loading="lazy" @error="$event.target.hidden=true">
            <span class="play"><Play :size="18" fill="currentColor" /></span>
            <span class="format">{{ item.Format.toUpperCase() }}</span>
            <progress v-if="catalog.reading[item.ID]?.Progress != null" :value="catalog.reading[item.ID].Progress" max="100" aria-label="观看进度" />
          </div>
          <strong class="book-ellipsis">{{ item.Title }}</strong>
          <small class="book-ellipsis">{{ names.get(item.Library) }}<template v-if="catalog.reading[item.ID]?.Position"> · {{ catalog.reading[item.ID].Progress===100 ? '已看完' : '已看至 '+clock(catalog.reading[item.ID].Position) }}</template></small>
        </a>
        <MediaActions :item="item" />
        </article>
      </div>
      <div v-else class="empty">
        <p>{{ query || format ? '未找到匹配的视频' : tab==='recent' ? '暂无未看完的视频' : '暂无视频' }}</p>
        <button v-if="admin && !query && !format && tab==='all'" @click="go('admin-libraries')">管理书库</button>
      </div>
      <nav v-if="page>1 || catalog.more" class="shelf-pagination" aria-label="视频分页">
        <button :disabled="page<=1" title="上一页" aria-label="上一页" @click="browse({ number:page-1 })"><ChevronLeft :size="18" /></button>
        <span>第 {{ page }} 页</span>
        <button :disabled="!catalog.more" title="下一页" aria-label="下一页" @click="browse({ number:page+1 })"><ChevronRight :size="18" /></button>
      </nav>
    </template>
  </main>
</template>

<style scoped>
.videos form { display:flex; align-items:center; gap:8px; flex:1; max-width:580px; }
.videos select { max-width:30%; }
.videos form>* { min-height:2.5rem; }
.video-tabs { display:flex; gap:6px; border-bottom:1px solid var(--line); margin-bottom:20px; }
.video-tabs button { background:none; border:0; border-bottom:2px solid transparent; border-radius:0; padding:10px 14px; color:var(--muted); }
.video-tabs button[aria-current] { color:var(--accent-dark); border-color:var(--accent); font-weight:700; }
.video-grid { display:grid; grid-template-columns:repeat(auto-fill,minmax(min(100%,235px),1fr)); gap:22px 18px; }
.video-grid article { min-width:0; }
.video-grid a { display:block; }
.video-grid strong,.video-grid small { display:block; }
.video-grid small { color:var(--muted); }
.poster { position:relative; display:grid; place-items:center; aspect-ratio:16/9; overflow:hidden; border-radius:7px; background:#e0ebe5; color:#547765; margin-bottom:9px; }
.video-grid article:nth-child(3n+2) .poster { color:#586d7c; background:#e0e8ed; }
.video-grid article:nth-child(3n) .poster { color:#886544; background:#f1e6dc; }
.poster img { position:absolute; inset:0; width:100%; height:100%; object-fit:cover; }
.format,.play { position:absolute; bottom:10px; background:#172820cc; color:white; }
.format { right:10px; font-size:11px; border-radius:4px; padding:2px 6px; }
.play { left:10px; width:34px; height:34px; display:grid; place-items:center; border-radius:50%; }
.video-grid a:hover .play { background:var(--accent); }
.poster progress { position:absolute; bottom:0; width:100%; height:5px; accent-color:var(--accent); }
@media(max-width:720px) {
  .videos form { flex-basis:100%; display:grid; grid-template-columns:1fr 1fr auto; }
  .videos select { max-width:100%; min-width:0; }
  .videos select:nth-child(2) { grid-column:2/-1; }
  .videos input { grid-column:1/3; }
  .video-grid { grid-template-columns:repeat(auto-fill,minmax(145px,1fr)); gap:16px 10px; }
  .poster>svg { width:28px; }
  .play { width:25px; height:25px; bottom:6px; left:6px; }
  .play svg { width:13px; }
  .format { bottom:6px; right:6px; }
}
</style>
