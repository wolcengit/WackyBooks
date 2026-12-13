<script setup>
import { computed, ref, watch, onUnmounted, nextTick } from 'vue';
import { useAppContext } from '../context.js';
import AIStart from './AIStart.vue';

const props = defineProps({ kind: String, label: String });
const { session: { api, busy, task, notice, catalog, catalogLoaded }, tracks } = useAppContext();
const tags = props.kind === 'tags';
const titles = props.kind === 'titles';
const unknown = tags || titles ? null : '未知' + props.label;
const result = ref({ items: [], page: 1, pages: 1 });
const query = ref(''), loading = ref(true), error = ref('');
const dialog = ref(null), input = ref(null), selected = ref(null), name = ref(''), editError = ref('');
const conflict = ref(false), merge = ref(false);
const works = ref(null), work = ref(null);
const fileStem = computed(() => work.value?.Path.split('/').pop().replace(/\.[^.]+$/, ''));
const libraryName = id => catalog.value.libraries.find(lib => lib.ID === id)?.Name || id;
const checked = ref(new Set());
const pageNames = computed(() => result.value.items.map(item => item.Name));
const checkedOnPage = computed(() => pageNames.value.filter(n => checked.value.has(n)).length);
const deletable = computed(() => [...checked.value].filter(n => n !== unknown));
const batchDialog = ref(null), destination = ref(''), batchError = ref('');
const deleting = ref(false), batchNames = ref([]);
const batchTitle = computed(() => (deleting.value ? '删除' : '合并') + props.label);
const invalidTarget = computed(() => !destination.value.trim() ||
  (batchNames.value.length === 1 && batchNames.value[0] === destination.value.trim()));
let request, timer;

async function load(page = result.value.page) {
  clearTimeout(timer);
  request?.abort();
  const current = request = new AbortController();
  loading.value = true;
  error.value = '';
  const params = new URLSearchParams({ kind: props.kind, page, q: query.value.trim() });
  try {
    const data = await (await api('/api/library/groups?' + params, 'GET', undefined, false, current.signal)).json();
    if (current === request) result.value = data;
  } catch (e) {
    if (!current.signal.aborted) error.value = e.message;
  } finally {
    if (current === request) loading.value = false;
  }
}

watch([catalog, catalogLoaded], () => {
  if (catalogLoaded.value) void load();
}, { immediate: true });
watch(query, () => {
  checked.value.clear();
  loading.value = true;
  clearTimeout(timer);
  request?.abort();
  timer = setTimeout(() => load(1), 250);
});
onUnmounted(() => {
  clearTimeout(timer);
  request?.abort();
});

function togglePage(on) {
  for (const n of pageNames.value) {
    if (on) checked.value.add(n);
    else checked.value.delete(n);
  }
}

async function openBatch(remove) {
  deleting.value = remove;
  batchNames.value = remove ? deletable.value : [...checked.value];
  destination.value = remove ? unknown : '';
  batchError.value = '';
  await nextTick();
  batchDialog.value.showModal();
}

function submitBatch() {
  if (!batchNames.value.length || invalidTarget.value) return;
  return task(async () => {
    const target = destination.value.trim();
    const body = { Kind: props.kind, Names: batchNames.value };
    if (!deleting.value) Object.assign(body, { Name: target, Merge: true });
    await api('/api/library/groups', deleting.value ? 'DELETE' : 'POST', body);
    batchDialog.value.close();
    checked.value.clear();
    notice.value = props.label + (deleting.value ? '已删除，关联书籍已归入' : '已合并到') + '「' + target + '」';
    if (query.value && !target.toLowerCase().includes(query.value.trim().toLowerCase())) query.value = '';
    else await load();
  }, batchError);
}

function resetMerge() {
  conflict.value = merge.value = false;
  editError.value = '';
}
watch(name, resetMerge);

function loadWorks(page) {
  return task(async () => {
    const params = new URLSearchParams({ kind: 'titles', source: selected.value.Name, page });
    works.value = await (await api('/api/library/groups?' + params)).json();
    work.value = works.value.total === 1 ? works.value.items[0] : null;
    if (!works.value.total) throw new Error('书籍已变化，请刷新后重试');
  }, editError);
}

async function edit(item) {
  selected.value = item;
  name.value = item.Name;
  resetMerge();
  work.value = works.value = null;
  dialog.value.showModal();
  if (titles) await loadWorks(1);
  await nextTick();
  input.value?.select();
}

