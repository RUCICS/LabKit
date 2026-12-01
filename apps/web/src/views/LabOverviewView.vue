<script setup lang="ts">
import MaterialLinks from '../components/labs/MaterialLinks.vue';
import { computed } from 'vue';
import { RouterLink } from 'vue-router';
import StatusBadge from '../components/chrome/StatusBadge.vue';
import {
  formatDate,
  formatDateTime,
  labPath,
  problemPath,
  problemWindow,
  type Lab,
  type Problem,
  type Standing
} from '../lib/labs';
import { renderMarkdown } from '../lib/markdown';

const props = defineProps<{
  lab: Lab;
}>();

const description = computed(() => (props.lab.description.trim() ? renderMarkdown(props.lab.description) : ''));
const labOpen = computed(() => Date.parse(props.lab.schedule.open));
const labClose = computed(() => Date.parse(props.lab.schedule.close));

const rows = computed(() =>
  props.lab.problems.map((problem) => {
    const standing = props.lab.viewer?.problems.find((entry) => entry.problem_id === problem.id) ?? null;
    return {
      problem,
      label: problem.id,
      sub: subLine(problem),
      when: whenLine(problem),
      rank: rankCell(problem, standing),
      left: leftCell(problem, standing),
      schedule: scheduleEntry(problem)
    };
  })
);

function subLine(problem: Problem) {
  const metrics = problem.metrics.map((metric) => metric.name).join(' / ');
  const files = problem.submit.files.join(', ');
  return [metrics, files ? `提交 ${files}` : ''].filter(Boolean).join(' · ');
}

function whenLine(problem: Problem) {
  const window = problemWindow(problem);
  switch (problem.phase) {
    case 'upcoming':
      return `${formatDate(window.open)}开放`;
    case 'closed':
      return `${formatDate(window.close)}已截止`;
    default:
      return `${formatDate(window.close)}截止`;
  }
}

/**
 * Signed out there is no viewer and nothing to show. Signed in, a standing
 * without a score means the viewer has no row on the board yet; a score
 * without a rank means they are on the board but not ranked on its default
 * metric (another track).
 */
function rankCell(problem: Problem, standing: Standing | null) {
  if (!props.lab.viewer || !standing) return { value: '—', total: '', muted: true };
  if (standing.rank) return { value: `#${standing.rank}`, total: ` / ${standing.ranked}`, muted: false };
  if (standing.score) return { value: '未排名', total: '', muted: true };
  if (problem.phase === 'upcoming') return { value: '—', total: '', muted: true };
  return { value: '未上榜', total: '', muted: true };
}

/** Today's quota only means something while the problem accepts submissions. */
function leftCell(problem: Problem, standing: Standing | null) {
  if (problem.phase !== 'open' || !standing?.quota) return { value: '—', total: '', muted: true };
  return { value: String(standing.quota.left), total: ` / ${standing.quota.daily}`, muted: false };
}

function scheduleEntry(problem: Problem) {
  const override = problem.schedule_override;
  const window = problemWindow(problem);
  if (!override.open && !override.close) {
    return { open: '', close: '', openOverridden: false, closeOverridden: false, note: '', inherits: true };
  }
  const note = override.open && override.close ? '单独设置了开放和截止时间' : override.open ? '单独设置了开放时间' : '单独设置了截止时间';
  return {
    open: formatDate(window.open),
    close: formatDateTime(window.close),
    openOverridden: Boolean(override.open),
    closeOverridden: Boolean(override.close),
    note,
    inherits: false
  };
}
</script>

