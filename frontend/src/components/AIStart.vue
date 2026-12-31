<script setup>
import { ref, computed } from 'vue';
import { aiProviders } from '../lib/aiProviders.js';
import { useAppContext } from '../context.js';

const props = defineProps({ kind: String, label: String, names: Array, query: String, loading: Boolean });
const { session: { api, busy, task, notice }, routing: { go } } = useAppContext();
const dialog = ref(null), scope = ref('incremental'), error = ref(''), config = ref(null);
const selected = computed(() => props.names.filter(n => props.kind === 'titles' || n !== '未知' + props.label));
function open() {
  scope.value = selected.value.length ? 'selected' : props.query.trim() ? 'search' : 'incremental';
  config.value = null;
  dialog.value.showModal();
  return task(async () => { config.value = await (await api('/api/ai/config')).json(); }, error);
}
function start() {
  return task(async () => {
    const data = { Kind: props.kind, Scope: scope.value };
    if (scope.value === 'selected') data.Names = selected.value;
    if (scope.value === 'search') data.Query = props.query.trim();
    await api('/api/ai/jobs', 'POST', data);
    dialog.value?.close();
    notice.value = props.label + '分析任务已提交';
    go('admin-ai', 'jobs');
  }, error);
}
</script>

<template>
  <button :disabled="busy || loading" @click="open">AI 整理</button>
  <dialog ref="dialog" :aria-label="'AI 整理' + label" @cancel="busy && $event.preventDefault()">
    <form class="form" @submit.prevent="start">
      <h2>AI 整理{{ label }}</h2>
      <template v-if="config?.Enabled">
        <p>{{ config.Model }} · {{ aiProviders[config.Provider] }}</p>
        <label>处理范围<select v-model="scope">
          <option value="selected" :disabled="!selected.length">已选名称（{{ selected.length }} 项）</option>
          <option value="search" :disabled="!query.trim()">当前搜索结果</option>
          <option value="incremental">仅新增或有变化的名称</option>
          <option value="all">全部{{ label }}（重新分析）</option>
        </select></label>
        <p v-if="kind === 'titles'" class="admin-hint">将显示名称和作品数量发送至 {{ config.BaseURL }}，识别微信号、推广链接等。显示名称可能含联系方式。</p>
        <p v-else class="admin-hint">将分类名称、作品数量和候选名称发送至 {{ config.BaseURL }}。跳过未知分类。</p>
        <p v-if="kind === 'titles' && config.AutoApproveAbove != null">书名仅允许自动移除明确的联系方式尾注。</p>
        <p v-if="config.AutoApproveAbove != null"><strong>自动审核已开启</strong>，置信度超过 {{ config.AutoApproveAbove }}% 的无冲突模型建议可直接修改所有书库中的匹配记录。</p>
        <p v-else>建议经人工审核后才会生效。</p>
      </template>
      <p v-else-if="config">AI 服务尚未启用。</p>
      <p v-if="error" class="error" role="alert">{{ error }}</p>
      <div class="actions">
        <button type="button" :disabled="busy" @click="dialog.close()">取消</button>
        <button v-if="config?.Enabled" class="primary" :disabled="busy">开始分析</button>
        <a v-else-if="config" class="button primary" href="#admin/ai">配置 AI 服务</a>
      </div>
    </form>
  </dialog>
</template>
