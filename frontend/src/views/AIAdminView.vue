<script setup>
import { computed, onUnmounted, ref, watch } from 'vue';
import { dateLabel } from '../format.js';
import { useAppContext } from '../context.js';

const { session: { api, busy, notice, task }, routing: { parts } } = useAppContext();
const tabs = { review: '建议审核', jobs: '分析任务', aliases: '别名规则', history: '变更历史' };
const types = { titles: '书籍显示名称', publishers: '出版社', authors: '作者', series: '系列' };
const statuses = { queued: '等待中', running: '运行中', completed: '已完成', failed: '失败', paused: '已暂停', canceled: '已取消' };
const scopes = { selected: '已选', incremental: '增量', all: '全部', search: '搜索结果' };
const tab = computed(() => Object.hasOwn(tabs, parts.value[1]) ? parts.value[1] : 'review');
const kind = ref(''), query = ref(''), status = ref('pending'), error = ref('');
const empty = () => ({ items: [], page: 1, pages: 1, total: 0 });
const result = ref(empty()), checked = ref([]), loading = ref(false);
const pending = computed(() => tab.value === 'review' && status.value === 'pending');
const deleted = ref(false);
const selectable = computed(() => pending.value || tab.value !== 'review');
const selected = computed(() => result.value.items.filter(row => checked.value.includes(row.id)));
const undoable = computed(() => selected.value.filter(item => !item.undone));
const chosenKind = computed(() => selected.value[0]?.kind);
const mixed = computed(() => selected.value.some(row => row.kind !== chosenKind.value));
const unavailable = computed(() => selected.value.some(row => !row.count));
const confirmed = ref(false);
const keep = ref([]);
const bySource = computed(() => new Map(rows.value.map(row => [row.source, row])));
const cycles = computed(() => {
  if (rows.value[0]?.kind === 'titles') return [];
  const groups = [], seen = new Set();
  for (const row of rows.value) {
    const path = [];
    let next = row;
    while (next && !seen.has(next.id)) {
      seen.add(next.id);
      path.push(next);
      next = bySource.value.get(next.target);
    }
    const start = path.indexOf(next);
    if (start >= 0) groups.push(path.slice(start));
  }
  return groups;
});
const unresolved = computed(() => cycles.value.some((_, i) => !keep.value[i]));
function destination(row) {
  if (rows.value.length === 1) return target.value.trim();
  if (row.kind === 'titles') return row.target;
  let next = row;
  for (let i = 0; i < rows.value.length; i++) {
    if (keep.value.includes(next.id)) return next.source;
    if (!bySource.value.has(next.target)) return next.target;
    next = bySource.value.get(next.target);
  }
  return '待选择';
}
const changed = computed(() => rows.value.some(row => row.changed));
const dialog = ref(null), rows = ref([]), target = ref(''), remember = ref(false), reviewError = ref('');
let request, timer;
async function load(page = result.value.page, poll = false) {
  clearTimeout(timer);
  request?.abort();
  const current = request = new AbortController();
  if (!poll) loading.value = true;
  error.value = '';
  const params = new URLSearchParams({ page, kind: kind.value, q: query.value.trim(), status: status.value });
  if (deleted.value) params.set('deleted', '1');
  try {
    const data = await (await api('/api/ai/' + tab.value + '?' + params, 'GET', undefined, false, current.signal)).json();
    if (request !== current) return;
    checked.value = poll && data.page === result.value.page
      ? checked.value.filter(id => data.items.some(item => item.id === id))
      : [];
    result.value = data;
    if (tab.value === 'jobs' && data.active) timer = setTimeout(() => load(data.page, true), 2500);
  } catch (e) {
    if (!current.signal.aborted) error.value = e.message;
  } finally { if (current === request) loading.value = false; }
}
watch(tab, () => { deleted.value = false; query.value = ''; status.value = 'pending'; kind.value = ''; dialog.value?.close(); });
watch([tab, kind, status, query, deleted], (_, old) => {
  clearTimeout(timer);
  request?.abort();
  request = null;
  result.value = empty();
  checked.value = [];
  loading.value = true;
  if (old?.[3] !== query.value && query.value) timer = setTimeout(() => load(1), 250);
  else void load(1);
}, { immediate: true });
onUnmounted(() => { clearTimeout(timer); request?.abort(); request = null; });

