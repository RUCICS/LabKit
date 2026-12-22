<script setup lang="ts">
import MaterialLinks from '../components/labs/MaterialLinks.vue';
import { computed, nextTick, onMounted, ref, watch } from 'vue';
import { RouterLink } from 'vue-router';
import StatusBadge from '../components/chrome/StatusBadge.vue';
import {
  acceptsSubmissions,
  formatDate,
  formatDateTime,
  labPath,
  problemPath,
  lateEnd, problemWindow,
  rankingMetric,
  type Lab,
  type Problem,
  type Standing
} from '../lib/labs';
import { renderMarkdown } from '../lib/markdown';

const props = defineProps<{
  lab: Lab;
}>();

const description = computed(() => (props.lab.description.trim() ? renderMarkdown(props.lab.description) : ''));

/** Long descriptions start folded, so the problem list stays on the first screen. */
const COLLAPSED_HEIGHT = 360;
const descriptionEl = ref<HTMLElement | null>(null);
const collapsible = ref(false);
const expanded = ref(false);
async function measureDescription() {
  await nextTick();
  collapsible.value = (descriptionEl.value?.scrollHeight ?? 0) > COLLAPSED_HEIGHT + 80;
}
onMounted(measureDescription);
watch(description, measureDescription);
const labOpen = computed(() => Date.parse(props.lab.schedule.open));
const labClose = computed(() => Date.parse(props.lab.schedule.close));
/** Late windows by when they end, so problems that share one share a line. */
const lateWindows = computed(() => {
  const byEnd = new Map<number, string[]>();
  for (const problem of props.lab.problems) {
    const { lateClose } = problemWindow(problem);
    if (lateClose !== null) byEnd.set(lateClose, [...(byEnd.get(lateClose) ?? []), problem.id]);
  }
  return [...byEnd]
    .sort(([a], [b]) => a - b)
    .map(([end, ids]) => ({ end, ids: ids.length === props.lab.problems.length ? '' : ids.join('、') }));
});

const rows = computed(() =>
  props.lab.problems.map((problem) => {
    const standing = props.lab.viewer?.problems.find((entry) => entry.problem_id === problem.id) ?? null;
    return {
      problem,
      label: problem.id,
      when: whenLine(problem),
      rank: rankCell(problem, standing),
      left: leftCell(problem, standing),
      schedule: scheduleEntry(problem)
    };
  })
);

