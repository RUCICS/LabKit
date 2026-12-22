<script setup lang="ts">
import { computed } from 'vue';
import { formatDate, formatDateTime, problemWindow, rankingMetric, type Lab, type LabMetric, type Problem } from '../lib/labs';
import { renderMarkdown } from '../lib/markdown';
import MaterialLinks from '../components/labs/MaterialLinks.vue';

const props = defineProps<{
  lab: Lab;
  problem: Problem;
}>();

const description = computed(() => (props.problem.description.trim() ? renderMarkdown(props.problem.description) : ''));
const window = computed(() => problemWindow(props.problem));
const passRanked = computed(() => rankingMetric(props.problem)?.kind === 'pass');

function metricHint(metric: LabMetric) {
  if (metric.kind === 'pass') return '通过即可';
  return metric.sort === 'asc' ? '越小越好' : '越大越好';
}
/** This problem's own files first, then the lab-wide ones. */
const materials = computed(() => [
  ...props.problem.materials,
  ...props.lab.materials.filter((name) => !props.problem.materials.includes(name))
]);

/** Says which times the problem sets itself and how they relate to the lab default. */
const scheduleNote = computed(() => {
  const override = props.problem.schedule_override;
  const notes: string[] = [];
  if (override.open) {
    const labOpen = Date.parse(props.lab.schedule.open);
    const relation = window.value.open < labOpen ? '早于' : window.value.open > labOpen ? '晚于' : '同于';
    notes.push(`开放时间为本题单独设置，${relation}实验整体开放（${formatDate(labOpen)}）。`);
  }
  if (override.close) {
    const labClose = Date.parse(props.lab.schedule.close);
    const relation = window.value.close < labClose ? '早于' : window.value.close > labClose ? '晚于' : '同于';
    notes.push(`截止时间为本题单独设置，${relation}实验整体截止（${formatDate(labClose)}）。`);
  }
  return notes.join('');
});
</script>

<template>
  <div class="with-aside intro" data-testid="problem-intro">
    <!-- Rendered by markdown-it with raw HTML disabled. -->
    <article v-if="description" class="markdown" data-testid="problem-description" v-html="description" />
    <section v-else class="state">
      <p class="state__title">本题还没有说明</p>
      <p class="state__desc">提交要求和评测指标见右侧。</p>
    </section>

    <aside class="panel">
      <template v-if="materials.length">
        <div class="intro__group" data-testid="problem-materials">
          <div class="panel__label">材料</div>
          <MaterialLinks :lab-id="lab.id" :names="materials" />
        </div>
        <div class="panel__divider" />
      </template>
      <div class="intro__group">
        <div class="panel__label">提交</div>
        <div class="kv"><span>需要文件</span><span>{{ problem.submit.files.join(', ') }}</span></div>
        <div class="kv"><span>大小限制</span><span>{{ problem.submit.max_size }}</span></div>
        <div class="kv"><span>评测超时</span><span>{{ problem.eval.timeout }}s</span></div>
        <div class="kv"><span>每日次数</span><span>{{ problem.quota.daily }}</span></div>
      </div>
      <div class="panel__divider" />
      <div class="intro__group">
        <div class="panel__label">{{ problem.board.pick ? '赛道指标' : '排名指标' }}</div>
        <div v-for="metric in problem.metrics" :key="metric.id" class="kv">
          <span>{{ metric.name }}</span>
          <span class="intro__metric">{{ metricHint(metric) }}<template v-if="metric.unit"> · {{ metric.unit }}</template></span>
        </div>
        <p v-if="passRanked" class="intro__note" data-testid="pass-ranking-note">排名按首次通过的时间先后，之后再提交不影响名次。</p>
      </div>
      <div class="panel__divider" />
      <div class="intro__group">
        <div class="panel__label">时间</div>
        <div class="kv"><span>开放</span><span>{{ formatDateTime(window.open) }}</span></div>
        <div class="kv"><span>截止</span><span>{{ formatDateTime(window.close) }}</span></div>
        <div v-if="window.lateClose !== null" class="kv" data-testid="late-close"><span>补交截止</span><span>{{ formatDateTime(window.lateClose) }}</span></div>
        <p v-if="window.lateClose !== null" class="intro__note">截止后的提交记为补交，照常评测，但不进入排行榜。</p>
        <p v-if="scheduleNote" class="intro__note" data-testid="schedule-note">{{ scheduleNote }}</p>
      </div>
      <div class="panel__divider" />
      <div class="intro__group">
        <div class="panel__label">命令行</div>
        <code class="intro__cli">labkit submit {{ problem.id }}</code>
        <code class="intro__cli">labkit board {{ problem.id }}</code>
        <RouterLink to="/cli" class="intro__install" data-testid="cli-install-link">还没安装？安装命令行工具 →</RouterLink>
      </div>
    </aside>
  </div>
</template>

<style scoped>
.intro__group {
  display: grid;
  gap: 8px;
}

.intro__metric {
  color: var(--text-3);
  font-family: var(--font-sans) !important;
  font-size: 13px;
  font-weight: 400 !important;
}

.intro__install {
  color: var(--accent);
  font-size: 12.5px;
}

.intro__note {
  color: var(--text-3);
  font-size: 12px;
}

.intro__cli {
  display: block;
  padding: 8px 10px;
  border-radius: var(--radius-sm);
  background: var(--bg-muted);
  font-family: var(--font-mono);
  font-size: 12.5px;
  overflow-x: auto;
  white-space: nowrap;
}
</style>
