<script setup lang="ts">
import { computed } from 'vue';
import {
  progressFraction,
  progressHeadline,
  queueLine,
  retryNote,
  stepLabel,
  type SubmissionProgress
} from '../../lib/progress';

const props = defineProps<{
  progress: SubmissionProgress;
}>();

const fraction = computed(() => progressFraction(props.progress));
const MARKS = { done: '✓', running: '●', pending: '○' } as const;
</script>

<template>
  <div class="submission-progress" data-testid="submission-progress" aria-live="polite">
    <p v-if="progressHeadline(progress)" class="submission-progress__head">{{ progressHeadline(progress) }}</p>
    <p v-if="retryNote(progress)" class="submission-progress__line muted">{{ retryNote(progress) }}</p>
    <p v-if="queueLine(progress)" class="submission-progress__line">{{ queueLine(progress) }}</p>
    <ol v-if="progress.state === 'running' && progress.steps?.length" class="submission-progress__steps">
      <li
        v-for="step in progress.steps"
        :key="step.id"
        :class="`submission-progress__step--${step.state}`"
        data-testid="progress-step"
      >
        <span class="submission-progress__mark" aria-hidden="true">{{ MARKS[step.state] }}</span>
        {{ stepLabel(step, progress) }}
      </li>
    </ol>
    <div
      v-if="fraction !== null"
      class="submission-progress__bar"
      role="progressbar"
      :aria-valuenow="Math.round(fraction * 100)"
      aria-valuemin="0"
      aria-valuemax="100"
    >
      <span :style="{ width: `${(fraction * 100).toFixed(1)}%` }" />
    </div>
  </div>
</template>

<style scoped>
.submission-progress {
  display: grid;
  gap: 6px;
  padding: 0 14px 14px;
  font-size: 13.5px;
}

.submission-progress__head {
  margin: 0;
  font-weight: 600;
}

.submission-progress__line {
  margin: 0;
}

.submission-progress__steps {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 18px;
  margin: 2px 0 0;
  padding: 0;
  list-style: none;
}

.submission-progress__mark {
  display: inline-block;
  width: 1.1em;
}

.submission-progress__step--done {
  color: var(--text-2);
}

.submission-progress__step--done .submission-progress__mark {
  color: var(--success);
}

.submission-progress__step--running {
  color: var(--text);
  font-weight: 600;
}

.submission-progress__step--running .submission-progress__mark {
  color: var(--accent);
}

.submission-progress__step--pending {
  color: var(--text-3);
}

.submission-progress__bar {
  height: 4px;
  margin-top: 4px;
  overflow: hidden;
  border-radius: 2px;
  background: var(--border);
}

.submission-progress__bar span {
  display: block;
  height: 100%;
  background: var(--accent);
  transition: width 600ms var(--ease-out);
}
</style>
