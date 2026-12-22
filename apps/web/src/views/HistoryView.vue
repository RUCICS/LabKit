<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue';
import { RouterLink, useRoute } from 'vue-router';
import VerdictBadge from '../components/chrome/VerdictBadge.vue';
import SubmissionProgress from '../components/submit/SubmissionProgress.vue';
import type { QuotaSummary } from '../components/board/types';
import { readAPIError } from '../lib/http';
import {
  acceptsSubmissions,
  formatQuotaSummary,
  formatScore,
  formatShortTime,
  metricDecimals,
  problemAPI,
  problemPath,
  rankMetric,
  type Lab,
  type Problem
} from '../lib/labs';
import type { SubmissionProgress as Progress } from '../lib/progress';
import { login } from '../lib/session';

type Score = { metric_id: string; value: number };

type HistoryItem = {
  id: string;
  status: string;
  /** Submitted after the deadline. */
  late?: boolean;
  verdict?: string;
  message?: string;
  created_at: string;
  finished_at?: string;
  scores?: Score[];
  progress?: Progress;
};

type SubmissionDetail = HistoryItem & {
  detail?: {
    format?: string;
    content?: string;
  };
};

const props = defineProps<{
  lab: Lab;
  problem: Problem;
}>();

const route = useRoute();
const history = ref<HistoryItem[]>([]);
const details = ref<Record<string, SubmissionDetail>>({});
const expandedId = ref('');
const state = ref<'loading' | 'ready' | 'unauthorized' | 'error'>('loading');
const error = ref('');
const detailError = ref<string | null>(null);
const detailLoadingId = ref('');
const quota = ref<QuotaSummary | null>(null);

/** The submission just made from the submit page, highlighted on arrival. */
const freshId = computed(() => (typeof route.query.submitted === 'string' ? route.query.submitted : ''));

const api = computed(() => problemAPI(props.lab.id, props.problem.id));
const metrics = computed(() => props.problem.metrics);
const primaryMetric = computed(() => rankMetric(props.problem));

/** The best score among on-time or among late submissions; the two are kept apart. */
function bestOf(late: boolean) {
  const metric = primaryMetric.value;
  if (!metric) return null;
  const values = history.value
    .filter((item) => (item.late === true) === late)
    .map((item) => item.scores?.find((score) => score.metric_id === metric.id)?.value)
    .filter((value): value is number => typeof value === 'number');
  if (!values.length) return null;
  return metric.sort === 'asc' ? Math.min(...values) : Math.max(...values);
}

const best = computed(() => bestOf(false));
const lateBest = computed(() => bestOf(true));

function isBest(item: HistoryItem) {
  const value = item.late ? lateBest.value : best.value;
  return value !== null && item.scores?.some((score) => score.metric_id === primaryMetric.value?.id && score.value === value);
}

const decimalsByMetric = computed(() => {
  const values = new Map<string, number[]>();
  for (const item of history.value) {
    for (const score of item.scores ?? []) {
      values.set(score.metric_id, [...(values.get(score.metric_id) ?? []), score.value]);
    }
  }
  return Object.fromEntries([...values].map(([metricId, list]) => [metricId, metricDecimals(list)]));
});

function formatMetric(metricId: string, value: number) {
  return formatScore(value, decimalsByMetric.value[metricId] ?? 2);
}

function metricLabel(metricId: string) {
  return metrics.value.find((metric) => metric.id === metricId)?.name ?? metricId;
}

function metricUnit(metricId: string) {
  return metrics.value.find((metric) => metric.id === metricId)?.unit ?? '';
}

function isPending(item: HistoryItem) {
  return item.status === 'queued' || item.status === 'running';
}

function resultLine(item: HistoryItem) {
  // A pending submission shows its progress under the row instead.
  if (isPending(item)) return '';
  return item.message && item.message !== 'scored' ? item.message : '';
}

// While any submission is still being evaluated, re-fetch quietly so its
// progress, then its verdict, show up without a manual reload.
const POLL_INTERVAL_MS = 2000;
let pollTimer: ReturnType<typeof setTimeout> | null = null;

function stopPolling() {
  if (pollTimer !== null) {
    clearTimeout(pollTimer);
    pollTimer = null;
  }
}

function schedulePollIfPending() {
  stopPolling();
  if (history.value.some(isPending)) {
    pollTimer = setTimeout(() => void loadHistory({ silent: true }), POLL_INTERVAL_MS);
  }
}

function escapeHTML(value: string) {
  return value
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
    .replaceAll("'", '&#39;');
}

