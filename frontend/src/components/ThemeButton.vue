<script setup>
import { useColorMode } from '@vueuse/core';
import { Moon, Sun } from '@lucide/vue';
import { Button } from '@/components/ui/button';

const mode = useColorMode({ storageKey: 'wackybooks-color-mode', initialValue: 'light' });
</script>

<template>
  <Button variant="ghost" size="icon-lg" class="rounded-full text-primary" type="button"
    :aria-label="mode === 'dark' ? '切换到浅色模式' : '切换到深色模式'"
    :title="mode === 'dark' ? '切换到浅色模式' : '切换到深色模式'"
    @click="mode = mode === 'dark' ? 'light' : 'dark'">
    <Sun v-if="mode === 'dark'" class="size-5" /><Moon v-else class="size-5" />
  </Button>
</template>
