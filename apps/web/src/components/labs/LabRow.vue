<script setup lang="ts">
import { computed } from 'vue';
import { RouterLink } from 'vue-router';
import StatusBadge from '../chrome/StatusBadge.vue';
import { formatDate, formatDateTime, formatRemaining, labPath, lateEnd, labSpan, problemWindow, type Lab } from '../../lib/labs';

const props = defineProps<{
  lab: Lab;
}>();

const when = computed(() => {
  const span = labSpan(props.lab);
  switch (props.lab.phase) {
    case 'upcoming':
      return { main: `${formatDate(span.open)} 开放`, sub: `${formatDate(span.close)} 截止` };
    case 'closed':
      return { main: `${formatDate(span.close)} 已截止`, sub: '' };
    case 'late':
      return { main: `${formatDate(span.close)} 已截止`, sub: `补交至 ${formatDateTime(lateEnd(span))}` };
    default: {
      // The next deadline that matters is the earliest among open problems.
      const next = props.lab.problems
        .filter((problem) => problem.phase === 'open')
        .map((problem) => ({ problem, close: problemWindow(problem).close }))
        .sort((a, b) => a.close - b.close)[0];
      const label = props.lab.problems.length > 1 ? `${next.problem.id} · ` : '';
      return { main: `最近截止 ${formatDateTime(next.close)}`, sub: `${label}${formatRemaining(next.close - Date.now())}` };
    }
  }
});
</script>

<template>
  <RouterLink class="lab-row" :to="labPath(lab.id)" :aria-label="`打开 ${lab.name}`">
    <div class="lab-row__main">
      <div class="lab-row__name">{{ lab.name }}</div>
      <div class="lab-row__problems">
        <span v-for="problem in lab.problems" :key="problem.id">
          <b class="mono">{{ problem.id }}</b>{{ problem.name }}
        </span>
      </div>
    </div>
    <div class="lab-row__when">
      <div class="lab-row__when-main">{{ when.main }}</div>
      <div v-if="when.sub" class="muted">{{ when.sub }}</div>
    </div>
    <div class="lab-row__status"><StatusBadge :phase="lab.phase" /></div>
    <svg class="lab-row__chevron" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" aria-hidden="true"><path d="M6 3l5 5-5 5" /></svg>
  </RouterLink>
</template>

<style scoped>
.lab-row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 240px 88px 16px;
  align-items: center;
  gap: 24px;
  margin: 0 -10px;
  padding: 18px 10px;
  border-radius: var(--radius-lg);
  transition: background-color 120ms ease;
}

.lab-row:hover {
  background: var(--bg-subtle);
}

.lab-row__name {
  font-size: 15px;
  font-weight: 600;
}

.lab-row__problems {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 16px;
  margin-top: 4px;
  color: var(--text-2);
  font-size: 13px;
}

.lab-row__problems b {
  margin-right: 4px;
  color: var(--text-3);
  font-size: 12px;
  font-weight: 600;
}

.lab-row__when {
  color: var(--text-2);
  font-size: 13px;
}

.lab-row__when-main {
  color: var(--text);
  font-weight: 500;
}

.lab-row__chevron {
  color: var(--text-3);
  transition: transform 160ms var(--ease-out), color 160ms ease;
}

.lab-row:hover .lab-row__chevron {
  color: var(--text);
  transform: translateX(2px);
}

@media (max-width: 720px) {
  .lab-row {
    grid-template-columns: minmax(0, 1fr) auto;
    row-gap: 6px;
  }

  .lab-row__when {
    grid-row: 2;
  }

  .lab-row__chevron {
    display: none;
  }
}
</style>
