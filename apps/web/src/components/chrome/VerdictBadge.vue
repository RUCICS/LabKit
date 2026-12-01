<script setup lang="ts">
import { computed } from 'vue';

const props = defineProps<{
  /** A submission verdict, or its status while no verdict exists yet. */
  value: string;
}>();

const VERDICTS: Record<string, { label: string; tone: string; live?: boolean }> = {
  scored: { label: '已出分', tone: 'success' },
  // Only a status, no verdict: it may have failed, so stay neutral.
  done: { label: '已完成', tone: 'muted' },
  build_failed: { label: '编译失败', tone: 'danger' },
  rejected: { label: '未通过', tone: 'warning' },
  error: { label: '评测出错', tone: 'danger' },
  timeout: { label: '评测超时', tone: 'danger' },
  running: { label: '评测中', tone: 'accent', live: true },
  queued: { label: '排队中', tone: 'muted', live: true }
};

const verdict = computed(() => VERDICTS[props.value] ?? { label: props.value, tone: 'muted' });
</script>

<template>
  <span
    class="pill"
    :class="[`pill--${verdict.tone}`, { 'pill--live': verdict.live }]"
    :data-verdict="value"
  >
    <span class="pill__dot" aria-hidden="true" />
    {{ verdict.label }}
  </span>
</template>
