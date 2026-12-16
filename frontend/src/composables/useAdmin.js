import { onUnmounted, ref, watch } from 'vue';

export function useAdmin({ api, task, notice, loadCatalog, scanPending, catalogLoading, loadSession, catalog, ldapEnabled, signed, admin }, { page }) {
  const ldapForm = ref(null), ldapMessage = ref(''), ldapError = ref('');
  const ldapTestUsername = ref(''), ldapTestPassword = ref('');
  const oidcForm = ref(null), oidcMessage = ref(''), oidcError = ref('');
  const tasks = ref([]);
  const pageSizes = ref(null), pageDefaults = ref(null), settingsMessage = ref(''), settingsError = ref('');

  const taskPage = ref(1), taskPages = ref(1);
  let revision = '', completed, pending;
  async function loadTasks(target = taskPage.value, poll = false) {
    if (poll && pending) return;
    const request = pending = new AbortController();
    try {
      const params = new URLSearchParams({ page: target, revision: poll ? revision : '' });
      const result = await (await api('/api/tasks?' + params, 'GET', undefined, false, request.signal)).json();
      if (request !== pending) return;
      if (result.items) tasks.value = result.items;
      taskPage.value = result.page;
      taskPages.value = result.pages;
      revision = result.revision;
      if (completed !== undefined && completed !== result.completed && !scanPending.value && !catalogLoading.value) await loadCatalog();
      if (request === pending) completed = result.completed;
    } catch (error) {
      if (request === pending) notice.value = error.message;
    } finally {
      if (request === pending) pending = null;
    }
  }
  function taskStatus(status) { return ({ queued: '等待中', running: '运行中', canceling: '取消中', canceled: '已取消', committing: '提交中', completed: '已完成', failed: '失败' })[status] || status; }
  function cancelScan(item) {
    if (!confirm('取消书库「' + item.Library + '」的「' + item.Type + '」任务？')) return;
    return task(async () => {
      try {
        await api('/api/tasks', 'POST', { Action: 'cancel', ID: item.ID });
        notice.value = '已请求取消「' + item.Library + '」的「' + item.Type + '」任务';
      } finally {
        if (page.value === 'admin') await loadTasks();
      }
    });
  }
  async function loadSystemSettings(signal) {
    const data = await (await api('/api/settings', 'GET', undefined, false, signal)).json();
    if (signal.aborted) return;
    pageSizes.value = data.current;
    pageDefaults.value = data.defaults;
  }
  function resetPageSizes() {
    pageSizes.value = { ...pageDefaults.value };
    settingsError.value = '';
    settingsMessage.value = '已填入默认值，保存后生效';
  }
  function saveSystemSettings() {
    return task(async () => {
      settingsMessage.value = '';
      const settings = await (await api('/api/settings', 'POST', pageSizes.value)).json();
      catalog.value.booksPerPage = settings.BooksPerPage;
      catalog.value.pageSizes = settings;
      pageSizes.value = { ...settings };
      if (page.value === 'admin') await loadTasks(1);
      settingsMessage.value = '系统参数已保存';
    }, settingsError);
  }

  async function loadLDAP() {
    const settings = await (await api('/api/ldap')).json();
    ldapForm.value = settings;
  }
  async function loadOIDC() {
    const settings = await (await api('/api/oidc')).json();
    oidcForm.value = { ...settings };
  }
  function oidcAction(test) {
    return task(async () => {
      oidcMessage.value = '';
      await api(test ? '/api/oidc/test' : '/api/oidc', 'POST', oidcForm.value);
      if (!test) {
        await loadOIDC();
        await loadSession();
      }
      oidcMessage.value = test ? 'OIDC 发现文档和登录端点可用' : 'OIDC 配置已保存';
    }, oidcError);
  }
  function ldapAction(test) {
    return task(async () => {
      ldapMessage.value = '';
      const TestUsername = ldapTestUsername.value.trim(), TestPassword = ldapTestPassword.value;
      const testLogin = test && (TestUsername || TestPassword);
      const config = { ...ldapForm.value };
      if (config.Mode === 'direct') {
        config.BindDN = config.BindPassword = '';
        config.AttributesInBind = false;
      }
      try {
        await api(test ? '/api/ldap/test' : '/api/ldap', 'POST',
          testLogin ? { ...config, TestUsername, TestPassword } : config);
      } finally {
        ldapTestPassword.value = '';
      }
      if (!test) {
        ldapEnabled.value = ldapForm.value.Enabled;
        await loadLDAP();
      }
      ldapMessage.value = !test ? 'LDAP 配置已保存' : testLogin ? 'LDAP 登录验证通过'
        : config.Mode === 'direct' ? 'LDAP 连接成功，尚未验证用户绑定' : 'LDAP 连接和搜索范围验证通过';
    }, ldapError);
  }

  watch([page, admin, signed], ([route, isAdmin, isSigned], _, onCleanup) => {
    if (!isAdmin || !isSigned) return;
    if (route === 'admin') {
      pageSizes.value = null;
      const controller = new AbortController();
      onCleanup(() => controller.abort());
      void loadSystemSettings(controller.signal).catch(error => {
        if (!controller.signal.aborted) settingsError.value = error.message;
      });
      settingsMessage.value = '';
      settingsError.value = '';
      ldapForm.value = null;
      ldapMessage.value = '';
      ldapError.value = '';
      ldapTestUsername.value = '';
      ldapTestPassword.value = '';
      void loadLDAP().catch(error => { ldapError.value = error.message; });
      oidcForm.value = null;
      oidcMessage.value = '';
      oidcError.value = '';
      void loadOIDC().catch(error => { oidcError.value = error.message; });
    }
  });

  let taskPoll;
  watch([signed, page, admin], ([isSigned, currentPage]) => {
    clearInterval(taskPoll);
    pending?.abort();
    pending = null;
    completed = undefined;
    revision = '';
    tasks.value = [];
    taskPage.value = taskPages.value = 1;
    if (isSigned && currentPage === 'admin' && admin.value) {
      void loadTasks();
      taskPoll = setInterval(() => loadTasks(taskPage.value, true), 3000);
    }
  });

  onUnmounted(() => clearInterval(taskPoll));

  return { tasks, taskPage, taskPages, loadTasks, taskStatus, cancelScan, pageSizes, resetPageSizes, settingsMessage, settingsError, saveSystemSettings, ldapForm, ldapMessage, ldapError, ldapTestUsername, ldapTestPassword, ldapAction, oidcForm, oidcMessage, oidcError, oidcAction };
}
