<script setup>
import { ArrowUpRight, BookOpenText, CodeXml, MessagesSquare, Scale } from '@lucide/vue';
import Landscape from '../components/Landscape.vue';
import { useAppContext } from '../context.js';

const { session: { identity } } = useAppContext();
const repository = 'https://github.com/wolcengit/WackyBooks';
const resources = [
  [BookOpenText, '使用文档', '#文档'],
  [CodeXml, '项目源码', ''],
  [MessagesSquare, '问题反馈', '/issues'],
  [Scale, 'MIT 许可证', '/blob/main/LICENSE'],
];
</script>

<template>
  <main class="content about">
    <article>
      <div class="scenery"><Landscape banner /></div>
      <header>
        <img src="../assets/mark.svg" alt="" width="44" height="40">
        <h1>WackyBooks</h1>
        <span class="version">版本 {{ identity.version }}</span>
      </header>
      <p>WackyBooks 是一款自托管的媒体库。你可以在浏览器中阅读电子书、听音乐、看视频，也可以浏览存放在服务器或 NAS 上的照片。</p>
      <nav aria-label="项目资源">
        <a v-for="[icon, label, path] in resources" :key="label" :href="repository + path" target="_blank" rel="noopener noreferrer">
          <component :is="icon" :size="19" />{{ label }}<ArrowUpRight :size="17" class="ml-auto text-muted-foreground" />
        </a>
      </nav>
    </article>
    <footer>© 2026 wolcengit</footer>
  </main>
</template>

<style scoped>
.about { max-width: 720px; margin-inline: auto; }
article {
  --inset: clamp(18px, 4vw, 32px);
  overflow: hidden;
  border: 1px solid var(--line);
  border-radius: 18px;
  background: var(--panel);
  box-shadow: var(--shadow);
}
.scenery { height: clamp(120px, 25vw, 180px); background: #112d49; }
header { display: flex; flex-wrap: wrap; align-items: center; gap: 12px; margin: 24px var(--inset) 12px; }
h1 { color: var(--accent-dark); letter-spacing: -.03em; }
:global(.dark .about img) { filter: brightness(1.9) saturate(.6); }
.version { padding: 3px 10px; border-radius: 6px; background: var(--active); color: var(--accent-dark); font-size: 13px; font-variant-numeric: tabular-nums; }
p { margin: 0 var(--inset) 22px; font-size: 15px; line-height: 1.85; }
nav { border-top: 1px solid var(--line); padding: 8px 0; }
nav a { display: flex; align-items: center; gap: 12px; padding: 14px var(--inset); font-size: 15px; outline-offset: -3px; }
nav a:hover { background: var(--paper); color: var(--accent-dark); }
nav a svg:first-child { color: var(--accent); }
footer { margin-top: 20px; color: var(--muted); text-align: center; font-size: 13px; }
</style>
