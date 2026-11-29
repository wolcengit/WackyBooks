<script setup>
import { useAppContext } from '../context.js';

const {
  session: { ready, setup, login, username, password, ldapEnabled, oidcEnabled, busy },
} = useAppContext();
</script>

<template>
  <main class="signin">
    <form v-if="ready" @submit.prevent="login">
      <span class="mark" aria-hidden="true"></span>
      <h1>{{ setup ? '设置管理员密码' : '登录书库' }}</h1>
      <label>账户<input v-model="username" :readonly="setup" required autocomplete="username"></label>
      <p v-if="!setup && ldapEnabled" class="admin-hint">用户名含 <code>@</code> 时使用 LDAP 登录，本地账户名不含 <code>@</code>。</p>
      <label>密码<input v-model="password" type="password" required :minlength="setup ? 8 : null" :autocomplete="setup ? 'new-password' : 'current-password'"></label>
      <button class="primary login-submit" :aria-busy="busy" :disabled="busy"><span v-if="busy" class="loading-spinner" aria-hidden="true"></span>{{ busy ? '正在登录…' : setup ? '设置并登录' : '登录' }}</button>
      <a v-if="!setup && oidcEnabled" class="button oidc-login" href="/api/oidc/login">使用单点登录</a>
    </form>
  </main>
</template>
