<script setup>
import { ref, watch } from 'vue';
import { useScroll, useResizeObserver } from '@vueuse/core';
import { ChevronLeft, ChevronRight, History } from '@lucide/vue';
import { Button } from '@/components/ui/button';
import { Progress } from '@/components/ui/progress';
import BookCover from './BookCover.vue';
import MediaActions from './MediaActions.vue';
import { dateLabel, durationLabel, link } from '../format.js';
import { useAppContext } from '../context.js';

const props = defineProps({ books: { type: Array, required: true } });
const { listMode, session: { catalog } } = useAppContext();
const rail = ref(null);
const { arrivedState, measure } = useScroll(rail);
useResizeObserver(rail, measure);
watch(() => props.books.length, measure, { flush: 'post' });
function scroll(direction) {
  rail.value.scrollBy({ left: direction * rail.value.clientWidth });
}
</script>

<template>
  <section class="shelf">
    <div class="section-heading">
      <h2><History :size="21" />最近阅读</h2>
      <div v-if="!listMode && (!arrivedState.left || !arrivedState.right)" class="flex gap-2">
        <Button size="icon-sm" variant="outline" :disabled="arrivedState.left" aria-label="上一组" @click="scroll(-1)"><ChevronLeft /></Button>
        <Button size="icon-sm" variant="outline" :disabled="arrivedState.right" aria-label="下一组" @click="scroll(1)"><ChevronRight /></Button>
      </div>
    </div>
    <div ref="rail" class="recent-rail">
      <article v-for="item in books" :key="item.key">
        <div>
          <BookCover :item="item" />
          <nav v-if="item.formats.length > 1" class="editions" :aria-label="item.Title + '的阅读格式'">
            <a v-for="edition in item.formats" :key="edition.ID" :href="link('read', edition.ID)">{{ edition.Format.toUpperCase() }}</a>
          </nav>
        </div>
        <div class="min-w-0 flex flex-col">
          <a class="book-title truncate" :href="link('read',item.ID)" :title="item.Title">{{ item.Title }}</a>
          <p class="truncate" v-if="item.Authors?.length || item.Publisher">{{ item.Authors?.join('、') || item.Publisher }}</p>
          <p class="truncate">{{ dateLabel(catalog.reading[item.ID].Opened) }}</p>
          <div class="mt-auto pt-2" :title="'上次阅读 ' + dateLabel(catalog.reading[item.ID].Opened)">
            <div v-if="catalog.reading[item.ID].Progress != null" class="flex items-center gap-3">
              <Progress :model-value="catalog.reading[item.ID].Progress" class="h-1.5" :aria-label="item.Title + ' 阅读进度'" />
              <span class="text-xs text-primary tabular-nums">{{ catalog.reading[item.ID].Progress }}%</span>
            </div>
            <div class="flex items-center justify-between gap-1">
              <p class="truncate" :title="'已读 ' + durationLabel(catalog.reading[item.ID].DurationMS)">已读 {{ durationLabel(catalog.reading[item.ID].DurationMS) }}</p>
              <MediaActions compact :item="item" />
            </div>
          </div>
        </div>
      </article>
    </div>
  </section>
</template>

<style scoped>
.shelf { container-type: inline-size; }
.recent-rail {
  display: grid;
  grid-auto-flow: column;
  grid-auto-columns: calc((100% - 36px) / 3);
  gap: 18px;
  overflow-x: auto;
  scroll-snap-type: x mandatory;
  scrollbar-width: none;
  padding-block: 4px;
}
article { display: grid; grid-template-columns: 80px minmax(0, 1fr); gap: 18px; padding: 18px; background: var(--panel); border: 1px solid var(--line); border-radius: 14px; scroll-snap-align: start; }
p { font-size: 13px; color: var(--muted); }
.book-title { margin-bottom: 3px; }
.editions { display: flex; gap: 5px; flex-wrap: wrap; font-size: 11px; color: var(--accent); margin-top: 6px; }
.editions a:hover { text-decoration: underline; }
@media (prefers-reduced-motion: no-preference) { .recent-rail { scroll-behavior: smooth; } }
@container (width < 980px) { .recent-rail { grid-auto-columns: calc((100% - 18px) / 2); } }
@container (width < 650px) { .recent-rail { grid-auto-columns: 100%; } article { gap: 14px; padding: 14px; } }
.list-mode .recent-rail { display:block; }
.list-mode article { grid-template-columns:44px minmax(0,1fr); padding:10px 0; border:0; border-bottom:1px solid var(--line); border-radius:0; background:none; align-items:center; }
@container (width > 600px) {
  .list-mode article>div:last-child { display:grid; grid-template-columns:minmax(0,1fr) 30%; column-gap:16px; }
  .list-mode article>div:last-child>div { grid-column:2; grid-row:1/4; align-self:center; padding:0; margin:0; }
}
</style>
