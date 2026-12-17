<script setup>
import { Play, AudioLines } from '@lucide/vue';
import { useAppContext } from '../context.js';
import { clock } from '../composables/useAudio.js';
import AudioArt from './AudioArt.vue';
import MediaActions from './MediaActions.vue';

defineProps({ items: Array });
defineEmits(['play']);
const { listMode, audio: { current } } = useAppContext();
</script>

<template>
  <div :class="listMode ? 'tracks' : 'art-grid'">
    <article v-for="(t,i) in items" :key="t.ID" :class="{ 'track-row': listMode, current: current?.ID===t.ID }">
      <button @click="$emit('play', t, i)" :title="t.Title">
        <AudioArt :id="t.Cover && t.ID" />
        <span><strong>{{ t.Title }}</strong><small>{{ [t.Artist, t.Album].filter(Boolean).join(' · ') }}</small></span>
        <small>{{ t.Format.toUpperCase() }}</small>
        <small class="position">{{ t.Duration ? clock(t.Position) + ' / ' + clock(t.Duration) : t.Seconds ? clock(t.Seconds) : '' }}</small>
        <AudioLines v-if="current?.ID===t.ID" :size="18" /><Play v-else-if="listMode" :size="16" />
      </button>
      <MediaActions :item="t" :compact="listMode" />
    </article>
  </div>
</template>

<style scoped>
.art-grid { display:grid; grid-template-columns:repeat(auto-fill,minmax(142px,1fr)); gap:20px; margin-top:14px; }
.art-grid article { min-width:0; }
.art-grid button { position:relative; display:block; background:none; border:0; padding:0; text-align:left; min-width:0; width:100%; }
.art-grid strong { margin-top:6px; }
small,strong { display:block; overflow:hidden; text-overflow:ellipsis; white-space:nowrap; }
small { font-size:12px; color:var(--muted); font-weight:400; }
.track-row { display:flex; align-items:center; gap:6px; border-bottom:1px solid var(--line); }
.track-row>button { display:grid; flex:1; min-width:0; grid-template-columns:44px minmax(0,1fr) 45px 130px 20px; gap:16px; align-items:center; text-align:left; padding:10px; background:none; border:none; border-radius:0; font-size:15px; }
.track-row.current { background:var(--active); color:var(--accent-dark); }
@media(max-width:960px) {
  .track-row>button { grid-template-columns:38px minmax(0,1fr) auto 18px; gap:9px; padding-inline:0; }
  .track-row .position { display:none; }
}
@media(max-width:380px) {
  .track-row>button { grid-template-columns:32px minmax(0,1fr) 18px; gap:6px; }
  .track-row>button>small { display:none; }
}
.art-grid button>svg { position:absolute; top:6px; left:6px; background:var(--panel); color:var(--accent); }
.art-grid button>small { display:inline-block; margin-right:6px; max-width:100%; }
@media(max-width:720px) {
  .art-grid { grid-template-columns:repeat(auto-fill,minmax(115px,1fr)); gap:14px; }
}
</style>
