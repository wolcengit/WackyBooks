<script setup>
import { computed } from 'vue';
import { ChevronLeft, ChevronRight } from '@lucide/vue';

const props = defineProps({ page: Number, total: Number, limit: Number, label: String });
defineEmits(['turn']);
const pages = computed(() => Math.ceil(props.total / props.limit));
</script>

<template>
  <nav v-if="total || page > 1" class="shelf-pagination" :aria-label="label + '分页'">
    <button :disabled="page <= 1" aria-label="上一页" title="上一页" @click="$emit('turn', page - 1)"><ChevronLeft :size="18" /></button>
    <span role="status">第 {{ page }} / {{ pages }} 页</span>
    <button :disabled="page >= pages" aria-label="下一页" title="下一页" @click="$emit('turn', page + 1)"><ChevronRight :size="18" /></button>
  </nav>
</template>
