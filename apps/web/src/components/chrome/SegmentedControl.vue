<script setup lang="ts" generic="T extends string">
import { ref, toRef } from 'vue';
import { useSlidingIndicator } from '../../composables/useSlidingIndicator';

const props = defineProps<{
  options: Array<{ value: T; label: string }>;
  modelValue: T;
  label: string;
}>();

const emit = defineEmits<{
  'update:modelValue': [value: T];
}>();

const root = ref<HTMLElement | null>(null);
const { style, ready } = useSlidingIndicator(root, '[aria-selected="true"]', toRef(props, 'modelValue'));
</script>

<template>
  <div ref="root" class="segmented" role="tablist" :aria-label="label">
    <span class="segmented__thumb" :class="{ 'is-ready': ready }" :style="style" aria-hidden="true" />
    <button
      v-for="option in options"
      :key="option.value"
      type="button"
      role="tab"
      class="segmented__item"
      :aria-selected="option.value === modelValue"
      @click="option.value !== modelValue && emit('update:modelValue', option.value)"
    >
      {{ option.label }}
    </button>
  </div>
</template>
