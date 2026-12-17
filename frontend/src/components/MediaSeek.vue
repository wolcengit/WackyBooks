<script setup>
import { ref, watch } from 'vue';

const props = defineProps({ position: Number, duration: Number });
const emit = defineEmits(['seek']);
// Keep time updates from moving the thumb between input and change.
const draft = ref(null);
watch(() => props.duration, () => { draft.value = null; });
function commit(event) {
  const seconds = event.target.valueAsNumber;
  draft.value = null;
  emit('seek', seconds);
}
</script>

<template>
  <input type="range" min="0" :max="duration" :value="draft ?? position"
    @input="draft = $event.target.valueAsNumber" @change="commit"
    @pointercancel="draft = null" @blur="draft = null">
</template>
