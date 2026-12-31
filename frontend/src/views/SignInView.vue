<script setup>
import { android, send } from '../platform/index.js';
import { ref } from 'vue';
import { ArrowRight, BookOpen, Eye, EyeOff, LoaderCircle, LockKeyhole, UserRound } from '@lucide/vue';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import Brand from '../components/Brand.vue';
import Landscape from '../components/Landscape.vue';
import ThemeButton from '../components/ThemeButton.vue';
import { useAppContext } from '../context.js';

const {
  session: { ready, setup, login, username, rememberUsername, password, ldapEnabled, oidcEnabled, busy },
} = useAppContext();
const showPassword = ref(false);
</script>

<template>
  <main class="signin">
    <div class="scenery"><Landscape /></div>
    <header class="flex items-center justify-between">
      <Brand /><ThemeButton />
    </header>
    <form v-if="ready" class="login-panel" @submit.prevent="login">
      <div class="ornament flex items-center justify-center gap-4" aria-hidden="true"><BookOpen :size="32" :stroke-width="1.55" /></div>
      <h1>{{ setup ? '设置管理员密码' : '登录书库' }}</h1>
      <p class="intro">{{ setup ? '首次使用，请为管理员设置登录密码' : '欢迎回来，继续上次的阅读' }}</p>
      <label for="username">账户</label>
      <div class="field">
        <UserRound aria-hidden="true" />
        <Input id="username" v-model="username" :readonly="setup" required autocomplete="username" placeholder="请输入账户" class="h-12 rounded-lg pl-11 text-base" />
      </div>
      <p v-if="!setup && ldapEnabled" class="admin-hint">支持本地账号和 LDAP 登录，同名时使用本地账号。</p>
      <label for="password">密码</label>
      <div class="field">
        <LockKeyhole aria-hidden="true" />
        <Input id="password" v-model="password" :type="showPassword ? 'text' : 'password'" required :minlength="setup ? 8 : null"
          :placeholder="setup ? '请设置至少 8 位密码' : '请输入密码'" :autocomplete="setup ? 'new-password' : 'current-password'" class="h-12 rounded-lg px-11 text-base" />
        <Button class="absolute right-1 text-muted-foreground" type="button" variant="ghost" size="icon-lg" :aria-label="showPassword ? '隐藏密码' : '显示密码'" @click="showPassword = !showPassword">
          <component :is="showPassword ? EyeOff : Eye" class="size-[18px]" />
        </Button>
      </div>
      <label v-if="!setup" class="remember-username">
        <input v-model="rememberUsername" type="checkbox" class="size-4 cursor-pointer" :disabled="busy">
        保存用户名
      </label>
      <Button type="submit" class="h-12 w-full gap-3 rounded-lg text-base font-semibold shadow-sm" :class="setup ? 'mt-8' : 'mt-4'" :aria-busy="busy" :disabled="busy">
        <LoaderCircle v-if="busy" class="animate-spin" />
        {{ busy ? '正在登录…' : setup ? '设置并登录' : '登录' }}<ArrowRight v-if="!busy" class="size-[18px]" />
      </Button>
      <Button v-if="!setup && oidcEnabled" as="a" class="mt-3 h-12 w-full" variant="outline" href="/api/oidc/login">使用单点登录</Button>
      <Button v-if="android" type="button" class="mt-2 w-full" variant="ghost" @click="send('settings')">切换服务器</Button>
    </form>
    <LoaderCircle v-else class="animate-spin justify-self-center text-primary" aria-label="正在连接书库" />
    <footer aria-hidden="true">春江潮水连海平<span></span>海上明月共潮生</footer>
  </main>
</template>

<style scoped>
.signin {
  display: grid;
  grid-template-rows: auto 1fr auto;
  align-items: center;
  min-height: 100dvh;
  position: relative;
  isolation: isolate;
  padding: clamp(20px, 3vw, 44px) clamp(20px, 4.4vw, 80px) 28px;
  background: #142f48;
}
.scenery, .scenery::after { position: absolute; inset: 0; overflow: hidden; z-index: -1; }
.scenery::after { content: ''; z-index: 0; background: url('../assets/paper.svg'); mix-blend-mode: multiply; }
.signin header :deep(.brand) { color: #fffae9; }
.signin header :deep(.brand img) { filter: brightness(0) invert(1); }
.signin header button { color: #fff9e8; border: 1px solid #fff9e858; background-color: #112d4980; }
.login-panel {
  justify-self: center;
  margin: 32px auto;
  width: min(100%, 428px);
  min-width: 0;
  padding: 41px 44px 46px;
  border-radius: 22px;
  border: 1px solid #fffefa;
  background: #fffefafc;
  box-shadow: 0 22px 65px #243d331a, 0 3px 9px #1d392d0a;
}
.ornament { color: var(--accent); }
.ornament::before, .ornament::after { content: ''; width: 44px; height: 1px; background: linear-gradient(90deg, transparent, #9aaa95); }
.ornament::after { transform: rotate(180deg); }
h1 { text-align: center; font: bold 30px/1.4 var(--serif); color: var(--accent-dark); letter-spacing: .07em; margin: 15px 0 7px; }
.intro { text-align: center; color: var(--muted); font-size: 14px; margin-bottom: 29px; }
label { font-size: 14px; display: block; margin-bottom: 8px; font-weight: 550; }
label[for=password] { margin-top: 20px; }
.remember-username { display: flex; align-items: center; gap: 8px; width: fit-content; margin: 12px 0 0; min-height: 28px; cursor: pointer; }
.field { position: relative; display: flex; align-items: center; color: var(--muted); }
.field > svg { position: absolute; pointer-events: none; left: 15px; width: 18px; stroke-width: 1.7; }
.field input { color: var(--ink); background: var(--panel); border-color: var(--input-line); font-size: 15px; }
.field input:read-only { background: var(--paper); color: var(--muted); }
footer { text-align: center; font: 500 14px/2 var(--serif); color: #fff9e8; letter-spacing: .22em; text-shadow: 0 1px 5px #0b233c; }
footer span { display: inline-block; width: 4px; height: 4px; border-radius: 50%; margin: 0 13px 3px 9px; background: #edb0ab; }
:global(.dark .signin) { background: var(--paper); }
:global(.dark .login-panel) { border-color: var(--line); background: var(--panel); }
@media (max-width: 740px) {
  .signin { padding-bottom: 17px; min-height: max(100dvh, 660px); }
  .scenery::after { background: linear-gradient(transparent 90%, #0d223de6), url('../assets/paper.svg'); }
  .login-panel { padding: 32px clamp(22px, 6.8vw, 38px) 36px; }
  .field input { font-size: 16px; }
  h1 { font-size: 26px; }
  footer { font-size: clamp(10px, 3.1vw, 12px); letter-spacing: .15em; }
}
@media (max-height: 700px) {
  .signin { padding-block: 14px; }
  .login-panel { margin: 16px auto; padding-block: 24px; }
  .intro { margin-bottom: 17px; }
}
</style>
