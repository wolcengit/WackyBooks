<script setup>
import { useAppContext } from '../context.js';
import { link } from '../format.js';

const {
  session: { catalog, admin, catalogLoading },
  routing: { navigation, page, parts, go },
} = useAppContext();
</script>

<template>
  <aside class="sidebar">
    <nav aria-label="书架导航">
      <a v-for="[key, label, icon] in navigation" :key="key" :href="link(key)" :class="{ active: page===key }" :aria-current="page===key ? 'page' : null"><span aria-hidden="true">{{ icon }}</span>{{ label }}</a>
    </nav>
    <nav :aria-busy="catalogLoading" class="libraries" aria-label="书库">
      <div class="nav-title"><span>书库</span><button v-if="admin" @click="go('admin-libraries')" title="管理书库" aria-label="管理书库">＋</button></div>
      <a v-for="lib of catalog.libraries" :key="lib.ID" :href="link('library',lib.ID)" :class="{ active: page==='library' && parts[1]===String(lib.ID) }" :aria-current="page==='library' && parts[1]===String(lib.ID) ? 'page' : null"><span aria-hidden="true">▰</span>{{ lib.Name }}</a>
    </nav>
  </aside>
</template>