<template>
  <div class="with-aside overview" data-testid="lab-overview">
    <div class="overview__main">
      <section>
        <h2 class="overview__heading">题目</h2>
        <ul class="overview__problems">
          <li v-for="row in rows" :key="row.problem.id">
            <RouterLink :to="problemPath(lab.id, row.problem.id)" class="problem-row" data-testid="overview-problem">
              <span class="problem-row__label mono">{{ row.label }}</span>
              <div class="problem-row__main">
                <div class="problem-row__name">{{ row.problem.name }}</div>
                <div class="problem-row__sub">{{ row.sub }}</div>
              </div>
              <div class="problem-row__status">
                <StatusBadge :phase="row.problem.phase" />
                <div class="problem-row__when">{{ row.when }}</div>
              </div>
              <div class="problem-row__stat" data-testid="overview-rank">
                <b class="num" :class="{ 'is-muted': row.rank.muted }">{{ row.rank.value }}<small>{{ row.rank.total }}</small></b>
                我的排名
              </div>
              <div class="problem-row__stat" data-testid="overview-left">
                <b class="num" :class="{ 'is-muted': row.left.muted }">{{ row.left.value }}<small>{{ row.left.total }}</small></b>
                今日剩余
              </div>
              <svg class="problem-row__chevron" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" aria-hidden="true"><path d="M6 3l5 5-5 5" /></svg>
            </RouterLink>
          </li>
        </ul>
      </section>

      <section v-if="description">
        <h2 class="overview__heading">实验说明</h2>
        <!-- Rendered by markdown-it with raw HTML disabled. -->
        <div class="markdown" data-testid="lab-description" v-html="description" />
      </section>
    </div>

    <aside class="panel overview__aside">
      <template v-if="lab.materials.length">
        <div data-testid="lab-materials">
          <div class="panel__label">材料</div>
          <MaterialLinks :lab-id="lab.id" :names="lab.materials" />
        </div>
        <div class="panel__divider" />
      </template>
      <div>
        <div class="panel__label">时间安排</div>
        <div class="timeline">
          <div>
            <span class="mono timeline__label">全部</span>
            <span>{{ formatDate(labOpen) }} – {{ formatDateTime(labClose) }}<small>实验默认</small></span>
          </div>
          <div v-for="row in rows" :key="row.problem.id">
            <span class="mono timeline__label">{{ row.label }}</span>
            <span v-if="row.schedule.inherits" class="muted">沿用实验默认</span>
            <span v-else>
              <b v-if="row.schedule.openOverridden">{{ row.schedule.open }}</b><template v-else>{{ row.schedule.open }}</template>
              –
              <b v-if="row.schedule.closeOverridden">{{ row.schedule.close }}</b><template v-else>{{ row.schedule.close }}</template>
              <small>{{ row.schedule.note }}</small>
            </span>
          </div>
        </div>
      </div>
      <div class="panel__divider" />
      <div>
        <div class="panel__label">总评</div>
        <p class="overview__grade">每个实验一份总评，由助教在截止后导入并发布。</p>
        <RouterLink :to="`${labPath(lab.id)}/grade`" class="overview__link">查看成绩页 →</RouterLink>
      </div>
    </aside>
  </div>
</template>

<style scoped>
.overview__main {
  display: grid;
  gap: 36px;
  min-width: 0;
}

.overview__heading {
  margin-bottom: 10px;
  color: var(--text-3);
  font-size: 12.5px;
  font-weight: 500;
}

.overview__problems {
  margin: 0;
  padding: 0;
  list-style: none;
  border-top: 1px solid var(--border);
}

.overview__problems > li {
  border-bottom: 1px solid var(--border);
}

.problem-row {
  display: grid;
  grid-template-columns: 36px minmax(0, 1fr) 150px 92px 92px 16px;
  align-items: center;
  gap: 20px;
  margin: 0 -8px;
  padding: 16px 8px;
  border-radius: var(--radius-lg);
  transition: background-color 120ms ease;
}

.problem-row:hover {
  background: var(--bg-subtle);
}

.problem-row__label {
  color: var(--text-3);
  font-size: 13px;
  font-weight: 600;
  overflow: hidden;
  text-overflow: ellipsis;
}

.problem-row__name {
  font-size: 14.5px;
  font-weight: 600;
}

.problem-row__sub,
.problem-row__when {
  margin-top: 1px;
  color: var(--text-3);
  font-size: 12.5px;
}

.problem-row__stat {
  color: var(--text-3);
  font-size: 12.5px;
  text-align: right;
}

.problem-row__stat b {
  display: block;
  color: var(--text);
  font-size: 15px;
  font-weight: 600;
}

.problem-row__stat b.is-muted {
  color: var(--text-3);
}

.problem-row__stat small {
  color: var(--text-3);
  font-size: 12px;
  font-weight: 400;
}

.problem-row__chevron {
  color: var(--text-3);
  transition: transform 160ms var(--ease-out), color 160ms ease;
}

.problem-row:hover .problem-row__chevron {
  color: var(--text);
  transform: translateX(2px);
}

.timeline {
  display: grid;
  gap: 10px;
  margin-top: 10px;
  font-size: 13px;
}

.timeline > div {
  display: grid;
  grid-template-columns: 44px minmax(0, 1fr);
  gap: 6px;
}

.timeline__label {
  color: var(--text-3);
  font-size: 12.5px;
  overflow: hidden;
  text-overflow: ellipsis;
}

.timeline b {
  font-weight: 600;
}

.timeline small {
  display: block;
  color: var(--text-3);
  font-size: 12px;
}

.overview__grade {
  margin-top: 4px;
  color: var(--text-2);
  font-size: 13.5px;
}

.overview__link {
  display: inline-block;
  margin-top: 6px;
  color: var(--accent);
  font-size: 13.5px;
  font-weight: 500;
}

.overview__link:hover {
  color: var(--accent-hover);
}

@media (max-width: 720px) {
  .problem-row {
    grid-template-columns: 28px minmax(0, 1fr) auto auto;
    gap: 6px 14px;
  }

  .problem-row__status {
    grid-row: 2;
    grid-column: 2 / -1;
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .problem-row__chevron {
    display: none;
  }
}
</style>
