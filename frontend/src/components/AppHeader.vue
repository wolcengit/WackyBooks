<script setup>
import { android, client, send } from '../platform/index.js';
import { ref, watch } from 'vue';
import { onClickOutside, onKeyStroke } from '@vueuse/core';
import { LayoutGrid, List, ArrowLeft, ChevronDown, Download, House, Info, LogOut, Menu, Search, UserRound, Settings, Users, LibraryBig, Sparkles, X } from '@lucide/vue';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { useAppContext } from '../context.js';
import { bookURL } from '../format.js';
import ThemeButton from './ThemeButton.vue';
import Brand from './Brand.vue';
import LibrarySidebar from './LibrarySidebar.vue';

const {
  listMode,
  session: { identity, admin, query, logout, sync },
  routing: { standalone, parts, page, book, adminPage, account, adminNavigation, back, go },
  searchState: { search },
} = useAppContext();
const adminIcons = { 'admin-libraries': LibraryBig, 'admin-users': Users, 'admin-ai': Sparkles, admin: Settings };
const drawer = ref(null);
const searchForm = ref(null);
function closeMenus() {
  if (account.value) account.value.open = false;
  drawer.value?.close();
}
onClickOutside(account, () => { if (account.value) account.value.open = false; });
onKeyStroke('Escape', closeMenus);
onKeyStroke('/', event => {
  if (!searchForm.value || event.ctrlKey || event.metaKey || event.altKey || event.target.closest('input, textarea, select, [contenteditable], dialog')) return;
  event.preventDefault();
  searchForm.value.querySelector('input').focus();
});
watch(parts, closeMenus);
</script>

<template>
  <header class="top" :class="{ 'reader-header': page === 'read' }">
    <template v-if="standalone">
      <Button variant="outline" size="sm" @click="back"><ArrowLeft />返回</Button>
      <Button variant="ghost" size="sm" as="a" href="#home" aria-label="首页"><House /><span class="max-sm:hidden">首页</span></Button>
      <strong v-if="page==='read'" class="truncate">{{ book?.DisplayName || book?.Title }}</strong>
      <strong v-else-if="page==='device'">{{ client.capabilities ? '下载与同步' : '同步状态' }}</strong>
      <strong v-else-if="page==='about'">关于</strong>
      <strong v-else-if="adminPage || page==='profile'" class="truncate">{{ adminPage || '个人中心' }}</strong>
    </template>
    <template v-else>
      <Button variant="ghost" size="icon" class="drawer-toggle" aria-label="打开导航" @click="drawer.showModal()"><Menu class="size-5" /></Button>
      <Brand />
      <dialog ref="drawer" class="drawer" aria-label="书架导航" @click.self="drawer.close()">
        <div class="flex items-center justify-between p-4 pb-0">
          <Brand @click="drawer.close()" />
          <Button variant="ghost" size="icon" aria-label="关闭导航" @click="drawer.close()"><X class="size-5" /></Button>
        </div>
        <LibrarySidebar @navigate="drawer.close()" />
      </dialog>
    </template>
    <form v-if="!standalone || page==='search'" ref="searchForm" class="search" role="search" @submit.prevent="search">
      <Input type="search" v-model="query" placeholder="搜索书名、作者、主题…" aria-label="搜索所有书籍" maxlength="240" class="h-10 rounded-full border-0 pl-11 pr-12 shadow-none" />
      <Button type="submit" size="icon" variant="ghost" class="absolute left-1 rounded-full" aria-label="搜索"><Search class="size-[18px]" /></Button>
      <kbd aria-hidden="true">/</kbd>
    </form>
    <div class="ml-auto flex shrink-0 items-center gap-2">
      <Button v-if="page==='read' && book" as="a" variant="ghost" :href="bookURL(book,'download')" download aria-label="下载原文件" size="sm"><Download /><span class="max-sm:hidden">下载</span></Button>
      <Button v-if="!standalone || page==='search'" variant="ghost" size="icon-lg" class="rounded-full text-primary"
        :title="listMode ? '切换到卡片视图' : '切换到表格视图'" :aria-label="listMode ? '切换到卡片视图' : '切换到表格视图'"
        @click="listMode = !listMode">
        <LayoutGrid v-if="listMode" class="size-5" /><List v-else class="size-5" />
      </Button>
      <ThemeButton />
      <details v-if="page!=='read'" class="account" ref="account">
        <summary :aria-label="'账户菜单：' + identity?.username">
          <span class="avatar" aria-hidden="true">{{ identity?.username?.slice(0,1).toUpperCase() }}</span>
          <span class="account-name truncate">{{ identity?.username }}</span><ChevronDown :size="15" />
        </summary>
        <div class="menu">
          <Button variant="ghost" @click="go('profile')"><UserRound />个人中心</Button>
          <template v-if="admin">
            <Button variant="ghost" v-for="[route, label] in adminNavigation" :key="route" @click="go(route)"><component :is="adminIcons[route]" />{{ label }}</Button>
          </template>
          <Button v-if="sync.supported()" variant="ghost" @click="go('device')"><Download />{{ client.capabilities ? '下载与同步' : '同步状态' }}</Button>
          <Button variant="ghost" @click="go('about')"><Info />关于</Button>
          <Button v-if="android && sync.supported()" variant="ghost" @click="send('offline')"><Download />离线书架</Button>
          <Button v-if="android" variant="ghost" @click="send('settings')"><Settings />切换服务器</Button>
          <Button variant="ghost" class="text-destructive"  @click="logout"><LogOut />退出登录</Button>
        </div>
      </details>
    </div>
  </header>
</template>
