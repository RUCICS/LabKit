<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue';

const props = withDefaults(
  defineProps<{
    value: number;
    decimals?: number;
    duration?: number;
    /** Where the first animation starts; omit to show the value without one. */
    from?: number;
  }>(),
  { decimals: 0, duration: 450, from: undefined }
);

const shown = ref(props.from ?? props.value);
let frame = 0;

function animate(from: number, to: number) {
  cancelAnimationFrame(frame);
  const reduce = typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)').matches;
  if (reduce || typeof requestAnimationFrame !== 'function') {
    shown.value = to;
    return;
  }
  const start = performance.now();
  const step = (now: number) => {
    const t = Math.min(1, (now - start) / props.duration);
    const eased = 1 - Math.pow(1 - t, 3);
    shown.value = from + (to - from) * eased;
    if (t < 1) frame = requestAnimationFrame(step);
  };
  frame = requestAnimationFrame(step);
}

watch(
  () => props.value,
  (to, from) => animate(from ?? 0, to)
);

onMounted(() => {
  if (props.from !== undefined && props.from !== props.value) animate(props.from, props.value);
});

onBeforeUnmount(() => cancelAnimationFrame(frame));
</script>

<template>
  <span>{{ shown.toFixed(decimals) }}</span>
</template>
