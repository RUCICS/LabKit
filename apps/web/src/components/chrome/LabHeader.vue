<script setup lang="ts">
import { computed } from 'vue';
import { RouterLink } from 'vue-router';
import ProblemSwitcher from './ProblemSwitcher.vue';
import StatusBadge from './StatusBadge.vue';
import SlidingTabs from './SlidingTabs.vue';
import {
  acceptsSubmissions,
  describeSchedule,
  formatDate,
  formatDateTime,
  labPath,
  labSpan,
  problemPath,
  problemWindow,
  type Lab
} from '../../lib/labs';

/**
 * Header of the lab pages, or of one problem's pages when `problemId` is
 * set: breadcrumb, title and status, schedule line, tabs.
 */
const props = defineProps<{
  labId: string;
  /** Null until the lab detail has loaded, or when it could not be loaded. */
  lab: Lab | null;
  problemId?: string;
}>();

const problem = computed(() =>
  props.problemId === undefined ? null : props.lab?.problems.find((entry) => entry.id === props.problemId) ?? null
);
const labTitle = computed(() => props.lab?.name?.trim() || props.labId);
const phase = computed(() => (props.problemId === undefined ? props.lab?.phase : problem.value?.phase) ?? null);
const scheduleLine = computed(() => {
  const lab = props.lab;
  if (!lab) return '';
  if (props.problemId === undefined) {
    const span = labSpan(lab);
    const count = `${lab.problems.length} 道题`;
    if (lab.phase === 'late') return `${describeSchedule('late', span)} · ${count}`;
    if (lab.phase === 'closed') return `${formatDate(span.close)} 已截止 · ${count}`;
    return `${formatDate(span.open)} 开放 · ${formatDateTime(span.close)} 截止 · ${count}`;
  }
  if (!problem.value) return '';
  return `${describeSchedule(problem.value.phase, problemWindow(problem.value))} · 每日 ${problem.value.quota.daily} 次`;
});
const tabs = computed(() => {
  if (props.problemId === undefined) {
    const base = labPath(props.labId);
    return [
      { to: base, label: '概览' },
      { to: `${base}/grade`, label: '成绩' }
    ];
  }
  const base = problemPath(props.labId, props.problemId);
  return [
    { to: base, label: '题目说明' },
    { to: `${base}/board`, label: '排行榜' },
    { to: `${base}/history`, label: '提交记录' }
  ];
});
</script>

<template>
  <header class="lab-header" data-testid="lab-header">
    <nav class="lab-header__crumbs" aria-label="面包屑">
      <RouterLink to="/" class="lab-header__crumb">实验</RouterLink>
      <span aria-hidden="true">/</span>
      <template v-if="problemId === undefined">
        <span>{{ labTitle }}</span>
      </template>
      <template v-else>
        <RouterLink :to="labPath(labId)" class="lab-header__crumb">{{ labTitle }}</RouterLink>
        <span aria-hidden="true">/</span>
        <ProblemSwitcher v-if="lab && problem" :lab="lab" :problem-id="problemId" />
        <span v-else class="mono">{{ problemId }}</span>
      </template>
    </nav>

    <div class="lab-header__row">
      <h1 class="lab-header__title">
        <template v-if="problemId === undefined">{{ labTitle }}</template>
        <template v-else-if="lab && problem">
          <span class="lab-header__pid mono">{{ problem.id }}</span>{{ problem.name }}
        </template>
        <template v-else>{{ problemId }}</template>
      </h1>
      <Transition name="fade">
        <StatusBadge v-if="phase" :phase="phase" />
      </Transition>
    </div>

    <RouterLink
      v-if="problemId !== undefined && problem && acceptsSubmissions(problem)"
      :to="`${problemPath(labId, problemId)}/submit`"
      class="button button--primary lab-header__submit"
      data-testid="submit-link"
    >
      {{ problem.phase === 'late' ? '补交' : '提交新版本' }}
    </RouterLink>

    <p class="lab-header__meta">{{ scheduleLine }}&nbsp;</p>

    <SlidingTabs :tabs="tabs" :label="problemId === undefined ? '实验导航' : '题目导航'" />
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

.lab-header__pid {
  margin-right: 10px;
  color: var(--text-3);
  font-weight: 500;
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