/** Evaluators report timings as Markdown pipe tables: header, separator, rows. */
function isPipeTable(block: string) {
  const lines = block.split('\n').map((line) => line.trim());
  return lines.length >= 2 && lines.every((line) => line.startsWith('|')) && /^\|[\s:|-]+\|$/.test(lines[1]);
}

function renderPipeTable(block: string) {
  const rows = block
    .split('\n')
    .map((line) => line.trim().replace(/^\||\|$/g, '').split('|').map((cell) => cell.trim()));
  const [head, , ...body] = rows;
  const cells = (row: string[], tag: string) => row.map((cell) => `<${tag}>${cell}</${tag}>`).join('');
  return `<table><thead><tr>${cells(head, 'th')}</tr></thead><tbody>${body
    .map((row) => `<tr>${cells(row, 'td')}</tr>`)
    .join('')}</tbody></table>`;
}

function renderDetail(detail?: SubmissionDetail['detail']) {
  if (!detail?.content) {
    return '';
  }
  const safe = escapeHTML(detail.content);
  if (detail.format !== 'markdown') {
    return `<pre>${safe}</pre>`;
  }
  return safe
    .split(/\n{2,}/)
    .map((block) => {
      const trimmed = block.trim();
      if (trimmed.startsWith('### ')) return `<h4>${trimmed.slice(4)}</h4>`;
      if (trimmed.startsWith('## ')) return `<h3>${trimmed.slice(3)}</h3>`;
      if (trimmed.startsWith('# ')) return `<h3>${trimmed.slice(2)}</h3>`;
      if (isPipeTable(trimmed)) return renderPipeTable(trimmed);
      if (trimmed.includes('|')) return `<pre>${trimmed}</pre>`;
      return `<p>${trimmed.replaceAll('\n', '<br>')}</p>`;
    })
    .join('');
}

async function loadHistory(options: { silent?: boolean } = {}) {
  if (!options.silent) {
    state.value = 'loading';
  }
  try {
    const response = await fetch(`${api.value}/history`, { credentials: 'include' });
    if (response.status === 401) {
      state.value = 'unauthorized';
      return;
    }
    if (!response.ok) {
      throw new Error(await readAPIError(response, '提交记录加载失败'));
    }
    const payload = (await response.json()) as { submissions?: HistoryItem[]; quota?: QuotaSummary };
    const nextHistory = payload.submissions ?? [];
    const changed = nextHistory.filter((item) => {
      const cached = details.value[item.id];
      return cached !== undefined && cached.status !== item.status;
    });
    history.value = nextHistory;
    quota.value = payload.quota ?? null;
    // A detail fetched while the submission was pending lacks its verdict
    // and scores; drop it, and refetch the one that is open.
    if (changed.length > 0) {
      const next = { ...details.value };
      for (const item of changed) {
        delete next[item.id];
      }
      details.value = next;
      const open = changed.find((item) => item.id === expandedId.value);
      if (open) {
        void fetchDetail(open.id);
      }
    }
    state.value = 'ready';
    schedulePollIfPending();
  } catch (requestError) {
    error.value = requestError instanceof Error ? requestError.message : '提交记录加载失败';
    state.value = 'error';
  }
}

async function toggleDetail(item: HistoryItem) {
  if (expandedId.value === item.id) {
    expandedId.value = '';
    return;
  }
  expandedId.value = item.id;
  detailError.value = null;
  if (details.value[item.id]) {
    return;
  }
  await fetchDetail(item.id);
}

async function fetchDetail(id: string) {
  detailLoadingId.value = id;
  try {
    const response = await fetch(`${api.value}/submissions/${encodeURIComponent(id)}`, {
      credentials: 'include'
    });
    if (!response.ok) {
      throw new Error(await readAPIError(response, '提交详情加载失败'));
    }
    details.value = { ...details.value, [id]: (await response.json()) as SubmissionDetail };
  } catch (requestError) {
    detailError.value = requestError instanceof Error ? requestError.message : '提交详情加载失败';
  } finally {
    detailLoadingId.value = '';
  }
}

watch(api, () => void loadHistory(), { immediate: true });

// The tab title tells a student who switched away when the result is in.
const pageTitle = document.title;
const anyPending = computed(() => history.value.some(isPending));
watch(anyPending, (pending, wasPending) => {
  if (pending) {
    document.title = `评测中 · ${props.problem.id}`;
  } else if (wasPending) {
    document.title = `评测完成 · ${props.problem.id}`;
  }
});

onBeforeUnmount(() => {
  stopPolling();
  document.title = pageTitle;
});
</script>

