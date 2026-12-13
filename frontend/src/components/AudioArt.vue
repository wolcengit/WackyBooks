<script setup>
import { Disc3 } from '@lucide/vue';
defineProps({ id: [Number, Boolean] });
</script>
<template>
  <span class="audio-art"><Disc3 aria-hidden="true" /><img v-if="id" :key="id" :src="'/api/audio/cover?id='+id" alt="" loading="lazy" @error="$event.target.hidden=true"></span>
</template>
<style scoped>
.audio-art { display:grid; place-items:center; position:relative; width:100%; aspect-ratio:1; background:#e1ebe5; color:#426b5a; border-radius:6px; overflow:hidden; }
.audio-art svg { width:55%; height:55%; stroke-width:1.25; }
.audio-art img { position:absolute; inset:0; width:100%; height:100%; object-fit:cover; }
</style>
