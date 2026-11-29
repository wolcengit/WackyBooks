<script setup>
defineProps({ headers: { type: Array, required: true }, rows: { type: Array, required: true } });
</script>

<template>
<div class="file-table" tabindex="0" aria-label="CSV 表格">
  <table>
    <thead><tr><th v-for="(header, index) in headers" :key="index" scope="col">{{ header || '列 ' + (index + 1) }}</th></tr></thead>
    <tbody><tr v-for="(row, index) in rows" :key="index">
      <td v-for="(cell, column) in row" :key="column">{{ cell }}</td>
    </tr></tbody>
  </table>
  <p v-if="!rows.length" class="empty">没有数据行</p>
</div>
</template>
