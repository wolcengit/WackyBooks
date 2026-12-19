import { computed, onMounted, onUnmounted, ref, watch } from 'vue';
import { link } from '../format.js';

export function useNavigation({ signed, admin, catalog, query, ensureCatalog }) {
  const parts = ref([]);
  const returnRoutes = new Map();
  const page = computed(() => parts.value[0] || 'home');
  const adminNavigation = [['admin-libraries', '书库管理'], ['admin-ai', 'AI 书目治理'], ['admin-users', '用户管理'], ['admin', '后台管理']];
  const pages = new Set(['home', 'favorites', 'tags', 'authors', 'publishers', 'series', 'library', 'search', 'read',
    'music', 'video', 'images', 'profile', 'about', 'device', ...adminNavigation.map(([route]) => route)]);
  const adminPage = computed(() => adminNavigation.find(([route]) => route === page.value)?.[1]);
  const standalone = computed(() => !!adminPage.value || ['search','read','profile','about','device'].includes(page.value));
  const book = computed(() => catalog.value.books.find(b => String(b.ID) === parts.value[1]));
  const library = computed(() => catalog.value.libraries.find(l => String(l.ID) === parts.value[1]));

  const account = ref(null);

  function readRoute() {
    const before = parts.value;
    try {
      parts.value = (location.hash.slice(1) || 'home').split('/').map(decodeURIComponent);
    } catch {
      parts.value = ['home'];
    }
    if (!pages.has(page.value)) {
      parts.value = ['home'];
      history.replaceState(history.state, '', link('home'));
    }
    const current = link(...parts.value);
    const prior = link(...before);
    if (standalone.value && before.length && current !== prior) {
      if (returnRoutes.get(prior) !== current) returnRoutes.set(current, prior);
      else returnRoutes.delete(prior);
    }
    if (!standalone.value) returnRoutes.clear();
    if (page.value === 'search') query.value = parts.value[1] || '';
    if (signed.value && adminPage.value && !admin.value) go('home');
    if (account.value) account.value.open = false;
    window.scrollTo(0, 0);
  }
  function go(...segments) {
    if (account.value) account.value.open = false;
    location.hash = link(...segments);
  }
  function back() { location.hash = returnRoutes.get(link(...parts.value)) || 'home'; }

  readRoute();
  watch([signed, parts], ([loggedIn, route]) => {
    if (loggedIn && page.value !== 'about') ensureCatalog(page.value, route);
  });
  watch([signed, admin], ([loggedIn, isAdmin]) => {
    if (loggedIn && adminPage.value && !isAdmin) go('home');
    if (!loggedIn) returnRoutes.clear();
  });
  onMounted(() => window.addEventListener('hashchange', readRoute));
  onUnmounted(() => window.removeEventListener('hashchange', readRoute));

  return { parts, page, adminNavigation, adminPage, standalone, book, library, account, go, back };
}
