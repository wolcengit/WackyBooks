<script setup>
import { onUnmounted, ref } from 'vue';
import { useAppContext } from '../context.js';
import { link } from '../format.js';
import { Music, Headphones, Film, Plus } from '@lucide/vue';

function libraryRoute(lib) {
  return ['music','audiobook','video'].includes(lib.Kind) ? lib.Kind : 'library';
}

const {
  session: { catalog, admin, catalogLoading },
  routing: { navigation, page, parts, library, go },
} = useAppContext();

const narrow = window.matchMedia('(max-width: 740px)');
const compact = ref(narrow.matches);
function updateLayout() { compact.value = narrow.matches; }
narrow.addEventListener('change', updateLayout);
onUnmounted(() => narrow.removeEventListener('change', updateLayout));

function switchLibrary(event) { window.location.hash = event.target.value; }
</script>

<template>
  <aside class="sidebar">
    <nav aria-label="书架导航">
      <a v-for="[key, label, icon] in navigation" :key="key" :href="link(key)" :class="{ active: page===key }" :aria-current="page===key ? 'page' : null"><span aria-hidden="true">{{ icon }}</span>{{ label }}</a>
      <a href="#music" :class="{ active: page==='music' && !parts[1] }"><span><Music :size="17" /></span>音乐</a>
      <a href="#audiobook" :class="{ active: page==='audiobook' && !parts[1] }"><span><Headphones :size="17" /></span>有声书</a>
      <a href="#video" :class="{ active: page==='video' && !parts[1] }" :aria-current="page==='video' && !parts[1] ? 'page' : null"><span aria-hidden="true"><Film :size="17" /></span>视频</a>
    </nav>
    <nav :aria-busy="catalogLoading" class="libraries" aria-label="书库">
      <div class="nav-title">
        <span>书库</span>
        <select v-if="compact" aria-label="切换书库" :value="library && page === libraryRoute(library) ? link(page, library.ID) : ''" @change="switchLibrary">
          <option disabled value="">选择书库（{{ catalog.libraries.length }}）</option>
          <option v-for="lib in catalog.libraries" :key="lib.ID" :value="link(libraryRoute(lib), lib.ID)">{{ lib.Name }}</option>
        </select>
        <button v-if="admin" @click="go('admin-libraries')" title="管理书库" aria-label="管理书库"><Plus :size="18" /></button>
      </div>
      <template v-if="!compact">
        <a v-for="lib of catalog.libraries" :key="lib.ID" :href="link(libraryRoute(lib),lib.ID)" :class="{ active: page===libraryRoute(lib) && parts[1]===String(lib.ID) }" :aria-current="page===libraryRoute(lib) && parts[1]===String(lib.ID) ? 'page' : null"><span aria-hidden="true">▰</span>{{ lib.Name }}</a>
      </template>
    </nav>
  </aside>
</template>
