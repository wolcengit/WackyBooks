import { computed, onMounted, onUnmounted, ref } from 'vue';

export function useSession() {
  const empty = () => ({ libraries: [], books: [], directories: {}, lists: {}, reading: {}, favoriteDates: {} });
  const catalog = ref(empty()), ready = ref(false), signed = ref(false), setup = ref(false);
  const catalogLoading = ref(false), catalogLoaded = ref(false);
  const catalogError = ref('');
  let catalogPoll, catalogRequest;

  function resetCatalog() {
    clearTimeout(catalogPoll);
    catalogRequest?.abort();
    catalogRequest = null;
    catalog.value = empty();
    catalogLoaded.value = false;
    catalogLoading.value = false;
    catalogError.value = '';
  }

  const busy = ref(false), notice = ref(''), query = ref(''), password = ref('');
  const currentPassword = ref(''), newPassword = ref(''), imageVersion = ref(0);
  const username = ref('Admin'), ldapEnabled = ref(false), oidcEnabled = ref(false), identity = ref(null);
  const admin = computed(() => identity.value?.admin === true);

  async function api(path, method = 'GET', body, keepalive = false, signal) {
    const response = await fetch(path, {
      method, keepalive, signal,
      headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
    if (!response.ok) {
      const error = await response.json().catch(() => ({}));
      if (response.status === 401 && signed.value && !signal?.aborted) {
        signed.value = false;
        identity.value = null;
        username.value = 'Admin';
        resetCatalog();
        void loadSession().catch(() => {});
      }
      throw new Error(error.error || '请求失败');
    }
    return response;
  }
  async function loadCatalog() {
    clearTimeout(catalogPoll);
    catalogRequest?.abort();
    const request = new AbortController();
    catalogRequest = request;
    catalogLoading.value = true;
    catalogError.value = '';
    try {
      const data = await (await api('/api/catalog', 'GET', undefined, false, request.signal)).json();
      if (request !== catalogRequest) return;
      catalog.value = { ...data, libraries: data.libraries || [] };
      catalogLoaded.value = true;
      imageVersion.value++;
      clearTimeout(catalogPoll);
      if (data.scanning) {
        catalogPoll = setTimeout(() => {
          if (signed.value) void loadCatalog().catch(error => { notice.value = error.message; });
        }, 3000);
      }
    } catch (error) {
      if (request !== catalogRequest) return;
      catalogError.value = error.message;
      if (catalogLoaded.value) throw error;
    } finally {
      if (request === catalogRequest) {
        catalogRequest = null;
        catalogLoading.value = false;
      }
    }
  }

  async function task(work, errorTarget = notice) {
    if (busy.value) return;
    busy.value = true;
    errorTarget.value = '';
    try { await work(); }
    catch (error) { errorTarget.value = error.message; }
    finally { busy.value = false; }
  }
  function login() {
    return task(async () => {
      const user = await (await api('/api/login', 'POST', { username: username.value, password: password.value })).json();
      password.value = '';
      setup.value = false;
      identity.value = { username: user.Username, admin: user.Admin, source: user.Source };
      catalogLoaded.value = false;
      signed.value = true;
      void loadCatalog().catch(error => { notice.value = error.message; });
    });
  }
  function logout() {
    return task(async () => {
      await api('/api/logout', 'POST');
      signed.value = false;
      identity.value = null;
      username.value = 'Admin';
      resetCatalog();
      location.hash = 'home';
      await loadSession();
    });
  }
  function changePassword() {
    return task(async () => {
      await api('/api/password', 'POST', { current: currentPassword.value, password: newPassword.value });
      currentPassword.value = newPassword.value = '';
      notice.value = '密码已更新';
    });
  }

  async function loadSession() {
    const session = await (await api('/api/session')).json();
    setup.value = session.setup;
    ldapEnabled.value = session.ldapEnabled;
    oidcEnabled.value = session.oidcEnabled;
    return session;
  }

  onMounted(async () => {
    try {
      const session = await loadSession();
      identity.value = session;
      if (session.authenticated) {
        catalogLoaded.value = false;
        signed.value = true;
        ready.value = true;
        void loadCatalog().catch(error => { notice.value = error.message; });
        return;
      }
    } catch (error) { notice.value = error.message; }
    finally { ready.value = true; }
  });
  onUnmounted(resetCatalog);

  return { catalog, catalogLoading, catalogLoaded, catalogError, ready, signed, setup, busy, notice, query, password, currentPassword, newPassword, imageVersion, username, ldapEnabled, oidcEnabled, identity, admin, api, loadCatalog, loadSession, task, login, logout, changePassword };
}
