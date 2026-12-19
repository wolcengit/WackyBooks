<script setup>
import { computed, watch } from 'vue';
import { enqueue, canDownload } from '../platform/download.js';
import { android, client, send } from '../platform/index.js';
import { Star, Tag, RefreshCw, Download } from '@lucide/vue';
import { useAppContext } from '../context.js';
import { link } from '../format.js';

const props = defineProps({ item: { type: Object, required: true }, compact: Boolean, showTags: Boolean });
const { favorites, tags, tracks, session, routing, audio, reader } = useAppContext();
const title = computed(() => props.item.DisplayName || props.item.Title);
const favorite = computed(() => favorites.isFavorite(props.item));
const labels = computed(() => tags.bookTags(props.item));
const canSave = computed(() => android && session.sync.supported() && props.compact &&
  (client.capabilities >= 2 ? canDownload(props.item) : props.item.Kind ? !props.item.Cue && audio.current.value?.ID === props.item.ID :
    !reader.configPreview.value?.chunked && routing.book.value?.ID === props.item.ID && ['pdf','epub','txt','cbz','mobi','fb2','azw','azw3','webm','mp4'].includes(props.item.Format)));
function offline() {
  if (client.capabilities >= 2) {
    const video = routing.book.value?.ID === props.item.ID ? reader.videoState.value : null;
    return enqueue([props.item], { favorite: favorite.value, tags: labels.value.map(t => t.Name), subtitles:video?.subtitles?.filter(t=>!t.Bitmap).map(t=>({id:t.ID,label:t.Label})).slice(0,12), subtitle: video?.bitmap ? '' : video?.subtitleID,
      ...(video ? {tone:video.tone ? video.hdr : '',audio:video.audioID,bitmap:video.bitmap ? video.subtitleID : '',delay:video.delay} : {}),
      convert: !!video && (reader.compatibleVideo.value || video.bitmap || video.tone || video.mode.startsWith('音频转码')) || props.item.Kind && audio.quality.value === 'mp3' });
  }
  send('saveOffline', { id: props.item.ID, kind: props.item.Kind ? 'track' : 'book',
    title: title.value, format: props.item.Format });
}
const pending = computed(() => props.item.Kind && !tracks.loaded.value.has(props.item.ID));
watch(() => props.item.Kind && props.item.ID, (id, _, cleanup) => {
  if (id) cleanup(tracks.register(id));
}, { immediate: true });
</script>

<template>
  <div class="media-actions" :class="{ compact }">
    <div class="media-buttons">
      <button v-if="pending && tracks.error.value" type="button" title="重新加载收藏和标签" aria-label="重新加载收藏和标签" @click="tracks.refresh"><RefreshCw :size="16" /></button>
      <template v-else>
        <button v-if="canSave" type="button" aria-label="保存离线" title="保存离线" @click="offline"><Download :size="16" /></button>
        <button type="button" class="favorite" :disabled="!!pending" :aria-pressed="favorite" :title="'收藏清单 · ' + title" :aria-label="'收藏 ' + title" @click="favorites.chooseLists(item)">
          <Star :size="16" :fill="favorite ? 'currentColor' : 'none'" /><span v-if="!compact">收藏</span>
        </button>
        <button type="button" class="edit-tags" :disabled="!!pending" :class="{ assigned: labels.length }" :aria-label="'编辑标签 · ' + title" :title="labels.length ? labels.map(t => t.Name).join('、') : '编辑标签 · ' + title" @click="tags.editBookTags(item)">
          <Tag :size="16" /><span v-if="!compact">标签</span>
        </button>
      </template>
    </div>
    <div v-if="(!compact || showTags) && labels.length" class="book-tags">
      <a v-for="tag in labels" :key="tag.ID" :href="link('tags', tag.ID)" :title="tag.Name">{{ tag.Name }}</a>
    </div>
  </div>
</template>

<style scoped>
.media-actions { margin-top: .4rem; min-width: 0; }
.media-buttons { display: flex; gap: .3rem; flex-wrap: wrap; }
.media-buttons button { flex: 1 0 auto; padding: .2rem; gap: .22rem; min-height: 2rem; border-radius: .4rem; font-size: .78rem; color: var(--accent-dark); }
.media-buttons button[aria-pressed=true], .media-buttons .assigned { background: var(--active); border-color: var(--line); }
.compact { margin: 0; flex: none; }
.compact .media-buttons { gap: 2px; flex-wrap: nowrap; }
.compact button { width: 34px; height: 34px; border-color: transparent; background: transparent; }
</style>