function act(path, body, message, method = 'POST') {
  return task(async () => {
    try {
      await api('/api/ai/' + path, method, body);
    } catch (e) {
      if (e.status === 409) await load();
      throw e;
    }
    notice.value = message;
    await load();
  });
}
function ignore(items) {
  return act('review', { Action: 'ignore', IDs: items.map(i => i.id) }, '已忽略所选建议');
}
function review(items) {
  keep.value = [];
  rows.value = items;
  target.value = items.length === 1 ? items[0].target : '';
  remember.value = false;
  confirmed.value = false;
  reviewError.value = '';
  dialog.value.showModal();
}
function accept() {
  return task(async () => {
    if (unresolved.value || (changed.value && !confirmed.value)) return;
    const evidence = Object.fromEntries(rows.value.map(i => [i.id, i.evidence]));
    try {
      await api('/api/ai/review', 'POST', { Action: 'accept', IDs: rows.value.map(i => i.id), Keep: keep.value, Evidence: evidence, Confirmed: confirmed.value, Target: target.value.trim(), Remember: remember.value });
    } catch (e) {
      if (e.status !== 409) throw e;
      await load();
      if (!rows.value.some(row => !result.value.items.some(item => item.id === row.id && item.evidence === row.evidence))) throw e;
      dialog.value?.close();
      notice.value = e.message;
      return;
    }
    dialog.value?.close();
    notice.value = '建议已应用';
    await load();
  }, reviewError);
}
function undo(items) {
  const prompt = items.length === 1
    ? '撤销这次' + types[items[0].kind] + '变更？将恢复 ' + items[0].count + ' 部作品的原有信息'
    : '按从新到旧的顺序撤销 ' + items.length + ' 条变更？将恢复相关作品的原有信息';
  if (confirm(prompt + '，并移除这些变更新增的别名规则。'))
    return act('history', { Action: 'undo', IDs: items.map(i => i.id) }, '已撤销 ' + items.length + ' 条变更');
}
function remove(items) {
  if (tab.value === 'jobs') {
    if (confirm('删除选中的 ' + items.length + ' 个分析任务？排队和运行中的任务将停止，已生成的建议和已应用的变更会保留。删除后无法恢复任务。'))
      return act('jobs', { IDs: items.map(i => i.id) }, '已删除 ' + items.length + ' 个分析任务', 'DELETE');
    return;
  }
  const aliases = tab.value === 'aliases';
  const label = aliases ? '别名规则' : '变更记录';
  const prompt = aliases
    ? '删除 ' + (items.length === 1 ? '「' + items[0].source + '」的' : items.length + ' 条') + '别名规则？已修改的书籍不会改变。此操作无法撤销。'
    : '删除 ' + items.length + ' 条变更记录？书目和别名规则保持不变，可在「已删除」中恢复记录。';
  if (confirm(prompt))
    return act(tab.value, { IDs: items.map(i => i.id) }, '已删除 ' + items.length + ' 条' + label, 'DELETE');
}
function restore(items) {
  if (confirm('恢复 ' + items.length + ' 条变更记录到历史列表？书目和别名规则保持不变。'))
    return act('history', { Action: 'restore', IDs: items.map(i => i.id) }, '已恢复 ' + items.length + ' 条变更记录');
}
function selectionLabel(item) {
  if (tab.value === 'jobs') return '选择分析任务 ' + item.id + ' ' + types[item.kind];
  if (tab.value === 'history') return '选择变更记录 ' + item.id + ' ' + types[item.kind];
  return '选择' + item.source;
}
function control(row, action) {
  if (action === 'cancel' && !confirm('取消此任务？已生成的建议将保留。')) return;
  return act('jobs', { ID: row.id, Action: action }, '任务状态已更新');
}
</script>

