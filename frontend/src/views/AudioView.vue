<script setup>
import OfflineSelection from '../components/OfflineSelection.vue';
import { client } from '../platform/index.js';
import { enqueue } from '../platform/download.js';
import { audioFormats } from '../lib/media.js';
import { computed, onUnmounted, ref, watch } from 'vue';
import { Play, Search, ChevronLeft } from '@lucide/vue';
import { useAppContext } from '../context.js';
import AudioTracks from '../components/AudioTracks.vue';
import MediaPagination from '../components/MediaPagination.vue';
import AudioArt from '../components/AudioArt.vue';

const { subscriptions, session: { catalog, admin, scanPending }, routing: { parts, go }, audio } = useAppContext();
const library = ref(parts.value[1] || ''), format = ref('');
const libraries = computed(() => catalog.value.libraries.filter(l => l.Kind === 'music' || l.Kind === 'mixed' && l.Formats?.some(f => audioFormats.includes(f))));
const subscribed=computed(()=>subscriptions.albums.value.find(a=>a.name===group.value?.Name&&a.library===String(group.value?.Library||library.value||'')));
const tabs = { home: '概览', tracks: '歌曲', album: '专辑', artist: '歌手', genre: '流派', folder: '文件夹' };
const tab = ref('home'), group = ref(null), search = ref(''), query = ref('');
const data = ref(null), recent = ref(null), busy = ref(false), error = ref(''), offset = ref(0);
const filter = computed(() => {
  const f = { library: library.value, format: format.value, q: query.value };
  if (group.value) {
    f[tab.value] = group.value.Name;
    if (group.value.Library) f.library = group.value.Library;
  }
  return f;
});
async function fetchPage(view, offset, signal) {
  const params = { ...filter.value, view, offset };
  const result = await audio.list(params, signal);
  // A scan or completed track can remove the last page.
  if (offset && offset >= result.total) return audio.list({ ...params, offset: 0 }, signal);
  return result;
}
let request;
async function load(at = 0, resumeAt = 0) {
  request?.abort();
  const controller = request = new AbortController();
  const home = tab.value === 'home';
  const view = home ? 'new' : group.value ? 'tracks' : tab.value;
  busy.value = true;
  error.value = '';
  try {
    const [result, resume] = await Promise.all([
      fetchPage(view, at, controller.signal),
      home ? fetchPage('recent', resumeAt, controller.signal) : null,
    ]);
    if (controller.signal.aborted) return;
    data.value = result;
    recent.value = resume;
    offset.value = result.offset;
  } catch (e) { if (!controller.signal.aborted) error.value = e.message; }
  finally { if (!controller.signal.aborted) busy.value = false; }
}
async function saveGroup() {
  const params = { ...filter.value, view: 'tracks', limit: 100 };
  const items = [];
  busy.value = true;
  try {
    const signal = request.signal;
    while (!signal.aborted) {
      const batch = await audio.list({ ...params, offset: items.length }, signal);
      items.push(...batch.items);
      if (!batch.items.length || items.length >= batch.total) break;
    }
    if (!signal.aborted) enqueue(items);
  } catch (e) { if (e.name !== 'AbortError') error.value = e.message; }
  finally { busy.value = false; }
}
let previous = 0;
function openTab(key, selected = null, at = 0) {
  if (selected) previous = offset.value;
  tab.value = key;
  group.value = selected;
  query.value = search.value.trim();
  load(at);
}
function name(g) { return g.Name === '.' ? '根目录' : g.Name; }
function libraryName(id) { return libraries.value.find(l => l.ID === id)?.Name; }
watch(scanPending, (pending, wasPending) => { if (wasPending && !pending) load(offset.value, recent.value?.offset); });
function resume() { if (!document.hidden) load(offset.value, recent.value?.offset); }
document.addEventListener('visibilitychange', resume);
onUnmounted(() => { request?.abort(); document.removeEventListener('visibilitychange', resume); });
load();
</script>
<template>
  <main class="content audio-view">
    <button v-if="audio.resumeQueue.value && !audio.current.value" @click="audio.restoreQueue">恢复播放队列 · {{ audio.resumeQueue.value.title }}</button>
    <div class="page-heading">
      <h1>音频</h1>
      <form @submit.prevent="openTab('tracks')">
        <select v-model="library" aria-label="音频书库" @change="openTab(tab)"><option value="">全部书库</option><option v-for="l in libraries" :key="l.ID" :value="String(l.ID)">{{ l.Name }}</option></select>
        <select v-model="format" aria-label="音频格式" @change="openTab('tracks')">
          <option value="">全部格式</option>
          <option v-for="type in audioFormats" :key="type" :value="type">{{ type.toUpperCase() }}</option>
        </select>
        <input v-model="search" type="search" maxlength="240" placeholder="搜索歌曲、歌手、专辑…" aria-label="搜索音频" @search="!search && openTab(tab)">
        <button title="搜索音频" aria-label="搜索音频"><Search :size="17" /></button>
      </form>
    </div>
    <nav class="tabs" aria-label="音频分类"><button v-for="(label,key) in tabs" :key="key" :aria-current="tab===key?'page':null" @click="openTab(key)">{{ label }}</button></nav>
    <p v-if="busy" class="empty" role="status">加载中…</p>
    <p v-else-if="error" class="error" role="alert">{{ error }} <button @click="load()">重试</button></p>
    <template v-else-if="data">
      <section v-if="recent?.items.length">
        <h2>继续收听</h2>
        <AudioTracks :items="recent.items" @play="audio.playAlbumFrom($event)" />
        <MediaPagination label="继续收听" :page="recent.offset / recent.limit + 1" :total="recent.total" :limit="recent.limit"
          @turn="load(offset, ($event - 1) * recent.limit)" />
      </section>
      <div class="section-heading">
        <button v-if="group" @click="openTab(tab,null,previous)" :title="'返回'+tabs[tab]"><ChevronLeft :size="16" />{{ tabs[tab] }}</button>
        <h2>{{ group ? name(group) : tab==='home' ? '最近更新' : tabs[tab] }}</h2>
        <small v-if="tab!=='home'">{{ data.total }} 项</small>
        <button v-if="client.capabilities>=3 && tab==='album' && group" @click="subscribed ? subscriptions.remove(subscribed) : subscriptions.subscribe(group,library)">{{ subscribed?'取消订阅':'订阅新增曲目' }}</button>
        <OfflineSelection v-if="client.capabilities >= 3" :items="data.items" />
      <button v-if="client.capabilities && data.items.length" :disabled="busy" @click="group ? saveGroup() : enqueue(data.items)">{{ group ? '下载全部' : '下载本页' }}</button>
        <button v-if="data.items.length && tab!=='home'" class="primary" @click="audio.select(filter)"><Play :size="15" />播放全部</button>
      </div>
      <div v-if="data.groups.length" class="art-grid">
        <button v-for="g in data.groups" :key="g.Library+':'+g.Name" @click="openTab(tab,g)" :title="name(g)">
          <AudioArt :id="g.Cover" /><strong>{{ name(g) }}</strong><small>{{ g.Count }} 首 {{ libraryName(g.Library) }}</small>
        </button>
      </div>
      <AudioTracks v-else-if="data.items.length" :items="data.items"
        @play="(track, i) => tab==='home' ? audio.playAlbumFrom(track) : audio.select(filter, offset+i, track.ID)" />
      <div v-else class="empty"><p>{{ scanPending ? '正在扫描书库…' : query ? '未找到匹配的音频' : '暂无音频' }}</p><button v-if="admin && !query && !scanPending" @click="go('admin-libraries')">管理书库</button></div>
      <MediaPagination :label="tab==='home' ? '最近更新' : tabs[tab]" :page="offset / data.limit + 1" :total="data.total" :limit="data.limit"
        @turn="load(($event - 1) * data.limit, recent?.offset)" />
    </template>
  </main>
