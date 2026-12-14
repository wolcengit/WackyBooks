<script setup>
import { useAppContext } from '../context.js';
import { link, bookURL } from '../format.js';

defineProps({ item: { type: Object, required: true } });
const { session: { imageVersion }, shelves: { coverColor } } = useAppContext();
</script>

<template>
  <a :href="link('read', item.ID)" :aria-label="'阅读 ' + item.Title" class="cover" :style="{ '--cover': coverColor(item) }">
    <span class="book-ellipsis">{{ item.Title }}</span>
    <small v-if="item.Authors?.length" class="truncate">{{ item.Authors.join('、') }}</small>
    <svg aria-hidden="true" viewBox="0 0 160 120" fill="currentColor">
      <template v-if="item.ID % 3 === 0">
        <circle cx="104" cy="33" r="19" opacity=".88" />
        <path d="M-10 80 48 24 130 120H-10Z" opacity=".32" />
        <path d="M-10 100 60 54 93 84 142 42 180 80V120H-10Z" opacity=".53" />
        <path d="M-10 120 90 74 120 85 170 62V120Z" opacity=".8" />
      </template>
      <g v-else-if="item.ID % 3 === 1" fill="none" stroke="currentColor" opacity=".65">
        <ellipse v-for="i in 18" :key="i" cx="80" cy="66" rx="65" ry="25" :transform="'rotate(' + (i*10) + ' 80 66)'" />
      </g>
      <g v-else>
        <circle cx="72" cy="42" r="25" opacity=".8" />
        <path v-for="i in 14" :key="i" :transform="'translate(0 ' + (i * 5) + ')'" d="M-10 48Q40 18 88 48T170 42" fill="none" stroke="currentColor" stroke-width="1.5" opacity=".74" />
      </g>
    </svg>
    <img :key="imageVersion" :src="bookURL(item.coverEdition,'cover')+'?v='+imageVersion" alt="" loading="lazy" @error="$event.target.hidden=true">
  </a>
</template>

<style scoped>
.cover {
  position: relative;
  display: block;
  aspect-ratio: 2 / 3;
  isolation: isolate;
  overflow: hidden;
  border-radius: 3px 7px 7px 3px;
  background: var(--cover);
  box-shadow: 0 6px 12px #172d2514, 0 2px 3px #172d251f;
  color: #fff4d8;
  container-type: inline-size;
  transition: transform .2s ease, box-shadow .2s ease;
}
.cover::after, .cover img, .cover svg { position: absolute; inset: 0; width: 100%; height: 100%; }
.cover::after { content: ''; background: linear-gradient(90deg, #0003, #ffffff1c 3%, #0002 5%, transparent 8%); box-shadow: inset 0 0 0 1px #14251915; border-radius: inherit; }
.cover img { object-fit: contain; background: var(--cover); }
.cover svg { height: auto; top: auto; bottom: 0; }
.cover span { margin: 17% 10% 0 12%; font: bold 13cqw/1.35 var(--serif); }
.cover small { display: block; margin: 5% 10% 0 12%; font-size: 7cqw; }
@media (hover: hover) and (prefers-reduced-motion: no-preference) {
  .cover:hover { transform: translateY(-4px); box-shadow: 0 12px 20px #172d2524, 0 2px 3px #172d251f; }
}
</style>
