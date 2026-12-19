<script setup>
import { computed } from 'vue';
import { useAppContext } from '../context.js';
import { clock } from '../composables/useAudio.js';
import { Button } from '@/components/ui/button';
const { session: { sync } } = useAppContext();
const visit = computed(() => sync.conflicts.value[0]);
</script>

<template>
  <aside v-if="visit" class="notice sync-choice" role="alert">
    <span>《{{ visit.title }}》{{ visit.record.Revision < 0 ? "已获取服务器进度" : "在另一台设备上有新进度" }}
      {{ visit.remote.Device }} {{ visit.kind === 'track' ? clock(visit.remote.Position) : visit.remote.Progress != null ? visit.remote.Progress + '%' : '' }}</span>
    <Button size="sm" @click="sync.resolve(visit, false)">{{ visit.closed ? '使用最新进度' : '跳到最新' }}</Button>
    <Button v-if="visit.next && (!visit.next.ContentVersion || visit.next.ContentVersion === visit.remote.ContentVersion)" variant="outline" size="sm"
      @click="sync.resolve(visit, true)">保留当前位置</Button>
  </aside>
</template>
<style scoped>
.sync-choice { z-index: 25; flex-wrap: wrap; justify-content: center; padding: 12px; }
.sync-choice span { overflow-wrap: anywhere; }
</style>