</template>
<style scoped>
.audio-view { min-width:0; }
.page-heading,form,.tabs,.section-heading { display:flex; align-items:center; gap:10px; flex-wrap:wrap; }
form { flex:1; max-width:650px; flex-wrap:nowrap; }
form input { min-width:0; }
form select { max-width:32%; min-height:2.5rem; }
form button { min-height:2.5rem; }
.tabs { gap:6px; border-bottom:1px solid var(--line); margin-bottom:20px; }
.tabs button { background:none; border:none; color:var(--muted); border-radius:0; padding:10px 14px; border-bottom:2px solid transparent; }
.tabs button[aria-current] { color:var(--accent-dark); border-color:var(--accent); font-weight:700; }
.section-heading { justify-content:flex-start; margin:18px 0 10px; }
.section-heading h2 { overflow-wrap:anywhere; }
.section-heading button { gap:5px; }
.section-heading .primary { margin-left:auto; }
.art-grid { display:grid; grid-template-columns:repeat(auto-fill,minmax(142px,1fr)); gap:20px; margin-top:14px; }
.art-grid button { display:block; background:none; border:0; padding:0; text-align:left; min-width:0; width:100%; }
.art-grid strong { margin-top:6px; }
.art-grid button:nth-child(3n+2) .audio-art { color:#7c5535; background:#f2e5d8; }
.art-grid button:nth-child(3n) .audio-art { color:#375f7a; background:#e0eaf1; }
small,strong { display:block; overflow:hidden; text-overflow:ellipsis; white-space:nowrap; }
small { font-size:12px; color:var(--muted); font-weight:400; }
.list-mode .art-grid { display:block; }
.list-mode .art-grid button { display:grid; grid-template-columns:44px minmax(0,1fr) auto; align-items:center; gap:12px; padding:10px 0; border-bottom:1px solid var(--line); }
.list-mode .art-grid strong { margin:0; }
.list-mode .art-grid small { max-width:30vw; }
@media(max-width:720px) {
  form { flex-basis:100%; gap:5px; flex-wrap:wrap; }
  form select { flex:1 1 45%; max-width:100%; min-width:0; }
  form input { flex:1 1 75%; }
  .tabs { gap:0; justify-content:space-between; }
  .tabs button { padding:10px 4px; }
  .art-grid {grid-template-columns:repeat(auto-fill,minmax(115px,1fr)); gap:14px;}
}
</style>
