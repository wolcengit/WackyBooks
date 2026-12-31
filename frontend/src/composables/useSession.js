import { android, client } from '../platform/index.js';
import { useProgress } from "./useProgress.js";
import { computed, onMounted, onUnmounted, ref, watch } from 'vue';
import { useStorage } from '@vueuse/core';

export function useSession() {
  const empty = () => ({ libraries: [], books: [], directories: {}, lists: {}, tags: [], reading: {}, favoriteDates: {} });
  const catalog = ref(empty()), ready = ref(false), signed = ref(false), setup = ref(false);
  const catalogLoading = ref(false), catalogLoaded = ref(false);
  const catalogError = ref('');
  let catalogPoll, catalogRequest, scanRequest;
  const scanPending = ref(false);
  let tagRevision = 0, favoriteRevision = 0;

  function setCatalogTags(tags) {
    catalog.value.tags = tags;
    tagRevision++;
  }

  function setCatalogFavorites({ lists, favoriteDates }) {
    catalog.value.lists = lists;
    catalog.value.favoriteDates = favoriteDates;
    favoriteRevision++;
  }

  function watchScan(libraryID) {
    if (libraryID) catalog.value.scanningLibraries = [...new Set([...(catalog.value.scanningLibraries || []), libraryID])];
    clearTimeout(catalogPoll);
    scanRequest?.abort();
    scanPending.value = true;
    const request = new AbortController();
    scanRequest = request;
    catalogPoll = setTimeout(async () => {
      if (!signed.value) return;
      try {
        const perLibrary = admin.value && catalogParams.has('audioCounts');
        const scanning = await (await api('/api/scan/status' + (perLibrary ? '?libraries=1' : ''), 'GET', undefined, false, request.signal)).json();
        if (request !== scanRequest) return;
        if (perLibrary) {
          if (!scanning.length || catalog.value.scanningLibraries?.some(id => !scanning.includes(id))) return await loadCatalog();
          catalog.value.scanningLibraries = scanning;
          watchScan();
        } else if (scanning) watchScan();
        else await loadCatalog();
      } catch (error) {
        if (request === scanRequest && signed.value) {
          notice.value = error.message;
          watchScan();
        }
      }
    }, 3000);
  }

  function stopWatchingScan() {
    clearTimeout(catalogPoll);
    scanRequest?.abort();
    scanRequest = null;
    scanPending.value = false;
  }

  function resetCatalog() {
    stopWatchingScan();
    catalogRequest?.abort();
    catalogRequest = null;
    catalog.value = empty();
    catalogLoaded.value = false;
    catalogLoading.value = false;
    catalogError.value = '';
  }

  const busy = ref(false), notice = ref(''), query = ref(''), password = ref('');
  const currentPassword = ref(''), newPassword = ref(''), imageVersion = ref(0);
  const savedUsername = useStorage('wackybooks-saved-username', null);
  const username = ref(''), rememberUsername = ref(false);
  const ldapEnabled = ref(false), oidcEnabled = ref(false), identity = ref(null);
  const admin = computed(() => identity.value?.admin === true);

  function resetLogin() {
    username.value = savedUsername.value ?? '';
    rememberUsername.value = !!savedUsername.value;
  }
  resetLogin();
  watch(rememberUsername, enabled => {
    if (!enabled) savedUsername.value = null;
  });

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
        resetLogin();
        resetCatalog();
        void loadSession().catch(() => {});
      }
      throw Object.assign(new Error(error.error || '请求失败'), { status: response.status, current: error.current, missingList: error.missingList, version: error.version });
    }
    return response;
  }
  let catalogParams = new URLSearchParams({ view: 'home' });
  function ensureCatalog(page, route) {
    if (catalogLoaded.value && page === 'read' && catalog.value.books.some(b => String(b.ID) === route[1])) {
      // A scan can change the page that originally contained this book.
      catalogRequest?.abort();
      catalogRequest = null;
      catalogLoading.value = false;
      catalogParams = new URLSearchParams({ view: 'read', name: route[1] });
      return;
    }
    const view = ['home', 'publishers', 'authors', 'series', 'library', 'favorites', 'tags', 'search', 'read', 'video', 'images'].includes(page) ? page : 'meta';
    const params = new URLSearchParams({ view });
    if (page === 'admin-libraries') params.set('audioCounts', '1');
    if (['video', 'images'].includes(view)) {
      const [, library = '', tab = 'all', format = '', q = '', number = '1', group = ''] = route;
      Object.entries({ library, tab, format, q, page: number, group }).forEach(([key, value]) => params.set(key, value));
    } else if (view === 'library') {
      params.set('library', route[1] || '');
      params.set('name', route.slice(2).join('/'));
    } else if (['publishers', 'authors', 'series', 'tags', 'read'].includes(view)) {
      params.set('name', route[1] || '');
    }
    const keys = ['video', 'images'].includes(view) ? ['view','library','tab','format','q','page','group'] : ['view','library','name','audioCounts'];
    if ((catalogLoaded.value || catalogLoading.value) && keys.every(key => params.get(key) === catalogParams.get(key))) return;
    catalogParams = params;
    catalogLoaded.value = false;
    void loadCatalog().catch(error => { notice.value = error.message; });
  }

  function browsePage(page, groupPage, list) {
    if (catalogLoading.value) return;
    catalogParams.set(list == null ? 'page' : `list:${list}`, page);
    if (groupPage != null) catalogParams.set('groupPage', groupPage);
    void loadCatalog().catch(error => { notice.value = error.message; });
  }

  async function loadCatalog() {
    stopWatchingScan();
    catalogRequest?.abort();
    const request = new AbortController();
    catalogRequest = request;
    const requestedTagRevision = tagRevision;
    const requestedFavoriteRevision = favoriteRevision;
    catalogLoading.value = true;
    catalogError.value = '';
    try {
      const data = await (await api(`/api/catalog?${catalogParams}`, 'GET', undefined, false, request.signal)).json();
      if (request !== catalogRequest) return;
      const search = catalogParams.get('view') === 'search';
      const tags = !search && requestedTagRevision === tagRevision ? data.tags : catalog.value.tags;
      const favorites = !search && requestedFavoriteRevision === favoriteRevision ? data : catalog.value;
      catalog.value = {
        ...data, libraries: data.libraries || [], tags,
        lists: favorites.lists, favoriteDates: favorites.favoriteDates,
      };
      catalogLoaded.value = true;
      imageVersion.value++;
      if (data.scanning && !scanPending.value) watchScan();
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
      const name = username.value.trim();
      if (!name) throw new Error('请输入账户');
      await (await api('/api/login', 'POST', { username: name, password: password.value })).json();
      if (!setup.value && rememberUsername.value) savedUsername.value = name;
      password.value = '';
      setup.value = false;
      identity.value = await loadSession();
      catalogLoaded.value = false;
      signed.value = true;
    });
  }
  function logout() {
    if (android && !window.confirm('退出将删除本账号的服务器下载和下载任务。确定退出？')) return;
    const keepLocal = android && client.capabilities >= 3 && !window.confirm('同时永久删除本机导入的文档和笔记？选择取消可保留，重新登录同一账号后可访问。');
    return task(async () => {
      for (const fn of [...beforeLogout].reverse()) await fn();
      const remaining=await sync.prepareLogout();
      if (remaining && !window.confirm('仍有 '+remaining+' 项记录没有同步。确定永久删除并退出？取消可返回“下载与同步”处理。')) return;
      await api('/api/logout', 'POST');
      sync.clear(keepLocal);
      window.dispatchEvent(new CustomEvent('wb:logout',{detail:{keepLocal}}));
      signed.value = false;
      identity.value = null;
      resetLogin();
      resetCatalog();
      location.hash = 'home';
      await loadSession();
    });
  }
  const beforeLogout = [];
  function onLogout(fn) { beforeLogout.push(fn); }
  const sync = useProgress({ api, identity, signed, notice, catalog, onLogout });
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
    if (session.setup) username.value = 'Admin';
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
        return;
      }
    } catch (error) { notice.value = error.message; }
    finally { ready.value = true; }
  });
  onUnmounted(resetCatalog);

  return { sync, catalog, ensureCatalog, browsePage, setCatalogTags, setCatalogFavorites, watchScan, scanPending, catalogLoading, catalogLoaded, catalogError, ready, signed, setup, busy, notice, query, password, currentPassword, newPassword, imageVersion, username, rememberUsername, ldapEnabled, oidcEnabled, identity, admin, api, loadCatalog, loadSession, task, login, logout, onLogout, changePassword };
}
