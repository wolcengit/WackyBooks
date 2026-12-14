<script setup>
import { BookOpen, Star, Tags, UsersRound, LibraryBig, Building2, Music, Headphones, Film, Plus, FolderClosed, Settings2 } from '@lucide/vue';
import { Button } from '@/components/ui/button';
import { useAppContext } from '../context.js';
import { link } from '../format.js';

const emit = defineEmits(['navigate']);
const {
  session: { catalog, admin, catalogLoading },
  routing: { page, parts, go },
} = useAppContext();
const groups = [
  ['阅读', [['home', '我的书架', BookOpen], ['favorites', '我的收藏', Star], ['tags', '标签', Tags]]],
  ['分类浏览', [['authors', '作者', UsersRound], ['publishers', '出版社', Building2], ['series', '系列', LibraryBig]]],
  ['多媒体', [['audiobook', '有声书', Headphones], ['music', '音乐', Music], ['video', '视频', Film]]],
];
function libraryRoute(lib) {
  return ['music','audiobook','video'].includes(lib.Kind) ? lib.Kind : 'library';
}
function selected(key) {
  return page.value === key && (!['music','audiobook','video'].includes(key) || !parts.value[1]);
}
</script>

<template>
  <aside class="sidebar" @click="$event.target.closest('a,button') && emit('navigate')">
    <nav v-for="[group, links] in groups" :key="group" :aria-label="group">
      <div class="nav-title">{{ group }}</div>
      <a v-for="[key, label, icon] in links" :key="key" :href="link(key)" :aria-current="selected(key) ? 'page' : null">
        <component :is="icon" :size="18" />{{ label }}
      </a>
    </nav>
    <nav :aria-busy="catalogLoading" aria-label="书库">
      <div class="nav-title">
        我的书库
        <Button v-if="admin" variant="ghost" size="icon-xs" @click="go('admin-libraries')" title="管理书库" aria-label="管理书库"><Plus class="size-4" /></Button>
      </div>
      <a v-for="lib in catalog.libraries" :key="lib.ID" :href="link(libraryRoute(lib),lib.ID)" :aria-current="page===libraryRoute(lib) && parts[1]===String(lib.ID) ? 'page' : null">
        <FolderClosed :size="18" />{{ lib.Name }}
      </a>
      <a v-if="admin && !catalog.libraries.length" href="#admin-libraries"><Settings2 :size="18" />书库管理</a>
    </nav>
  </aside>
</template>