function save() {
  if (conflict.value && !merge.value) return;
  return task(async () => {
    const item = selected.value;
    const updated = name.value.trim();
    const merging = conflict.value && merge.value;
    if (tags) {
      await api('/api/tags?delta=1', 'POST', { Action: 'rename', ID: item.ID, Name: updated });
      tracks.refresh();
    } else {
      try {
        await api('/api/library/groups', 'POST', { Kind: props.kind, Old: item.Name, Name: updated, Merge: merging, BookID: work.value?.ID });
      } catch (e) {
        resetMerge();
        if (titles || e.status !== 409) throw e;
        conflict.value = true;
        return;
      }
    }
    dialog.value?.close();
    checked.value.delete(item.Name);
    notice.value = props.label + (merging ? '已合并' : titles ? '已更新' : '名称已更新');
    if (query.value && !updated.toLowerCase().includes(query.value.trim().toLowerCase())) query.value = '';
    else await load();
  }, editError);
}

function remove(item) {
  const message = tags
    ? '删除标签「' + item.Name + '」？将解除所有关联，不会删除书籍。'
    : '删除' + props.label + '「' + item.Name + '」？所有书库中关联的 ' + item.Count + ' 本书将归入「' + unknown + '」，不会删除书籍。';
  if (!confirm(message)) return;
  return task(async () => {
    if (tags) {
      await api('/api/tags?delta=1', 'POST', { Action: 'delete', ID: item.ID });
      tracks.refresh();
      notice.value = '标签已删除';
    } else {
      await api('/api/library/groups', 'DELETE', { Kind: props.kind, Old: item.Name });
      checked.value.delete(item.Name);
      notice.value = '「' + item.Name + '」已删除，关联书籍已归入「' + unknown + '」';
    }
    await load();
  });
}
</script>