<template>
  <section class="history-view">
    <div v-if="state === 'loading'" class="history-view__skeleton" aria-busy="true" aria-label="正在加载提交记录">
      <div v-for="index in 6" :key="index" class="skeleton" />
    </div>

    <p v-else-if="state === 'error'" class="notice notice--danger" role="alert">{{ error }}</p>

    <section v-else-if="state === 'unauthorized'" class="state">
      <p class="state__title">登录后查看你的提交记录</p>
      <p class="state__desc">网页和命令行的提交都会显示在这里。</p>
      <button type="button" class="button button--primary" @click="login()">登录</button>
    </section>

    <section v-else-if="history.length === 0" class="state" data-testid="history-empty">
      <p class="state__title">还没有提交</p>
      <p class="state__desc">
        在网页上提交，或在终端里运行 <code>labkit submit {{ problem.id }}</code>（<RouterLink to="/cli">安装命令行工具</RouterLink>）。
      </p>
      <RouterLink
        v-if="acceptsSubmissions(problem)"
        :to="`${problemPath(lab.id, problem.id)}/submit`"
        class="button button--primary"
      >
        {{ problem.phase === 'late' ? '补交' : '提交新版本' }}
      </RouterLink>
    </section>

    <template v-else>
      <div class="toolbar">
        <span>
          共 {{ history.length }} 次<template v-if="best !== null && primaryMetric">
            · 最佳 <b class="num">{{ formatMetric(primaryMetric.id, best) }}{{ primaryMetric.unit }}</b></template><template v-if="lateBest !== null && primaryMetric">
            · 补交最佳 <b class="num">{{ formatMetric(primaryMetric.id, lateBest) }}{{ primaryMetric.unit }}</b></template>
        </span>
        <span class="muted">
          {{ formatQuotaSummary(quota) }}<template v-if="quota?.bonus?.remaining"> · 额外 {{ quota.bonus.remaining }} 次</template>
        </span>
      </div>

      <TransitionGroup tag="ul" name="row" class="history-list">
        <li
          v-for="item in history"
          :key="item.id"
          class="history-item"
          :class="{ 'history-item--fresh': item.id === freshId, 'history-item--open': expandedId === item.id }"
          data-testid="history-item"
        >
          <button
            type="button"
            class="history-item__row"
            :aria-expanded="expandedId === item.id"
            :disabled="detailLoadingId === item.id"
            @click="toggleDetail(item)"
          >
            <VerdictBadge :value="item.verdict || item.status" />
            <span class="history-item__result">
              <span v-if="item.late" class="tag history-item__late" data-testid="late-tag">补交</span>
              <template v-if="item.scores?.length">
                <span v-for="score in item.scores" :key="score.metric_id" class="history-item__score">
                  {{ metricLabel(score.metric_id) }}
                  <b class="num">{{ formatMetric(score.metric_id, score.value) }}{{ metricUnit(score.metric_id) }}</b>
                </span>
                <span v-if="isBest(item)" class="history-item__best">最佳</span>
              </template>
              <span v-else class="history-item__message" :class="{ mono: item.verdict === 'build_failed' }">{{ resultLine(item) }}</span>
            </span>
            <span class="history-item__id mono">{{ item.id.slice(0, 8) }}</span>
            <span class="history-item__time num">{{ formatShortTime(item.created_at) }}</span>
            <svg class="chevron" :class="{ 'chevron--open': expandedId === item.id }" width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" aria-hidden="true"><path d="M3 6l5 5 5-5" /></svg>
          </button>
          <SubmissionProgress v-if="isPending(item) && item.progress" :progress="item.progress" />

          <div class="expand" :class="{ 'expand--open': expandedId === item.id }">
            <div class="expand__inner">
              <div class="history-item__detail" data-testid="history-detail">
                <p v-if="detailLoadingId === item.id" class="muted">加载中…</p>
                <p v-else-if="expandedId === item.id && detailError" class="notice notice--danger">{{ detailError }}</p>
                <template v-else-if="details[item.id]">
                  <dl v-if="details[item.id].scores?.length" class="history-item__scores">
                    <div v-for="score in details[item.id].scores" :key="score.metric_id">
                      <dt>{{ metricLabel(score.metric_id) }}</dt>
                      <dd class="num">{{ formatMetric(score.metric_id, score.value) }}<small>{{ metricUnit(score.metric_id) }}</small></dd>
                    </div>
                  </dl>
                  <p v-if="details[item.id].message && details[item.id].message !== 'scored'" class="history-item__full-message mono">
                    {{ details[item.id].message }}
                  </p>
                  <div
                    v-if="details[item.id].detail?.content"
                    class="history-item__log"
                    v-html="renderDetail(details[item.id].detail)"
                  />
                  <p class="muted history-item__meta">
                    提交编号 <span class="mono">{{ item.id }}</span>
                    <template v-if="item.finished_at"> · 完成于 {{ formatShortTime(item.finished_at) }}</template>
                  </p>
                </template>
              </div>
            </div>
          </div>
        </li>
      </TransitionGroup>
    </template>
  </section>
