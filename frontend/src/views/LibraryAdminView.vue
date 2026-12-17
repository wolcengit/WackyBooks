<script setup>
import { computed, ref, watch } from 'vue';
import { useAppContext } from '../context.js';
import LibraryGroupTable from '../components/LibraryGroupTable.vue';

const {
  session: { busy, catalog, catalogLoaded },
  libraryManager: { scanLibrary, editLibrary, deleteLibrary },
} = useAppContext();

const sections = [['publishers', '出版社'], ['authors', '作者'], ['series', '系列'], ['tags', '标签']];
const page = ref(1);
const showTitles = ref(false);
const scanning = id => catalog.value.scanningLibraries?.includes(id);
const size = computed(() => catalog.value.pageSizes?.Libraries ?? 10);
const byName = new Intl.Collator('zh-CN-u-co-pinyin', { numeric: true });
const sortedLibraries = computed(() => [...catalog.value.libraries].sort((a, b) => byName.compare(a.Name, b.Name) || a.ID - b.ID));
const pages = computed(() => Math.max(1, Math.ceil(sortedLibraries.value.length / size.value)));
const libraries = computed(() => sortedLibraries.value.slice((page.value - 1) * size.value, page.value * size.value));
watch(pages, total => { page.value = Math.min(page.value, total); });
</script>

<template>
  <main class="content library-admin">
    <div class="page-heading">
      <h1>书库管理</h1>
      <div class="actions">
        <button class="primary" @click="editLibrary()">＋ 新增书库</button>
      </div>
    </div>
    <div class="table-wrap">
      <table class="library-list" aria-label="书库">
        <thead><tr><th>书库</th><th>目录</th><th class="quantity">书籍 / 音频 / 视频 / 图片</th><th class="operations">操作</th></tr></thead>
        <tbody>
          <tr v-for="lib in libraries" :key="lib.ID">
            <td>{{ lib.Name }}</td>
            <td class="path">{{ lib.Directory }}</td>
            <td class="quantity">
              <span class="media-label">书籍 / 音频 / 视频 / 图片</span>
              <span v-if="catalogLoaded">{{ catalog.libraryCounts?.[lib.ID] ?? 0 }} / {{ catalog.audioCounts?.[lib.ID] ?? 0 }} / {{ catalog.videoCounts?.[lib.ID] ?? 0 }} / {{ catalog.imageCounts?.[lib.ID] ?? 0 }}</span>
              <span v-else>…</span>
            </td>
            <td><div class="actions">
              <button :disabled="busy || scanning(lib.ID)" @click="scanLibrary(lib)">{{ scanning(lib.ID) ? '任务进行中' : '重扫' }}</button>
              <button :disabled="busy || scanning(lib.ID)" @click="scanLibrary(lib, 'check')">可用性检查</button>
              <button @click="editLibrary(lib)">编辑</button>
              <button class="danger" :disabled="busy" @click="deleteLibrary(lib)">删除</button>
            </div></td>
          </tr>
          <tr v-if="!libraries.length"><td colspan="4">{{ catalogLoaded ? '暂无书库' : '加载中…' }}</td></tr>
        </tbody>
      </table>
    </div>
    <nav v-if="pages > 1" class="shelf-pagination" aria-label="书库分页">
      <button :disabled="page <= 1" @click="page--">上一页</button>
      <span>{{ page }} / {{ pages }}</span>
      <button :disabled="page >= pages" @click="page++">下一页</button>
    </nav>
    <section v-if="!showTitles" class="section-heading">
      <h2>书籍显示名称管理</h2>
      <button @click="showTitles = true">查看书名与 AI 整理</button>
    </section>
    <LibraryGroupTable v-else kind="titles" label="书籍显示名称" />
    <LibraryGroupTable v-for="[kind, label] in sections" :key="kind" :kind="kind" :label="label" />
  </main>
</template>
