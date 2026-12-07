import { onUnmounted, ref, watch } from 'vue';

export function useAdmin({ api, task, notice, loadCatalog, scanPending, catalogLoading, loadSession, catalog, ldapEnabled, signed, admin }, { page }) {
  const ldapForm = ref(null), ldapMessage = ref(''), ldapError = ref('');
  const ldapTestUsername = ref(''), ldapTestPassword = ref('');
  const oidcForm = ref(null), oidcMessage = ref(''), oidcError = ref('');
  const tasks = ref([]);
  const pageSizeInput = ref(10), settingsMessage = ref(''), settingsError = ref('');

  async function loadTasks() { tasks.value = (await (await api('/api/tasks')).json()) ?? []; }
  function taskStatus(status) { return ({ queued: '等待中', running: '运行中', completed: '已完成', failed: '失败' })[status] || status; }
  function saveSystemSettings() {
    return task(async () => {
      settingsMessage.value = '';
      const settings = await (await api('/api/settings', 'POST', { BooksPerPage: pageSizeInput.value })).json();
      catalog.value.booksPerPage = settings.BooksPerPage;
      pageSizeInput.value = settings.BooksPerPage;
      settingsMessage.value = '系统参数已保存';
    }, settingsError);
  }

  async function loadLDAP() {
    const settings = await (await api('/api/ldap')).json();
    ldapForm.value = {
      ...settings,
      UserFilter: settings.UserFilter || '(uid={username})',
      IDAttribute: settings.IDAttribute || 'entryUUID',
    };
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
      await api(test ? '/api/ldap/test' : '/api/ldap', 'POST',
        testLogin ? { ...ldapForm.value, TestUsername, TestPassword } : ldapForm.value);
      if (!test) {
        ldapEnabled.value = ldapForm.value.Enabled;
        await loadLDAP();
      }
      ldapMessage.value = testLogin ? 'LDAP 用户搜索和密码验证通过' : test ? 'LDAP 连接和搜索范围验证通过' : 'LDAP 配置已保存';
    }, ldapError);
  }

  watch([page, admin, signed], ([route, isAdmin, isSigned]) => {
    if (!isAdmin || !isSigned) return;
    if (route === 'admin') {
      pageSizeInput.value = catalog.value.booksPerPage ?? 10;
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
  const taskStates = new Map();
  watch([signed, page], ([isSigned, currentPage]) => {
    clearInterval(taskPoll);
    if (isSigned && currentPage === 'admin' && admin.value) {
      void loadTasks().then(() => {
        for (const item of tasks.value) taskStates.set(item.ID, item.Status);
      }).catch(error => { notice.value = error.message; });
      taskPoll = setInterval(() => {
        void loadTasks().then(() => {
          let finished = false;
          for (const item of tasks.value) {
            const previous = taskStates.get(item.ID);
            if (previous !== item.Status && item.Status === 'completed') finished = true;
            taskStates.set(item.ID, item.Status);
          }
          if (finished && !scanPending.value && !catalogLoading.value) {
            return loadCatalog();
          }
        }).catch(error => { notice.value = error.message; });
      }, 3000);
    }
  });

  onUnmounted(() => clearInterval(taskPoll));

  return { tasks, loadTasks, taskStatus, pageSizeInput, settingsMessage, settingsError, saveSystemSettings, ldapForm, ldapMessage, ldapError, ldapTestUsername, ldapTestPassword, ldapAction, oidcForm, oidcMessage, oidcError, oidcAction };
}