</template>

<style scoped>
.history-view__skeleton {
  display: grid;
  gap: 10px;
}

.history-view__skeleton .skeleton {
  height: 40px;
}

.history-list {
  margin: 0;
  padding: 0;
  list-style: none;
  border-top: 1px solid var(--border);
}

.history-item {
  border-bottom: 1px solid var(--border);
  transition: background-color 600ms ease;
}

.history-item.row-move {
  transition: transform 420ms var(--ease-out), background-color 600ms ease;
}

/* The list mounts fresh after the redirect from the submit page, so the new
   row announces itself with a keyframe rather than a list enter transition. */
.history-item--fresh {
  background: var(--accent-soft);
  animation: history-fresh-in 420ms var(--ease-out) both;
}

@keyframes history-fresh-in {
  from {
    opacity: 0;
    transform: translateY(-8px);
  }
  to {
    opacity: 1;
    transform: none;
  }
}

.history-item__row {
  display: grid;
  grid-template-columns: 92px minmax(0, 1fr) 84px 96px 14px;
  align-items: center;
  gap: 16px;
  width: 100%;
  min-height: 52px;
  padding: 0 6px;
  border: 0;
  background: none;
  text-align: left;
  cursor: pointer;
  transition: background-color 120ms ease;
}

.history-item__row:hover {
  background: var(--bg-subtle);
}

.history-item__row > .pill {
  justify-self: start;
}

.history-item--fresh .history-item__row:hover {
  background: transparent;
}

.history-item__result {
  display: flex;
  align-items: baseline;
  gap: 16px;
  min-width: 0;
  color: var(--text-2);
}

.history-item__late {
  flex: none;
}

.history-item__score b {
  margin-left: 4px;
  color: var(--text);
  font-weight: 600;
}

.history-item__best {
  color: var(--accent);
  font-size: 12.5px;
  font-weight: 500;
}

.history-item__message {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.history-item__message.mono {
  font-size: 12.5px;
}

.history-item__id {
  color: var(--text-3);
  font-size: 12.5px;
}

.history-item__time {
  color: var(--text-3);
  font-size: 13px;
  text-align: right;
}

.history-item__detail {
  display: grid;
  gap: 14px;
  padding: 6px 6px 22px 114px;
}

.history-item__scores {
  display: flex;
  flex-wrap: wrap;
  gap: 36px;
}

.history-item__scores dt {
  color: var(--text-3);
  font-size: 12.5px;
}

.history-item__scores dd {
  font-size: 22px;
  font-weight: 650;
}

.history-item__scores small {
  margin-left: 3px;
  color: var(--text-3);
  font-size: 13px;
  font-weight: 400;
}

.history-item__full-message {
  padding: 12px 14px;
  border-radius: var(--radius);
  background: var(--danger-soft);
  color: var(--danger);
  font-size: 12.5px;
  white-space: pre-wrap;
  word-break: break-word;
}

.history-item__log {
  padding: 14px 16px;
  border-radius: var(--radius-lg);
  background: var(--bg-subtle);
  color: var(--text-2);
  font-size: 13px;
}

.history-item__log :deep(h3),
.history-item__log :deep(h4) {
  margin: 0 0 6px;
  color: var(--text);
  font-size: 13.5px;
}

.history-item__log :deep(p + *),
.history-item__log :deep(pre + *) {
  margin-top: 10px;
}

.history-item__log :deep(table) {
  border-collapse: collapse;
  font-family: var(--font-mono);
  font-size: 12.5px;
  font-variant-numeric: tabular-nums;
}

.history-item__log :deep(th),
.history-item__log :deep(td) {
  padding: 4px 16px 4px 0;
  border-bottom: 1px solid var(--border);
  text-align: left;
}

.history-item__log :deep(th) {
  color: var(--text-3);
  font-weight: 500;
}

.history-item__log :deep(table + *) {
  margin-top: 10px;
}

.history-item__log :deep(pre) {
  margin: 0;
  overflow-x: auto;
  font-size: 12.5px;
  white-space: pre;
}

.history-item__meta {
  font-size: 12.5px;
}

@media (max-width: 720px) {
  .history-item__row {
    grid-template-columns: 84px minmax(0, 1fr) 14px;
    gap: 10px;
    padding: 10px 4px;
  }

  .history-item__id,
  .history-item__time {
    display: none;
  }

  .history-item__detail {
    padding-left: 4px;
  }
}
</style>