<template>
  <section :aria-labelledby="'manage-' + kind">
    <div class="section-heading">
      <h2 :id="'manage-' + kind">{{ label }}管理
        <button v-if="checked.size" class="clear-selection" :disabled="busy" :aria-label="'清空已选' + label" @click="checked.clear()">已选 {{ checked.size }} 项 ×</button>
      </h2>
      <div class="group-tools">
        <template v-if="!tags">
          <AIStart :kind="kind" :label="label" :names="[...checked]" :query="query" :loading="loading" />
          <button v-if="!titles" :disabled="busy || loading || !checked.size" @click="openBatch(false)">合并</button>
          <button v-if="!titles" class="danger" :disabled="busy || loading || !deletable.length" @click="openBatch(true)">删除</button>
        </template>
        <input v-model="query" type="search" :aria-label="'搜索' + label" :placeholder="'搜索' + label" maxlength="200">
      </div>
    </div>
    <div class="table-wrap">
      <table :aria-label="label" :aria-busy="loading">
        <thead><tr>
          <th v-if="!tags" class="group-select">
            <input type="checkbox" :aria-label="'全选当前页' + label" :disabled="busy || loading || !!error || !pageNames.length"
              :checked="checkedOnPage > 0 && checkedOnPage === pageNames.length"
              :indeterminate="checkedOnPage > 0 && checkedOnPage < pageNames.length" @change="togglePage($event.target.checked)">
          </th>
          <th>{{ titles ? '显示名称' : '名称' }}</th><th class="quantity">{{ tags ? '关联数量' : '书籍数量' }}</th><th :class="titles ? 'title-operation' : 'operations'">操作</th>
        </tr></thead>
        <tbody>
          <tr v-if="error"><td :colspan="tags ? 3 : 4" class="error">{{ error }} <button @click="load()">重试</button></td></tr>
          <tr v-else-if="!result.items?.length"><td :colspan="tags ? 3 : 4">{{ loading ? '加载中…' : query ? '没有匹配的' + label : '暂无' + label }}</td></tr>
          <template v-else>
            <tr v-for="item in result.items" :key="item.ID ?? item.Name" :class="{ 'group-checked': checked.has(item.Name) }">
              <td v-if="!tags" class="group-select">
                <input v-model="checked" type="checkbox" :value="item.Name" :aria-label="'选择' + label + '「' + item.Name + '」'" :disabled="busy || loading">
              </td>
              <td>{{ item.Name }}</td>
              <td class="quantity">{{ item.Count }}</td>
              <td><div class="actions">
                <button :disabled="busy || loading" @click="edit(item)">编辑</button>
                <button v-if="!titles" class="danger" :disabled="busy || loading || item.Name === unknown" @click="remove(item)">删除</button>
              </div></td>
            </tr>
          </template>
        </tbody>
      </table>
    </div>
    <nav v-if="result.pages > 1" class="shelf-pagination" :aria-label="label + '分页'">
      <button :disabled="loading || result.page <= 1" @click="load(result.page - 1)">上一页</button>
      <span>{{ result.page }} / {{ result.pages }} · 共 {{ result.total }} 项</span>
      <button :disabled="loading || result.page >= result.pages" @click="load(result.page + 1)">下一页</button>
    </nav>
    <dialog v-if="!tags && !titles" ref="batchDialog" :aria-label="batchTitle" @cancel="busy && $event.preventDefault()">
      <form class="form" @submit.prevent="submitBatch">
        <h2>{{ batchTitle }}（{{ batchNames.length }} 项）</h2>
        <ul class="batch-names"><li v-for="n in batchNames" :key="n">{{ n }}</li></ul>
        <p v-if="deleting">所有书库中的关联书籍将归入「{{ unknown }}」，不会删除书籍。</p>
        <template v-else>
          <label>目标{{ label }}名称<input v-model="destination" :disabled="busy" required maxlength="200" autocomplete="off" autofocus></label>
          <p class="admin-hint">可输入新名称或已有名称。合并对所有书库生效。</p>
        </template>
        <p v-if="batchError" class="error" role="alert">{{ batchError }}</p>
        <div class="actions">
          <button type="button" :disabled="busy" @click="batchDialog.close()">取消</button>
          <button :class="deleting ? 'danger' : 'primary'" :disabled="busy || invalidTarget">确认{{ deleting ? '删除' : '合并' }}</button>
        </div>
      </form>
    </dialog>
    <dialog ref="dialog" :aria-label="'编辑' + label" @cancel="busy && $event.preventDefault()" @close="resetMerge">
      <form class="form" @submit.prevent="save">
        <h2>编辑{{ label }}</h2>
        <template v-if="titles && works?.total > 1">
          <label>同名书籍（{{ works.total }} 本）
            <select v-model="work" required :disabled="busy" class="title-work">
              <option disabled :value="null">请选择要编辑的书籍</option>
              <option v-for="b in works.items" :key="b.ID" :value="b">{{ libraryName(b.Library) }} / {{ b.Path }}</option>
            </select>
          </label>
          <nav v-if="works.pages > 1" class="shelf-pagination" aria-label="同名书籍分页">
            <button type="button" :disabled="busy || works.page <= 1" @click="loadWorks(works.page - 1)">上一页</button>
            {{ works.page }} / {{ works.pages }}
            <button type="button" :disabled="busy || works.page >= works.pages" @click="loadWorks(works.page + 1)">下一页</button>
          </nav>
        </template>
        <div v-if="work" class="admin-hint title-file">{{ libraryName(work.Library) }} / {{ work.Path }}
          <button v-if="name !== fileStem" type="button" :disabled="busy" @click="name = fileStem">使用文件名</button>
        </div>
        <label>名称<input ref="input" v-model="name" :disabled="busy" required :maxlength="tags ? 60 : 200" autocomplete="off"></label>
        <p v-if="titles" class="admin-hint">仅更新这本书的显示名称，保留文件名和原始书名。</p>
        <p v-else class="admin-hint">{{ tags ? '关联内容：' + selected?.Count + ' 项' : '关联书籍：' + selected?.Count + ' 本' }}</p>
        <p v-if="conflict" class="error merge-warning" role="alert">名称已存在。确认后，所有书库中的「{{ selected.Name }}」将合并到「{{ name.trim() }}」。</p>
        <p v-if="editError" class="error" role="alert">{{ editError }}</p>
        <div class="actions">
          <button type="button" :disabled="busy" @click="dialog.close()">取消</button>
          <label v-if="conflict" class="checkbox"><input v-model="merge" type="checkbox" :disabled="busy">合并</label>
          <button class="primary" :disabled="busy || (titles && !work) || !name.trim() || name.trim() === selected?.Name || (conflict && !merge)">{{ merge ? '确认合并' : '保存' }}</button>
        </div>
      </form>
    </dialog>
  </section>
</template>
