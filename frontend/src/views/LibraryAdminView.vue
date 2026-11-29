<script setup>
import { useAppContext } from '../context.js';

const {
  session: { busy, catalog },
  libraryManager: { scan, scanLibrary, editLibrary, deleteLibrary },
} = useAppContext();
</script>

<template>
  <main class="content">
    <div class="page-heading"><h1>书库管理</h1><div class="actions"><button @click="scan" :disabled="busy">重新扫描</button><button class="primary" @click="editLibrary()">＋ 新增书库</button></div></div>
    <div class="table-wrap">
      <table><thead><tr><th>书库</th><th>目录</th><th>操作</th></tr></thead><tbody>
        <tr v-for="lib in catalog.libraries" :key="lib.ID"><td>{{ lib.Name }}</td><td class="path">{{ lib.Directory }}</td><td><div class="actions"><button :disabled="busy" @click="scanLibrary(lib)">重扫</button><button @click="editLibrary(lib)">编辑</button><button class="danger" @click="deleteLibrary(lib)">删除</button></div></td></tr>
        <tr v-if="!catalog.libraries.length"><td colspan="3">暂无书库</td></tr>
      </tbody></table>
    </div>
  </main>
</template>
