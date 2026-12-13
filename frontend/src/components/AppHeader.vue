<script setup>
import { useAppContext } from '../context.js';
import { bookURL } from '../format.js';

const {
  session: { signed, identity, admin, query, logout },
  routing: { standalone, page, book, adminPage, account, adminNavigation, back, go },
  searchState: { search },
} = useAppContext();
</script>

<template>
  <header class="top" :class="{ 'reader-header': signed && page==='read' }">
    <template v-if="signed && standalone">
      <button @click="back" class="back">← 返回</button>
      <a class="button back" href="#home">首页</a>
    </template>
    <a v-else class="brand" href="#home"><span class="mark" aria-hidden="true"></span> WackyBooks</a>
    <form v-if="signed && (!standalone || page==='search')" class="search" @submit.prevent="search">
      <span class="search-icon" aria-hidden="true"></span>
      <input type="search" v-model="query" placeholder="书名、作者、主题…" aria-label="搜索所有书籍" maxlength="240">
      <button type="submit">超级搜索</button>
    </form>
    <a v-if="signed && page==='read' && book" class="button download" :href="bookURL(book,'download')" download>下载</a>
    <strong v-if="page==='read'">{{ book?.DisplayName || book?.Title }}</strong>
    <strong v-if="signed && adminPage">{{ adminPage }}</strong>
    <strong v-if="signed && page==='profile'">个人中心</strong>
    <details v-if="signed && page!=='read'" class="account" ref="account">
      <summary :aria-label="'账户菜单：' + identity?.username"><span class="avatar" aria-hidden="true">{{ identity?.username?.slice(0,1).toUpperCase() }}</span><span class="account-name">{{ identity?.username }}</span></summary>
      <div class="menu">
        <button @click="go('profile')">个人中心</button>
        <template v-if="admin">
          <button v-for="[route, label] in adminNavigation" :key="route" @click="go(route)">{{ label }}</button>
        </template>
        <button @click="logout">退出</button>
      </div>
    </details>
  </header>
</template>
