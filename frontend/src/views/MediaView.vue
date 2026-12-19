<script setup>
import OfflineSelection from '../components/OfflineSelection.vue';
import { client } from '../platform/index.js';
import { enqueue } from '../platform/download.js';
import { videoFormats, imageFormats, videoLabel } from '../lib/media.js';
import { computed, ref, watch } from 'vue';
import { ChevronLeft, Film, Images, FolderClosed, Play, Search } from '@lucide/vue';
import { useAppContext } from '../context.js';
import { link, bookURL } from '../format.js';
import { clock } from '../composables/useAudio.js';
import MediaPagination from '../components/MediaPagination.vue';
import MediaActions from '../components/MediaActions.vue';

const {
  listMode,
  session: { catalog, catalogLoaded, catalogError, loadCatalog, imageVersion, admin },
  routing: { parts, go, page: route },
} = useAppContext();
const library = computed(() => parts.value[1] || '');
const photos = computed(() => route.value === 'images');
const label = computed(() => photos.value ? '图片' : '视频');
const formats = computed(() => photos.value ? imageFormats : videoFormats);
const tabs = computed(() => photos.value
  ? { all: '全部图片', time: '时间', region: '地区', device: '设备', folder: '文件夹' }
  : { all: '全部视频', recent: '继续观看', folder: '文件夹' });
const tab = computed(() => Object.hasOwn(tabs.value, parts.value[2]) ? parts.value[2] : 'all');
const group = computed(() => parts.value[6] || '');
const groupName = computed(() => tab.value === 'folder' ? group.value.split('/').slice(1).join('/') : group.value);
const displayName = name => name === '.' ? '根目录' : name;
const format = computed(() => parts.value[3] || '');
const query = computed(() => parts.value[4] || '');
const page = computed(() => Math.max(1, parseInt(parts.value[5], 10) || 1));
const search = ref(query.value);
watch(query, value => { search.value = value; });
const libraries = computed(() => catalog.value.libraries.filter(l => l.Formats?.some(f => formats.value.includes(f))));
const names = computed(() => new Map(libraries.value.map(l => [l.ID, l.Name])));
function browse({ lib = library.value, view = tab.value, type = format.value, q = query.value, number = 1, selected = group.value } = {}) {
  go(route.value, lib, view, type, q, number, selected);
}
watch([catalogLoaded, catalog], () => {
  if (!catalogLoaded.value || catalog.value.mediaTotal == null) return;
  const last = Math.max(1, Math.ceil(catalog.value.mediaTotal / catalog.value.pageSizes.Video));
  if (page.value > last) location.replace(link(route.value, library.value, tab.value, format.value, query.value, last, group.value));
});
</script>