function whenLine(problem: Problem) {
  const window = problemWindow(problem);
  switch (problem.phase) {
    case 'upcoming':
      return `${formatDate(window.open)}开放`;
    case 'late':
      return `补交至${formatDate(lateEnd(window))}`;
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
  // A pass problem is done or not; its board order is just who passed first.
  if (rankingMetric(problem)?.kind === 'pass') {
    if (standing.score?.value === 1) return { value: '已通过', total: '', muted: false };
    if (standing.late_score?.value === 1) return { value: '补交通过', total: '', muted: false };
    return { value: problem.phase === 'upcoming' ? '—' : '未通过', total: '', muted: true };
  }
  if (standing.rank) return { value: `#${standing.rank}`, total: ` / ${standing.ranked}`, muted: false };
  if (standing.late_score && !standing.score) return { value: '已补交', total: '', muted: false };
  if (standing.score) return { value: '未排名', total: '', muted: true };
  if (problem.phase === 'upcoming') return { value: '—', total: '', muted: true };
  return { value: '未上榜', total: '', muted: true };
}

/** Today's quota only means something while the problem accepts submissions. */
function leftCell(problem: Problem, standing: Standing | null) {
  if (!acceptsSubmissions(problem) || !standing?.quota) return { value: '—', total: '', muted: true };
  return { value: String(standing.quota.left), total: ` / ${standing.quota.daily}`, muted: false };
}

/** Only problems that set their own window get a timeline line. */
const overrides = computed(() => rows.value.filter((row) => !row.schedule.inherits));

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
      <section v-if="description" class="overview__intro">
        <!-- Rendered by markdown-it with raw HTML disabled. -->
        <div
          ref="descriptionEl"
          class="markdown overview__description"
          :class="{ 'is-collapsed': collapsible && !expanded }"
          data-testid="lab-description"
          v-html="description"
        />
        <button v-if="collapsible" type="button" class="overview__more" data-testid="description-toggle" @click="expanded = !expanded">
          {{ expanded ? '收起说明' : '展开全部说明' }}
        </button>
      </section>

      <section>
        <div class="problem-head" aria-hidden="true">
          <span>题目</span>
          <span />
          <span>截止</span>
          <span class="is-num">我的排名</span>
          <span class="is-num">今日剩余</span>
          <span />
        </div>
        <ul class="overview__problems">
          <li v-for="row in rows" :key="row.problem.id">
            <RouterLink :to="problemPath(lab.id, row.problem.id)" class="problem-row" data-testid="overview-problem">
              <span class="problem-row__label mono">{{ row.label }}</span>
              <span class="problem-row__name">
                {{ row.problem.name }}
                <StatusBadge v-if="row.problem.phase !== 'open'" :phase="row.problem.phase" />
              </span>
              <span class="problem-row__when">{{ row.when }}</span>
              <span class="problem-row__stat num" :class="{ 'is-muted': row.rank.muted }" data-testid="overview-rank">
                {{ row.rank.value }}<small>{{ row.rank.total }}</small>
              </span>
              <span class="problem-row__stat num" :class="{ 'is-muted': row.left.muted }" data-testid="overview-left">
                {{ row.left.value }}<small>{{ row.left.total }}</small>
              </span>
              <svg class="problem-row__chevron" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" aria-hidden="true"><path d="M6 3l5 5-5 5" /></svg>
            </RouterLink>
          </li>
        </ul>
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
        <div class="timeline" data-testid="lab-timeline">
          <template v-if="overrides.length === 0">
            <div>
              <span class="timeline__label">开放</span>
              <span>{{ formatDateTime(labOpen) }}</span>
            </div>
            <div>
              <span class="timeline__label">截止</span>
              <span>{{ formatDateTime(labClose) }}</span>
            </div>
          </template>
          <template v-else>
            <div>
              <span class="mono timeline__label">其余</span>
              <span>{{ formatDate(labOpen) }} – {{ formatDateTime(labClose) }}</span>
            </div>
            <div v-for="row in overrides" :key="row.problem.id">
              <span class="mono timeline__label">{{ row.label }}</span>
              <span>
                <b v-if="row.schedule.openOverridden">{{ row.schedule.open }}</b><template v-else>{{ row.schedule.open }}</template>
                –
                <b v-if="row.schedule.closeOverridden">{{ row.schedule.close }}</b><template v-else>{{ row.schedule.close }}</template>
              </span>
            </div>
          </template>
          <div v-for="late in lateWindows" :key="late.end" data-testid="late-window">
            <span class="timeline__label">补交</span>
            <span>至 {{ formatDateTime(late.end) }}<template v-if="late.ids">（{{ late.ids }}）</template></span>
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

.overview__description.is-collapsed {
  max-height: 360px;
  overflow: hidden;
  mask-image: linear-gradient(to bottom, #000 70%, transparent);
}

.overview__more {
  margin-top: 8px;
  padding: 0;
  border: 0;
  background: none;
  color: var(--accent);
  font-size: 13.5px;
  font-weight: 500;
  cursor: pointer;
}

.overview__more:hover {
  color: var(--accent-hover);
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

.problem-head,
.problem-row {
  display: grid;
  grid-template-columns: 36px minmax(0, 1fr) 110px 84px 84px 16px;
  align-items: center;
  gap: 16px;
}

.problem-head {
  padding: 0 0 8px;
  color: var(--text-3);
  font-size: 12.5px;
}

.problem-head .is-num {
  text-align: right;
}

.problem-row {
  margin: 0 -8px;
  padding: 11px 8px;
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
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
  font-size: 14.5px;
  font-weight: 600;
}

.problem-row__when {
  color: var(--text-3);
  font-size: 12.5px;
}

.problem-row__stat {
  color: var(--text);
  font-size: 14px;
  font-weight: 600;
  text-align: right;
}

.problem-row__stat.is-muted {
  color: var(--text-3);
  font-weight: 400;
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
  .problem-head {
    display: none;
  }

  .problem-row {
    grid-template-columns: 28px minmax(0, 1fr) auto auto;
    gap: 4px 14px;
  }

  .problem-row__when {
    grid-row: 2;
    grid-column: 2;
  }

  .problem-row__chevron {
    display: none;
  }
}
</style>
