<script setup>
import { onMounted, ref } from 'vue';
import { aiProviders } from '../lib/aiProviders.js';
import { useAppContext } from '../context.js';

const { session: { api, busy, task }, routing: { parts } } = useAppContext();
const form = ref(null), error = ref(''), message = ref('');
const open = ref(parts.value[1] === 'ai');
onMounted(async () => {
  try { form.value = await (await api('/api/ai/config')).json(); }
  catch (e) { error.value = e.message; }
});
function save(test) {
  return task(async () => {
    message.value = '';
    const result = await (await api('/api/ai/' + (test ? 'test' : 'config'), 'POST', form.value)).json();
    if (!test) form.value = result;
    message.value = test ? '模型连接和 JSON 格式验证通过' : 'AI 配置已保存';
  }, error);
}
</script>

<template>
  <details class="ldap-panel" :open="open" @toggle="open = $event.target.open">
    <summary>AI 配置<span class="config-state" :class="{enabled: form?.Enabled}">{{ form?.Enabled ? '已启用' : '未启用' }}</span></summary>
    <form v-if="form" class="ldap-form" @submit.prevent="save(false)" @input="message = error = ''">
      <label class="ldap-toggle ldap-wide"><input v-model="form.Enabled" type="checkbox">启用 AI 书目治理</label>
      <label>服务类型<select v-model="form.Provider" @change="form.Key = ''; form.HasKey = form.ClearKey = false">
        <option v-for="(label, provider) in aiProviders" :key="provider" :value="provider">{{ label }}</option>
      </select></label>
      <label>模型名称<input v-model.trim="form.Model" :required="form.Enabled" maxlength="200" autocomplete="off"></label>
      <label>服务基地址<input v-model.trim="form.BaseURL" type="url" required @input="form.Key = ''; form.HasKey = form.ClearKey = false">
        <small>{{ form.Provider === 'ollama' ? '例如 http://127.0.0.1:11434' : '例如 https://ai.example.org/v1' }}</small>
      </label>
      <label>API Key<input v-model="form.Key" type="password" :disabled="form.ClearKey" autocomplete="new-password" :placeholder="form.HasKey ? '留空保留已保存的密钥' : '可选'"></label>
      <label v-if="form.HasKey" class="ldap-toggle ldap-wide"><input v-model="form.ClearKey" type="checkbox">清除已保存的密钥</label>
      <label>请求超时（秒）<input v-model.number="form.Timeout" type="number" min="1" max="600" required></label>
      <label>每批名称数量<input v-model.number="form.Batch" type="number" min="1" max="30" required></label>
      <label>失败重试次数<input v-model.number="form.Retries" type="number" min="0" max="3" required></label>
      <label class="ldap-toggle"><input v-model="form.AfterScan" type="checkbox" :disabled="!form.Enabled">扫描后自动生成增量建议</label>
      <label class="ldap-toggle"><input type="checkbox" :checked="form.AutoApproveAbove != null" @change="form.AutoApproveAbove = $event.target.checked ? 95 : null">自动审核并应用高置信度建议</label>
      <label v-if="form.AutoApproveAbove != null">置信度超过（%）<input v-model.number="form.AutoApproveAbove" type="number" min="0" max="100" step="1" required></label>
      <p v-if="form.AutoApproveAbove != null" class="admin-hint ldap-wide">新建议超过阈值时会直接修改所有书库中的匹配记录。等于阈值、归入未知分类、别名规则和有合并冲突的建议仍需人工审核。可在变更历史中撤销。</p>
      <p class="admin-hint ldap-wide">分析会向所选服务发送分类名称、作品数量及候选名称，不发送正文。保存配置将暂停未完成的任务。</p>
      <div class="actions ldap-wide">
        <button type="button" :disabled="busy || !form.Model" @click="save(true)">测试连接</button>
        <button class="primary" :disabled="busy">保存 AI 配置</button>
        <a class="button" href="#admin-ai">AI 书目治理</a>
      </div>
    </form>
    <p v-if="error" role="alert" class="error ldap-result">{{ error }}</p>
    <p v-if="message" role="status" class="ldap-result">{{ message }}</p>
  </details>
</template>
