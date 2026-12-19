<script setup>
import { useStorage } from '@vueuse/core';
import { provide, onUnmounted } from 'vue';
import { useSubscriptions } from './platform/subscriptions.js';
import { installHost } from './platform/index.js';
import ProgressConflict from './components/ProgressConflict.vue';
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
import DeviceView from './views/DeviceView.vue';
import AboutView from './views/AboutView.vue';
import BookshelfView from './views/BookshelfView.vue';
import { appContext } from './context.js';
import { useSession } from './composables/useSession.js';
import { useNavigation } from './composables/useNavigation.js';
import { useSearch } from './composables/useSearch.js';
import { useShelves } from './composables/useShelves.js';
import { useDialogs } from './composables/useDialogs.js';
import { useTags } from './composables/useTags.js';
import { useFavorites } from './composables/useFavorites.js';
import { useTrackCollections } from './composables/useTrackCollections.js';
import { useLibraryManager } from './composables/useLibraryManager.js';
import { useUsers } from './composables/useUsers.js';
import { useAdmin } from './composables/useAdmin.js';
import { useReader } from './composables/useReader.js';
import { useAudio } from './composables/useAudio.js';
import AudioView from './views/AudioView.vue';
import MediaView from './views/MediaView.vue';
import AudioPlayer from './components/AudioPlayer.vue';

const session = useSession();
const routing = useNavigation(session);
const searchState = useSearch(session, routing);
const shelves = useShelves(session, routing, searchState);
const dialogs = useDialogs(session);
const tracks = useTrackCollections(session);

const tags = useTags(session, routing, dialogs, tracks);
const libraryManager = useLibraryManager(session, dialogs);
const userManager = useUsers(session, routing, dialogs);
const system = useAdmin(session, routing);
const audio = useAudio(session);
const reader = useReader(session, routing, audio);
const subscriptions=useSubscriptions(session,audio);
const favorites = useFavorites(session,routing,searchState,dialogs,tracks,subscriptions);

installHost(session, routing, audio);
function refreshShelf() {
  if (!document.hidden && session.signed.value && ['home','video'].includes(routing.page.value))
    session.loadCatalog().catch(e => { session.notice.value = e.message; });
}
document.addEventListener('visibilitychange', refreshShelf);
onUnmounted(() => document.removeEventListener('visibilitychange', refreshShelf));
const listMode = useStorage('wackybooks-list-mode', false);
provide(appContext, {
  listMode, subscriptions,
  session, routing, searchState, shelves, dialogs, favorites, tags, libraryManager,
  userManager, system, reader, audio, tracks,
});

const { signed, admin, notice } = session;
const { page, standalone, parts } = routing;
</script>

<template>
  <AppHeader v-if="signed" />
  <p v-if="notice" class="notice" role="status">
    {{ notice }} <button @click="notice = ''" aria-label="关闭通知">×</button>
  </p>

  <SignInView v-if="!signed" />
  <div v-else class="layout" :class="{ wide: standalone, 'has-audio': audio.current.value, 'list-mode': listMode }">
    <LibrarySidebar v-if="!standalone" />
    <ReaderView v-if="page === 'read'" />
    <MediaView v-else-if="page === 'video' || page === 'images'" />
    <AudioView v-else-if="page === 'music'" :key="parts.join('/')" />
    <LibraryAdminView v-else-if="page === 'admin-libraries' && admin" />
    <AIAdminView v-else-if="page === 'admin-ai' && admin" />
    <UserAdminView v-else-if="page === 'admin-users' && admin" />
    <SystemAdminView v-else-if="page === 'admin' && admin" />
    <ProfileView v-else-if="page === 'profile'" />
    <DeviceView v-else-if="page === 'device'" />
    <AboutView v-else-if="page === 'about'" />
    <BookshelfView v-else />
  </div>
  <AudioPlayer v-if="signed" />
  <ProgressConflict v-if="signed" />
  <AppDialogs />
</template>
