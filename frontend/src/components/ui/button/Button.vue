<script setup>
import { cn } from "@/lib/utils"
import { Primitive } from "reka-ui"
import { buttonVariants } from "./index.js"

const props = defineProps({
  as: { type: [String, Object], default: 'button' },
  asChild: Boolean,
  variant: String,
  size: String,
  class: [String, Array, Object],
})
</script>

<template>
  <Primitive
    data-slot="button"
    :data-variant="variant"
    :data-size="size"
    :as="as"
    :as-child="asChild"
    :class="cn(buttonVariants({ variant, size }), props.class)"
  >
    <slot />
  </Primitive>
</template>
