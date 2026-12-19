<script setup>
import { onMounted, onUnmounted, ref } from 'vue';
import { useAppContext } from '../context.js';
import { dateLabel } from '../format.js';

const { session: { api, task, busy } } = useAppContext();
const opdsURL = new URL('/opds', window.location.origin).href;
const mcpURL = new URL('/mcp', window.location.origin).href;
const copyLabels = { key: '设备密钥', opds: 'OPDS 地址', mcp: 'MCP 配置' };
const endpoint = '/api/opds/keys';
const keys = ref(null), name = ref(''), error = ref('');
const active = ref(null), original = ref(''), manual = ref(''), copied = ref('');
let resetTimer;

async function load() {
  error.value = '';
  try { keys.value = await (await api(endpoint)).json(); }
  catch (err) { error.value = err.message; }
}
onMounted(load);
onUnmounted(() => clearTimeout(resetTimer));

function dismiss() {
  clearTimeout(resetTimer);
  active.value = null;
  original.value = manual.value = copied.value = error.value = '';
}

function create() {
  return task(async () => {
    dismiss();
    const { ID, Name, Created, CanCopy } = await (await api(endpoint, 'POST', { Name: name.value.trim() })).json();
    keys.value.unshift({ ID, Name, Created, CanCopy });
    name.value = '';
  }, error);
}

async function writeClipboard(text) {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    // Some LAN HTTP sites only support copying a selected text field.
    const field = document.createElement('textarea');
    const previous = document.activeElement;
    field.readOnly = true;
    field.value = text;
    field.style.cssText = 'position:fixed;top:0;left:-9999px';
    document.body.append(field);
    try {
      field.select();
      return document.execCommand('copy');
    } catch {
      return false;
    } finally {
      field.remove();
      previous?.focus({ preventScroll: true });
    }
  }
}

function copy(key, kind) {
  dismiss();
  active.value = { id: key.ID, kind };
  if (key.CanCopy) return copyActive(key);
}

function copyActive(key) {
  return task(async () => {
    const { kind } = active.value;
    let secret;
    try {
      const body = { ID: key.ID, Secret: original.value.trim() || undefined };
      const response = await api(endpoint + '/copy', 'POST', body);
      secret = (await response.json()).Secret;
    } catch (err) {
      if (err.status === 409) key.CanCopy = false;
      throw err;
    }
    key.CanCopy = true;
    original.value = '';
    let text = secret;
    if (kind === 'opds') text = opdsURL + '/' + secret;
    if (kind === 'mcp') {
      text = JSON.stringify({ mcpServers: { wackybooks: { url: mcpURL, headers: { Authorization: 'Bearer ' + secret } } } }, null, 2);
    }
    if (await writeClipboard(text)) {
      copied.value = copyLabels[kind] + '已复制';
      resetTimer = setTimeout(dismiss, 2500);
    } else {
      manual.value = text;
    }
  }, error);
}

function revoke(key) {
  if (!confirm('撤销「' + key.Name + '」的密钥？该设备将无法再使用此密钥访问 OPDS 和 MCP。')) return;
  return task(async () => {
    dismiss();
    await api(endpoint, 'DELETE', { ID: key.ID });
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
    <p class="admin-hint">使用「复制 OPDS 地址」后，阅读器的用户名和密码可留空。地址包含完整设备密钥，请勿分享。</p>
    <p v-if="error && !active" role="alert" class="error">{{ error }}</p>
    <template v-if="keys === null">
      <button v-if="error" @click="load">重试</button>
      <p v-else role="status">正在读取设备列表…</p>
    </template>
    <template v-else>
      <form v-if="keys.length < 20" class="actions" @submit.prevent="create">
        <input v-model="name" aria-label="设备名称" placeholder="设备名称，例如我的阅读器" maxlength="60" required autocomplete="off">
        <button class="primary" :disabled="busy || !name.trim()">创建密钥</button>
      </form>
      <p v-else class="admin-hint">已达到 20 个密钥上限</p>
      <p v-if="!keys.length" class="admin-hint">暂无已授权设备</p>
      <div v-for="key in keys" :key="key.ID" class="device" role="group" :aria-label="key.Name">
        <div class="device-row">
          <div><strong>{{ key.Name }}</strong><small>创建于 {{ dateLabel(key.Created) }}</small></div>
          <div class="actions">
            <button class="danger" :disabled="busy" @click="revoke(key)">撤销</button>
            <button :disabled="busy" title="复制设备密钥" @click="copy(key, 'key')">复制</button>
            <button :disabled="busy" @click="copy(key, 'opds')">复制 OPDS 地址</button>
            <button :disabled="busy" title="复制 MCP 配置" @click="copy(key, 'mcp')">复制 MCP</button>
          </div>
        </div>
        <template v-if="active?.id === key.ID">
          <small v-if="copied" role="status" class="success">{{ copied }}</small>
          <p v-if="error" role="alert" class="error">{{ error }}</p>
          <form v-if="!key.CanCopy" class="form" @submit.prevent="copyActive(key)">
            <p class="admin-hint">此设备缺少可复制的密钥。请补录原密钥，验证后将加密保存。若已遗失，请创建新密钥并更新设备配置。</p>
            <input v-model="original" type="password" aria-label="原设备密钥" placeholder="原设备密钥" required autocomplete="off" spellcheck="false">
            <div class="actions">
              <button class="primary" :disabled="busy || !original.trim()">验证并复制 {{ copyLabels[active.kind] }}</button>
              <button type="button" :disabled="busy" @click="dismiss">取消</button>
            </div>
          </form>
          <div v-else-if="manual" class="form">
            <p class="admin-hint">浏览器未允许自动复制，请手动复制下方内容。</p>
            <textarea readonly :aria-label="copyLabels[active.kind]" :rows="active.kind === 'mcp' ? 10 : 3" :value="manual" @click="$event.target.select()"></textarea>
            <button @click="dismiss">完成</button>
          </div>
        </template>
      </div>
    </template>
  </section>
</template>

<style scoped>
.opds-keys { max-width: 32rem; margin-top: 1.5rem; padding-top: 1rem; border-top: 1px solid var(--line); }
dl { display: grid; grid-template-columns: auto minmax(0, 1fr); gap: .4rem 1rem; margin: .9rem 0 1rem; }
dt, small { color: var(--muted); }
dd { margin: 0; overflow-wrap: anywhere; }
form.actions { margin-top: .75rem; }
form.actions input { flex: 1 1 12rem; }
.device { padding: .9rem 0; border-bottom: 1px solid var(--line); overflow-wrap: anywhere; }
.device-row { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: .65rem; }
.device-row > :first-child { flex: 1 1 13rem; min-width: 0; }
.device-row .actions { gap: .4rem; }
@media (max-width: 25rem) {
  dd code { font-size: .875rem; }
  .device-row .actions { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); width: 100%; }
  .device-row button { padding-inline: .25rem; }
}
small { display: block; }
.success { color: var(--accent); margin-top: .4rem; }
textarea { width: 100%; padding: .55rem .8rem; border: 1px solid var(--line); border-radius: .55rem; background: var(--panel); font: .85rem/1.5 monospace; resize: vertical; }
</style>
