<script setup>
import { computed, ref, watch } from 'vue';
import { link } from '../format.js';

const props = defineProps({
  label: { type: String, required: true },
  route: { type: String, required: true },
  groups: { type: Array, required: true },
  browse: Object,
  pageSize: { type: Number, default: 24 },
  selected: { type: [String, Number], default: '' },
});

const emit = defineEmits(['turn']);
const page = ref(1);
const pageCount = computed(() => props.browse?.groupPages ?? Math.max(1, Math.ceil(props.groups.length / props.pageSize)));
const currentPage = computed(() => props.browse?.groupPage ?? Math.min(page.value, pageCount.value));
function turn(next) {
  if (props.browse) emit('turn', props.browse.page, next);
  else page.value = next;
}
const visibleGroups = computed(() => {
  if (props.browse) return props.groups;
  const offset = (currentPage.value - 1) * props.pageSize;
  return props.groups.slice(offset, offset + props.pageSize);
});

const selectedPage = computed(() => {
  const index = props.groups.findIndex(group => (group.id ?? group.name) === props.selected);
  return Math.floor(Math.max(0, index) / props.pageSize) + 1;
});
watch([() => props.selected, selectedPage], () => {
  page.value = selectedPage.value;
}, { immediate: true });
</script>

<template>
  <section class="group-list" :aria-label="label">
    <ul class="group-grid">
      <li v-for="group in visibleGroups" :key="group.id ?? group.name">
        <a :href="link(route, group.id ?? group.name)" :aria-current="(group.id ?? group.name) === selected ? 'location' : null">
          {{ group.name }}
        </a>
      </li>
    </ul>
    <nav v-if="pageCount > 1" class="shelf-pagination" :aria-label="label + '分页'">
      <button type="button" :disabled="currentPage === 1" @click="turn(currentPage - 1)">上一页</button>
      <span role="status">第 {{ currentPage }} / {{ pageCount }} 页</span>
      <button type="button" :disabled="currentPage === pageCount" @click="turn(currentPage + 1)">下一页</button>
    </nav>
  </section>
</template>

<style scoped>
.group-list {
  margin-bottom: 1.5rem;
  padding: .75rem;
  border: 1px solid var(--line);
  border-radius: .9rem;
  background: var(--panel);
}
.group-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 8rem), 1fr));
  gap: .35rem .65rem;
  margin: 0;
  padding: 0;
  list-style: none;
}
.group-grid a {
  display: block;
  height: 100%;
  padding: .4rem .55rem;
  border-radius: .45rem;
  overflow-wrap: anywhere;
}
.group-grid a:hover, .group-grid a:focus-visible, .group-grid a[aria-current] {
  background: var(--active);
  color: var(--accent-dark);
}
.group-grid a[aria-current] { font-weight: 700; }
.list-mode .group-grid { grid-template-columns:1fr; gap:0; }
.list-mode li + li { border-top:1px solid var(--line); }
</style>
