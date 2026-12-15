<script setup>
import { onMounted, ref } from 'vue';
import { useAppContext } from '../context.js';
import { dateLabel } from '../format.js';

const { session: { api, task, busy } } = useAppContext();
const origin = window.location.origin;
const opdsURL = new URL('/opds', origin).href;
const mcpURL = new URL('/mcp', origin).href;
const endpoint = '/api/opds/keys';
const keys = ref(null), name = ref(''), issued = ref(null), error = ref('');
const copied = ref(''), manualConfig = ref(''), secretField = ref(null);

async function load() {
  error.value = '';
  try { keys.value = await (await api(endpoint)).json(); }
  catch (err) { error.value = err.message; }
}
onMounted(load);

function create() {
  return task(async () => {
    const { Secret, ...key } = await (await api(endpoint, 'POST', { Name: name.value.trim() })).json();
    keys.value.unshift(key);
    issued.value = { id: key.ID, secret: Secret };
    name.value = '';
    copied.value = manualConfig.value = '';
  }, error);
}

async function copyValue(kind) {
  const current = issued.value;
  const value = kind === 'mcp'
    ? JSON.stringify({ mcpServers: { wackybooks: { url: mcpURL, headers: { Authorization: 'Bearer ' + current.secret } } } }, null, 2)
    : current.secret;
  error.value = copied.value = manualConfig.value = '';
  try {
    await navigator.clipboard.writeText(value);
    if (issued.value === current) copied.value = kind;
  } catch {
    if (issued.value !== current) return;
    if (kind === 'mcp') manualConfig.value = value;
    else secretField.value.select();
    error.value = '无法访问剪贴板，请手动复制' + (kind === 'mcp' ? '下方的 MCP 配置。' : '选中的密钥。');
  }
}

function dismiss() {
  issued.value = null;
  manualConfig.value = error.value = '';
}

function revoke(key) {
  if (!confirm('撤销「' + key.Name + '」的密钥？该设备将无法再使用此密钥访问 OPDS 和 MCP。')) return;
  return task(async () => {
    await api(endpoint, 'DELETE', { ID: key.ID });
    if (issued.value?.id === key.ID) dismiss();
    keys.value = keys.value.filter(item => item.ID !== key.ID);
  }, error);
}
</script>

<template>
  <section class="opds-keys" aria-labelledby="opds-heading">
    <h2 id="opds-heading">OPDS 与 MCP 设备密钥</h2>
    <dl>
      <dt>OPDS 目录</dt><dd><code>{{ opdsURL }}</code></dd>
      <dt>OPDS 用户名</dt><dd><code>apikey</code></dd>
      <dt>MCP 地址</dt><dd><code>{{ mcpURL }}</code></dd>
    </dl>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <template v-if="keys === null">
      <button v-if="error" @click="load">重试</button>
      <p v-else role="status">正在读取设备列表…</p>
    </template>
    <template v-else>
      <div v-if="issued" class="form">
        <label>设备密钥（仅显示一次）
          <input ref="secretField" readonly :value="issued.secret" autocomplete="off" spellcheck="false" @click="$event.target.select()">
        </label>
        <div class="actions">
          <button class="primary" @click="copyValue('key')">{{ copied === 'key' ? '密钥已复制' : '复制密钥' }}</button>
          <button @click="copyValue('mcp')">{{ copied === 'mcp' ? 'MCP 配置已复制' : '复制 MCP 配置' }}</button>
          <button @click="dismiss">完成</button>
        </div>
        <textarea v-if="manualConfig" aria-label="MCP 配置" readonly rows="8" :value="manualConfig" @click="$event.target.select()"></textarea>
      </div>
      <form v-else-if="keys.length < 20" class="actions" @submit.prevent="create">
        <input v-model="name" aria-label="设备名称" placeholder="设备名称，例如我的阅读器" maxlength="60" required autocomplete="off">
        <button class="primary" :disabled="busy || !name.trim()">创建密钥</button>
      </form>
      <p v-else class="admin-hint">已达到 20 个密钥上限</p>
      <p v-if="!keys.length" class="admin-hint">暂无已授权设备</p>
      <div v-for="key in keys" :key="key.ID" class="device">
        <div><strong>{{ key.Name }}</strong><small>创建于 {{ dateLabel(key.Created) }}</small></div>
        <button class="danger" :disabled="busy" @click="revoke(key)">撤销</button>
      </div>
    </template>
  </section>
</template>

<style scoped>
.opds-keys { max-width: 32rem; margin-top: 1.5rem; padding-top: 1rem; border-top: 1px solid var(--line); }
dl { display: grid; grid-template-columns: auto minmax(0, 1fr); gap: .4rem 1rem; }
dt, small { color: var(--muted); }
dd { margin: 0; overflow-wrap: anywhere; }
form input { flex: 1 1 12rem; }
.device { display: grid; grid-template-columns: minmax(0, 1fr) auto; align-items: center; gap: .75rem; padding: .8rem 0; border-bottom: 1px solid var(--line); overflow-wrap: anywhere; }
small { display: block; }
</style>
