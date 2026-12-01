<script setup lang="ts">
import { computed } from 'vue';
import { RouterLink } from 'vue-router';
import StatusBadge from '../chrome/StatusBadge.vue';
import type { PublicLab } from '../board/types';
import { formatDate, formatDateTime, formatRemaining, getLabMetrics, getLabPhase, getLabSchedule, getLabSubmit } from '../../lib/labs';

const props = defineProps<{
  lab: PublicLab;
}>();

const schedule = computed(() => getLabSchedule(props.lab.manifest));
const phase = computed(() => getLabPhase(schedule.value));
const metrics = computed(() => getLabMetrics(props.lab.manifest).map((metric) => metric.name).join(' / '));
const files = computed(() => getLabSubmit(props.lab.manifest).files.join(', '));
const isTrackBased = computed(() => Boolean(props.lab.manifest?.Board?.Pick));

const when = computed(() => {
  const { open, close } = schedule.value;
  switch (phase.value) {
    case 'upcoming':
      return { main: `${formatDate(open)} 开放`, sub: `${formatDate(close)} 截止` };
    case 'closed':
      return { main: `${formatDate(close)} 已截止`, sub: '' };
    default:
      return { main: `${formatDateTime(close)} 截止`, sub: formatRemaining(close - Date.now()) };
  }
});
</script>

<template>
  <RouterLink class="lab-row" :to="`/labs/${encodeURIComponent(lab.id)}/board`" :aria-label="`打开 ${lab.name}`">
    <div class="lab-row__main">
      <div class="lab-row__name">{{ lab.name }}</div>
      <div class="lab-row__sub">
        <span class="mono">{{ lab.id }}</span>
        <span v-if="metrics">{{ metrics }}</span>
        <span v-if="isTrackBased">赛道制</span>
        <span v-if="files">提交 <span class="mono">{{ files }}</span></span>
      </div>
    </div>
    <div class="lab-row__when">
      <div>{{ when.main }}</div>
      <div v-if="when.sub" class="muted">{{ when.sub }}</div>
    </div>
    <div class="lab-row__status"><StatusBadge :phase="phase" /></div>
    <svg class="lab-row__chevron" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" aria-hidden="true"><path d="M6 3l5 5-5 5" /></svg>
  </RouterLink>
</template>

<style scoped>
.lab-row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 220px 80px 16px;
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

.lab-row__sub {
  display: flex;
  flex-wrap: wrap;
  column-gap: 6px;
  margin-top: 2px;
  color: var(--text-3);
  font-size: 13px;
}

.lab-row__sub > * + *::before {
  content: '·';
  margin-right: 6px;
}

.lab-row__when {
  font-size: 13px;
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
