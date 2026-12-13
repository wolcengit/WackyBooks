<script setup>
import { provide } from 'vue';
import AppHeader from './components/AppHeader.vue';
import LibrarySidebar from './components/LibrarySidebar.vue';
import AppDialogs from './components/AppDialogs.vue';
import SignInView from './views/SignInView.vue';
import ReaderView from './views/ReaderView.vue';
import LibraryAdminView from './views/LibraryAdminView.vue';
import AIAdminView from './views/AIAdminView.vue';
import UserAdminView from './views/UserAdminView.vue';
import SystemAdminView from './views/SystemAdminView.vue';
import ProfileView from './views/ProfileView.vue';
import BookshelfView from './views/BookshelfView.vue';
import { appContext } from './context.js';
import { useSession } from './composables/useSession.js';
import { useNavigation } from './composables/useNavigation.js';
import { useSearch } from './composables/useSearch.js';
import { useShelves } from './composables/useShelves.js';
import { useDialogs } from './composables/useDialogs.js';
import { useTags } from './composables/useTags.js';
import { useFavorites } from './composables/useFavorites.js';
import { useLibraryManager } from './composables/useLibraryManager.js';
import { useUsers } from './composables/useUsers.js';
import { useAdmin } from './composables/useAdmin.js';
import { useReader } from './composables/useReader.js';

const session = useSession();
const routing = useNavigation(session);
const searchState = useSearch(session, routing);
const shelves = useShelves(session, routing, searchState);
const dialogs = useDialogs(session);
const favorites = useFavorites(session, routing, searchState, dialogs);
const tags = useTags(session, routing, dialogs);
const libraryManager = useLibraryManager(session, dialogs);
const userManager = useUsers(session, routing, dialogs);
const system = useAdmin(session, routing);
const reader = useReader(session, routing);

provide(appContext, {
  session, routing, searchState, shelves, dialogs, favorites, tags, libraryManager,
  userManager, system, reader,
});

const { signed, admin, notice } = session;
const { page, standalone } = routing;
</script>

<template>
  <AppHeader />
  <p v-if="notice" class="notice" role="status">
    {{ notice }} <button @click="notice = ''" aria-label="关闭通知">×</button>
  </p>

  <SignInView v-if="!signed" />
  <div v-else class="layout" :class="{ wide: standalone }">
    <LibrarySidebar v-if="!standalone" />
    <ReaderView v-if="page === 'read'" />
    <LibraryAdminView v-else-if="page === 'admin-libraries' && admin" />
    <AIAdminView v-else-if="page === 'admin-ai' && admin" />
    <UserAdminView v-else-if="page === 'admin-users' && admin" />
    <SystemAdminView v-else-if="page === 'admin' && admin" />
    <ProfileView v-else-if="page === 'profile'" />
    <BookshelfView v-else />
  </div>
  <AppDialogs />
</template>