<template>
  <main class="content ai-admin">
    <div class="page-heading"><h1>AI 书目治理</h1><div class="actions"><a class="button" href="#admin-libraries">书库管理</a><a class="button" href="#admin/ai">AI 配置</a></div></div>
    <nav class="ai-tabs" aria-label="书目治理视图">
      <a v-for="(text,key) in tabs" :key="key" :href="'#admin-ai/' + key" :aria-current="tab === key ? 'page' : null">{{ text }}</a>
    </nav>
    <div class="ai-tools actions">
      <select v-model="kind" aria-label="分类"><option value="">全部分类</option><option v-for="(text,key) in types" :key="key" :value="key">{{ text }}</option></select>
      <select v-if="tab === 'review'" v-model="status" aria-label="审核状态"><option value="pending">待审核</option><option value="ignored">已忽略</option><option value="clean">无需变更</option></select>
      <select v-if="tab === 'history'" v-model="deleted" aria-label="记录状态"><option :value="false">变更记录</option><option :value="true">已删除</option></select>
      <input v-if="tab === 'review' || tab === 'aliases'" v-model="query" type="search" aria-label="搜索名称" placeholder="搜索名称" maxlength="200">
      <button :disabled="loading || busy" @click="load()">刷新</button>
      <span class="ai-total">共 {{ result.total }} 项</span>
      <template v-if="pending">
        <button :disabled="busy || loading || !checked.length" @click="ignore(selected)">批量忽略</button>
        <button class="primary" :disabled="busy || loading || !checked.length || mixed || unavailable" @click="review(selected)">批量接受{{ checked.length ? '（' + checked.length + '）' : '' }}</button>
      </template>
      <template v-else-if="selectable">
        <span v-if="checked.length">已选 {{ checked.length }} 项</span>
        <button v-if="deleted" class="primary" :disabled="busy || loading || !checked.length" @click="restore(selected)">批量恢复</button>
        <template v-else>
          <button v-if="tab === 'history'" :disabled="busy || loading || !undoable.length" @click="undo(undoable)">批量撤销{{ undoable.length ? '（' + undoable.length + '）' : '' }}</button>
          <button class="danger" :disabled="busy || loading || !checked.length" @click="remove(selected)">批量删除</button>
        </template>
      </template>
    </div>
    <p v-if="deleted" class="admin-hint">恢复记录只会将其移回变更历史，书目和别名规则保持不变。</p>
    <p v-if="pending && mixed" class="admin-hint">不同分类需分别接受。</p>
    <p v-if="pending && unavailable" class="admin-hint">请取消选择没有关联作品的建议，或将其忽略。</p>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <div class="table-wrap">
      <table :aria-label="tabs[tab]" :aria-busy="loading">
        <thead><tr>
          <th v-if="selectable" class="ai-check"><input type="checkbox" :aria-label="'全选当前页' + (pending ? '建议' : tabs[tab])" :disabled="busy || loading || !result.items.length" :checked="!!checked.length && checked.length === result.items.length" :indeterminate="!!checked.length && checked.length < result.items.length" @change="checked = $event.target.checked ? result.items.map(i => i.id) : []"></th>
          <th>分类</th>
          <template v-if="tab === 'jobs'"><th>模型 / 提交时间</th><th>状态</th><th>进度</th><th>调用 / Token</th></template>
          <template v-else-if="tab === 'history'"><th>名称变更</th><th>作品</th><th>操作人 / 来源</th><th>时间</th></template>
          <template v-else><th>原名称</th><th>目标名称</th><template v-if="tab === 'review'"><th>作品</th><th>依据 / 置信度</th></template></template>
          <th>操作</th>
        </tr></thead>
        <tbody :inert="loading || busy">
          <tr v-for="item in result.items" :key="item.id" :class="{ 'group-checked': checked.includes(item.id) }">
            <td v-if="selectable" class="ai-check"><input v-model="checked" type="checkbox" :value="item.id" :aria-label="selectionLabel(item)"></td>
            <td class="ai-kind">{{ types[item.kind] }}<small v-if="tab === 'jobs'">{{ scopes[item.scope] }}</small></td>
            <template v-if="tab === 'jobs'">
              <td data-label="模型">{{ item.model }}<small>{{ dateLabel(item.created) }}</small></td>
              <td data-label="状态"><strong>{{ statuses[item.status] }}</strong><small v-if="item.error" class="error">{{ item.error }}</small></td>
              <td data-label="进度">{{ item.done }} / {{ item.total }}<progress v-if="item.total" :max="item.total" :value="item.done" /></td>
              <td data-label="调用 / Token">{{ item.calls }} / {{ item.tokens }}</td>
              <td><div class="actions">
                <button v-if="['running','queued'].includes(item.status)" :disabled="busy" @click="control(item,'pause')">暂停</button>
                <button v-if="['paused','failed'].includes(item.status)" :disabled="busy" @click="control(item,'resume')">{{ item.status === 'failed' ? '重试' : '继续' }}</button>
                <button v-if="!['completed','canceled'].includes(item.status)" class="danger" :disabled="busy" @click="control(item,'cancel')">取消</button>
                <a v-else href="#admin-ai/review">查看建议</a>
              </div></td>
            </template>
            <template v-else-if="tab === 'history'">
              <td data-label="名称变更"><div class="ai-changes"><div v-for="(to,from) in item.names" :key="from">{{ from }} → {{ to }}</div></div></td>
              <td data-label="作品">{{ item.count }}</td><td data-label="操作人">{{ item.actor }}<small>{{ item.origin === 'cleanup' ? '无效名称清理' : item.origin === 'ai_auto' ? 'AI 自动审核' : item.origin === 'ai' ? 'AI 人工审核' : '手工操作' }}</small></td>
              <td data-label="时间">{{ dateLabel(item.created) }}</td><td><div class="actions">
                <span v-if="item.undone">已撤销</span>
                <button v-else-if="!deleted" :disabled="busy" @click="undo([item])">撤销</button>
                <button v-if="deleted" :disabled="busy" @click="restore([item])">恢复</button>
                <button v-else class="danger" :disabled="busy" @click="remove([item])">删除</button>
              </div></td>
            </template>
            <template v-else>
              <td data-label="原名称">{{ item.source }}</td><td data-label="目标名称">{{ item.target }}</td>
              <template v-if="tab === 'review'"><td data-label="作品">{{ item.count }}<small v-if="item.changed">{{ item.count ? '关联已变化，原有 ' + item.previousCount + ' 部' : '已无关联作品' }}</small></td><td data-label="依据 / 置信度">{{ item.reason }}<small>{{ Math.round(item.confidence * 100) }}%</small></td></template>
              <td><div class="actions">
                <button v-if="tab === 'aliases'" class="danger" :disabled="busy" @click="remove([item])">删除</button>
                <template v-else-if="pending"><button :disabled="busy || !item.count" @click="review([item])">审核</button><button :disabled="busy" @click="ignore([item])">忽略</button></template>
                <button v-else :disabled="busy" @click="act('jobs', { Kind: item.kind, Scope: 'selected', Names: [item.source] }, '重新分析任务已提交')">重新分析</button>
              </div></td>
            </template>
          </tr>
          <tr v-if="!result.items.length"><td :colspan="(tab === 'aliases' ? 4 : 6) + Number(selectable)">{{ loading ? '加载中…' : '暂无记录' }}</td></tr>
        </tbody>
      </table>
    </div>
    <nav v-if="result.pages > 1" class="shelf-pagination"><button :disabled="loading || result.page <= 1" @click="load(result.page-1)">上一页</button>{{ result.page }} / {{ result.pages }}<button :disabled="loading || result.page >= result.pages" @click="load(result.page+1)">下一页</button></nav>
    <dialog ref="dialog" aria-label="审核建议" @cancel="busy && $event.preventDefault()">
      <form class="form" @submit.prevent="accept">
        <h2>审核{{ types[rows[0]?.kind] }}（{{ rows.length }} 项）</h2>
        <label v-for="(group, i) in cycles" :key="group[0].id">循环建议{{ cycles.length > 1 ? ' ' + (i + 1) : '' }} · 保留名称
          <select v-model="keep[i]" required :disabled="busy" style="width:100%;min-width:0">
            <option disabled :value="undefined">请选择保留名称</option>
            <option v-for="row in group" :key="row.id" :value="row.id">{{ row.source }}</option>
          </select>
        </label>
        <div class="ai-changes"><p v-for="row in rows" :key="row.id">{{ row.source }} → {{ keep.includes(row.id) ? '保留原名，忽略此建议' : destination(row) }} · {{ row.count }} 本<small v-if="destination(row) !== row.target">原建议 → {{ row.target }}</small><small v-if="row.changed">关联已变化，分析时为 {{ row.previousCount }} 本</small><small>{{ row.reason }}</small></p></div>
        <label v-if="changed" class="checkbox"><input v-model="confirmed" type="checkbox" required>已核对变化，同意将原建议应用到当前关联作品</label>
        <label v-if="rows.length === 1">目标名称<input v-model="target" required maxlength="200"></label>
        <p v-if="rows[0]?.kind === 'titles'" class="admin-hint">将更新所有书库中同名书籍的显示名称，保留原文件和书名元数据。同名作品仍各自独立。</p>
        <template v-else>
          <label class="checkbox"><input v-model="remember" type="checkbox">保存为别名规则（未知分类除外）</label>
          <p class="admin-hint">将修改所有书库的关联书籍。目标名称已存在时会合并。</p>
        </template>
        <p v-if="reviewError" class="error" role="alert">{{ reviewError }}</p>
        <div class="actions"><button type="button" :disabled="busy" @click="dialog.close()">取消</button><button class="primary" :disabled="busy || unresolved || (rows.length === 1 && (!target.trim() || target.trim() === rows[0].source))">确认应用</button></div>
      </form>
    </dialog>
  </main>
</template>