<template>
  <main class="content videos" :class="{ photos }">
    <div class="page-heading">
      <h1>{{ label }}</h1>
      <OfflineSelection v-if="client.capabilities >= 3" :items="catalog.books" />
      <button v-if="client.capabilities && catalog.books.length" @click="enqueue(catalog.books)">下载本页</button>
      <form @submit.prevent="browse({ q:search.trim() })">
        <select :aria-label="label + '书库'" :value="library" @change="browse({ lib:$event.target.value, selected:'' })">
          <option value="">全部书库</option>
          <option v-for="lib in libraries" :key="lib.ID" :value="String(lib.ID)">{{ lib.Name }}</option>
        </select>
        <select :aria-label="label + '格式'" :value="format" @change="browse({ type:$event.target.value })">
          <option value="">全部格式</option><option v-for="type in formats" :key="type" :value="type">{{ videoLabel(type) }}</option>
        </select>
        <input v-model="search" type="search" :aria-label="label + '关键词'" maxlength="240" :placeholder="'搜索' + label + '、目录…'" @search="!search && browse({ q:'' })">
        <button :title="'搜索' + label" :aria-label="'搜索' + label"><Search :size="17" /></button>
      </form>
    </div>
    <nav class="video-tabs" :aria-label="label + '分类'">
      <button v-for="(title,key) in tabs" :key="key" :aria-current="tab===key?'page':null" @click="browse({ view:key, selected:'' })">{{ title }}</button>
    </nav>
    <p v-if="catalogError" class="error" role="alert">{{ catalogError }} <button @click="loadCatalog">重试</button></p>
    <p v-else-if="!catalogLoaded" class="empty" role="status">正在加载{{ label }}…</p>
    <template v-else>
      <div v-if="group" class="group-heading">
        <button @click="browse({ selected:'' })"><ChevronLeft :size="16" />{{ tabs[tab] }}</button>
        <strong>{{ displayName(groupName) }}</strong>
      </div>
      <div v-if="catalog.mediaGroups?.length" class="video-grid">
        <article v-for="entry in catalog.mediaGroups" :key="entry.Key">
          <a :href="link(route,library,tab,format,query,1,entry.Key)" :title="displayName(entry.Name)">
            <div class="poster">
              <FolderClosed :size="42" :stroke-width="1.3" />
              <img :src="bookURL({ ID:entry.Cover },'cover')+'?v='+imageVersion" alt="" loading="lazy" @error="$event.target.hidden=true">
              <span class="format">{{ entry.Count }} {{ photos ? '张' : '部' }}</span>
            </div>
            <strong class="book-ellipsis">{{ displayName(entry.Name) }}</strong>
            <small v-if="entry.Library" class="book-ellipsis">{{ names.get(entry.Library) }}</small>
          </a>
        </article>
      </div>
      <div v-else-if="catalog.books.length" class="video-grid">
        <article v-for="item in catalog.books" :key="item.ID">
        <a :href="link('read',item.ID)" :title="item.Path">
          <div class="poster">
            <component :is="photos ? Images : Film" :size="44" :stroke-width="1.3" />
            <img :key="imageVersion" :src="bookURL(item,'cover')+'?v='+imageVersion" alt="" loading="lazy" @error="$event.target.hidden=true">
            <span v-if="!photos" class="play"><Play :size="18" fill="currentColor" /></span>
            <span class="format">{{ videoLabel(item.Format) }}</span>
            <progress v-if="!photos && catalog.reading[item.ID]?.Progress != null" :value="catalog.reading[item.ID].Progress" max="100" aria-label="观看进度" />
          </div>
          <strong class="book-ellipsis">{{ item.Title }}</strong>
          <small class="book-ellipsis">{{ names.get(item.Library) }}<template v-if="!photos && catalog.reading[item.ID]?.Position"> · {{ catalog.reading[item.ID].Progress===100 ? '已看完' : '已看至 '+clock(catalog.reading[item.ID].Position) }}</template></small>
        </a>
        <MediaActions :item="item" :compact="listMode" />
        </article>
      </div>
      <div v-else class="empty">
        <p>{{ query || format ? '未找到匹配的' + label : tab==='recent' ? '暂无未看完的视频' : '暂无' + label }}</p>
        <button v-if="admin && !query && !format && tab==='all'" @click="go('admin-libraries')">管理书库</button>
      </div>
      <MediaPagination :label="label" :page="page" :limit="catalog.pageSizes.Video" :total="catalog.mediaTotal"
        @turn="browse({ number: $event })" />
    </template>
  </main>
</template>

<style scoped>
.group-heading { display:flex; align-items:center; gap:14px; margin-bottom:18px; overflow-wrap:anywhere; }
.group-heading button { display:flex; align-items:center; flex-shrink:0; gap:4px; }
.photos .poster { aspect-ratio:4/3; }
.video-grid a:hover strong { color:var(--accent-dark); }
.videos form { display:flex; align-items:center; gap:8px; flex:1; max-width:580px; }
.videos select { max-width:30%; }
.videos form>* { min-height:2.5rem; }
.video-tabs { display:flex; overflow-x:auto; white-space:nowrap; gap:6px; border-bottom:1px solid var(--line); margin-bottom:20px; }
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
  .video-tabs button { padding-inline:8px; }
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
.list-mode .video-grid { display:block; }
.list-mode article { display:flex; align-items:center; gap:8px; border-bottom:1px solid var(--line); }
.list-mode article a { flex:1; min-width:0; display:grid; grid-template-columns:88px minmax(0,1fr); column-gap:14px; align-items:center; padding:10px 0; }
.list-mode .poster { grid-row:1/3; margin:0; }
.list-mode .poster svg { width:24px; }
.list-mode .play { display:none; }
.list-mode .format { right:3px; bottom:3px; padding:0 3px; }
.list-mode small { font-size:12px; }
@media(max-width:480px) {
  .list-mode article a { grid-template-columns:66px minmax(0,1fr); column-gap:8px; }
}
</style>
