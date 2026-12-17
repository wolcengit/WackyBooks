<script setup>
import { audioFormats } from '../lib/media.js';
import { computed, onUnmounted, ref, watch } from 'vue';
import { Play, Search, ChevronLeft, ChevronRight, AudioLines } from '@lucide/vue';
import { useAppContext } from '../context.js';
import { clock } from '../composables/useAudio.js';
import AudioArt from '../components/AudioArt.vue';
import MediaActions from '../components/MediaActions.vue';

const { session: { catalog, admin, scanPending }, routing: { parts, go }, audio } = useAppContext();
const library = ref(parts.value[1] || ''), format = ref('');
const libraries = computed(() => catalog.value.libraries.filter(l => l.Kind === 'music' || l.Kind === 'mixed' && l.Formats?.some(f => audioFormats.includes(f))));
const tabs = { home: '概览', tracks: '歌曲', album: '专辑', artist: '歌手', genre: '流派', folder: '文件夹' };
const tab = ref('home'), group = ref(null), search = ref(''), query = ref('');
const data = ref(null), recent = ref([]), busy = ref(false), error = ref(''), offset = ref(0);
const filter = computed(() => {
  const f = { library: library.value, format: format.value, q: query.value };
  if (group.value) {
    f[tab.value] = group.value.Name;
    if (group.value.Library) f.library = group.value.Library;
  }
  return f;
});
let request;
async function load(at = 0) {
  request?.abort();
  const controller = request = new AbortController();
  const home = tab.value === 'home';
  const view = home ? 'new' : group.value ? 'tracks' : tab.value;
  busy.value = true;
  error.value = '';
  try {
    const [result, resume] = await Promise.all([
      audio.list({ ...filter.value, view, offset: at }, controller.signal),
      home ? audio.list({ ...filter.value, view: 'recent' }, controller.signal) : null,
    ]);
    if (controller.signal.aborted) return;
    data.value = result;
    recent.value = resume?.items || [];
    offset.value = at;
  } catch (e) { if (!controller.signal.aborted) error.value = e.message; }
  finally { if (!controller.signal.aborted) busy.value = false; }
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
watch(scanPending, (pending, wasPending) => { if (wasPending && !pending) load(offset.value); });
onUnmounted(() => request?.abort());
load();
</script>
<template>
  <main class="content audio-view">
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
      <section v-if="recent.length">
        <h2>继续收听</h2>
        <div class="art-grid">
          <article v-for="t in recent" :key="t.ID">
            <button @click="audio.playAlbumFrom(t)">
              <AudioArt :id="t.Cover && t.ID" /><strong>{{ t.Title }}</strong><small>{{ clock(t.Position) }} / {{ clock(t.Duration) }}</small>
            </button>
            <MediaActions :item="t" />
          </article>
        </div>
      </section>
      <div class="section-heading">
        <button v-if="group" @click="openTab(tab,null,previous)" :title="'返回'+tabs[tab]"><ChevronLeft :size="16" />{{ tabs[tab] }}</button>
        <h2>{{ group ? name(group) : tab==='home' ? '最近更新' : tabs[tab] }}</h2>
        <small v-if="tab!=='home'">{{ data.total }} 项</small>
        <button v-if="data.items.length && tab!=='home'" class="primary" @click="audio.select(filter)"><Play :size="15" />播放全部</button>
      </div>
      <div v-if="data.groups.length" class="art-grid">
        <button v-for="g in data.groups" :key="g.Library+':'+g.Name" @click="openTab(tab,g)" :title="name(g)">
          <AudioArt :id="g.Cover" /><strong>{{ name(g) }}</strong><small>{{ g.Count }} 首 {{ libraryName(g.Library) }}</small>
        </button>
      </div>
      <div v-else-if="data.items.length" class="tracks">
        <div v-for="(t,i) in data.items" :key="t.ID" class="track-row" :class="{ current:audio.current.value?.ID===t.ID }">
        <button @click="tab==='home'?audio.playAlbumFrom(t):audio.select(filter,offset+i)" :title="t.Title">
          <AudioArt :id="t.Cover && t.ID" />
          <span><strong>{{ t.Title }}</strong><small>{{ t.Artist }} · {{ t.Album }}</small></span>
          <small>{{ t.Format.toUpperCase() }}</small>
          <small v-if="t.Duration" class="position">{{ clock(t.Position) }} / {{ clock(t.Duration) }}</small><small v-else class="position">{{ t.Seconds ? clock(t.Seconds) : '' }}</small>
          <AudioLines v-if="audio.current.value?.ID===t.ID" :size="18" /><Play v-else :size="16" />
        </button>
        <MediaActions :item="t" compact />
        </div>
      </div>
      <div v-else class="empty"><p>{{ scanPending ? '正在扫描书库…' : query ? '未找到匹配的音频' : '暂无音频' }}</p><button v-if="admin && !query && !scanPending" @click="go('admin-libraries')">管理书库</button></div>
      <nav v-if="data.total > data.limit || offset" class="shelf-pagination">
        <button :disabled="!offset" aria-label="上一页" @click="load(offset - data.limit)"><ChevronLeft :size="18" /></button>
        <span>{{ offset / data.limit + 1 }} / {{ Math.ceil(data.total / data.limit) }}</span>
        <button :disabled="offset + data.limit>=data.total" aria-label="下一页" @click="load(offset + data.limit)"><ChevronRight :size="18" /></button>
      </nav>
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
.art-grid article { min-width:0; }
.art-grid button { display:block; background:none; border:0; padding:0; text-align:left; min-width:0; width:100%; }
.art-grid strong { margin-top:6px; }
.art-grid button:nth-child(3n+2) .audio-art { color:#7c5535; background:#f2e5d8; }
.art-grid button:nth-child(3n) .audio-art { color:#375f7a; background:#e0eaf1; }
small,strong { display:block; overflow:hidden; text-overflow:ellipsis; white-space:nowrap; }
small { font-size:12px; color:var(--muted); font-weight:400; }
.track-row { display:flex; align-items:center; gap:6px; border-bottom:1px solid var(--line); }
.track-row>button { display:grid; flex:1; min-width:0; grid-template-columns:44px minmax(0,1fr) 45px 130px 20px; gap:16px; align-items:center; text-align:left; padding:10px; background:none; border:none; border-radius:0; font-size:15px; }
.track-row.current { background:var(--active); color:var(--accent-dark); }
@media(max-width:960px) {
  .track-row>button { grid-template-columns:38px minmax(0,1fr) auto 18px; gap:9px; padding-inline:0; }
  .position { display:none; }
}
@media(max-width:380px) {
  .track-row>button { grid-template-columns:32px minmax(0,1fr) 18px; gap:6px; }
  .track-row>button>small { display:none; }
}
@media(max-width:720px) {
  form { flex-basis:100%; gap:5px; flex-wrap:wrap; }
  form select { flex:1 1 45%; max-width:100%; min-width:0; }
  form input { flex:1 1 75%; }
  .tabs { gap:0; justify-content:space-between; }
  .tabs button { padding:10px 4px; }
  .art-grid {grid-template-columns:repeat(auto-fill,minmax(115px,1fr)); gap:14px;}
}
</style>
