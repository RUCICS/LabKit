<script setup lang="ts">
import { computed } from 'vue';
import { RouterLink } from 'vue-router';
import StatusBadge from './StatusBadge.vue';
import SlidingTabs from './SlidingTabs.vue';
import type { LeaderboardLabDetail } from '../board/types';
import { describeSchedule, getLabPhase, getLabSchedule } from '../../lib/labs';

const props = defineProps<{
  labId: string;
  /** Null until the lab detail has loaded, or when it could not be loaded. */
  lab: LeaderboardLabDetail | null;
}>();

const schedule = computed(() => getLabSchedule(props.lab?.manifest));
const phase = computed(() => getLabPhase(schedule.value));
const title = computed(() => props.lab?.name?.trim() || props.labId);
const scheduleLine = computed(() => (props.lab ? describeSchedule(schedule.value) : ''));
const base = computed(() => `/labs/${encodeURIComponent(props.labId)}`);
const tabs = computed(() => [
  { to: `${base.value}/board`, label: '排行榜' },
  { to: `${base.value}/history`, label: '提交记录' },
  { to: `${base.value}/grade`, label: '成绩' }
]);
</script>

<template>
  <header class="lab-header" data-testid="lab-header">
    <nav class="lab-header__crumbs" aria-label="面包屑">
      <RouterLink to="/" class="lab-header__crumb">实验</RouterLink>
      <span aria-hidden="true">/</span>
      <span class="mono">{{ labId }}</span>
    </nav>

    <div class="lab-header__row">
      <h1 class="lab-header__title">{{ title }}</h1>
      <Transition name="fade">
        <StatusBadge v-if="lab" :phase="phase" />
      </Transition>
    </div>

    <RouterLink
      v-if="lab && phase === 'open'"
      :to="`${base}/submit`"
      class="button button--primary lab-header__submit"
      data-testid="submit-link"
    >
      提交新版本
    </RouterLink>

    <p class="lab-header__meta">{{ scheduleLine }}&nbsp;</p>

    <SlidingTabs :tabs="tabs" label="实验导航" />
  </header>
</template>

<style scoped>
.lab-header {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  column-gap: 16px;
  row-gap: 6px;
}

.lab-header__crumbs,
.lab-header__meta,
.lab-header > :deep(.tabs) {
  grid-column: 1 / -1;
}

.lab-header__crumbs {
  display: flex;
  align-items: center;
  gap: 6px;
  color: var(--text-3);
  font-size: 13px;
}

.lab-header__crumb {
  transition: color 120ms ease;
}

.lab-header__crumb:hover {
  color: var(--text);
}

.lab-header__row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 12px;
  min-height: 34px;
}

.lab-header__title {
  font-size: 24px;
  font-weight: 650;
  line-height: 1.3;
  letter-spacing: -0.015em;
}

.lab-header__submit {
  grid-column: 2;
  grid-row: 2;
  align-self: center;
}

.lab-header__meta {
  margin-bottom: 14px;
  color: var(--text-2);
  font-size: 13.5px;
}

@media (max-width: 720px) {
  .lab-header {
    grid-template-columns: minmax(0, 1fr);
  }

  .lab-header__title {
    font-size: 20px;
  }

  .lab-header__meta {
    margin-bottom: 4px;
  }

  .lab-header__submit {
    order: 1;
    grid-column: 1;
    grid-row: auto;
    height: 40px;
    margin: 6px 0 10px;
  }

  .lab-header > :deep(.tabs) {
    order: 2;
  }
}
</style>
