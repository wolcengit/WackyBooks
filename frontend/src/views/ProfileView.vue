<script setup>
import { useAppContext } from '../context.js';
import OpdsKeys from '../components/OpdsKeys.vue';

const {
  session: { identity, admin, currentPassword, newPassword, changePassword, busy },
} = useAppContext();
</script>

<template>
  <main class="content">
    <h1>个人中心</h1>
    <dl class="profile"><dt>账户</dt><dd>{{ identity?.username }}</dd><dt>角色</dt><dd>{{ admin ? '管理员' : '普通用户' }}</dd><dt>来源</dt><dd>{{ identity?.source==='ldap' ? 'LDAP' : identity?.source==='oidc' ? 'OIDC' : '本地账户' }}</dd></dl>
    <p v-if="identity?.source==='ldap'">请在 LDAP 目录中管理账户密码。</p>
    <p v-if="identity?.source==='oidc'">请在单点登录服务中管理账户密码。</p>
    <form v-else-if="identity?.source!=='ldap' && identity?.source!=='oidc'" class="form" @submit.prevent="changePassword">
      <h2>修改密码</h2>
      <label>当前密码<input v-model="currentPassword" type="password" required autocomplete="current-password"></label>
      <label>新密码<input v-model="newPassword" type="password" required minlength="8" autocomplete="new-password"></label>
      <button class="primary" :disabled="busy">保存密码</button>
    </form>
    <OpdsKeys :key="identity?.source + ':' + identity?.username" />
  </main>
</template>
