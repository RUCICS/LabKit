<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import LeaderboardEmptyState from '../components/board/LeaderboardEmptyState.vue';
import LeaderboardHiddenState from '../components/board/LeaderboardHiddenState.vue';
import LeaderboardTable from '../components/board/LeaderboardTable.vue';
import MyStandingPanel, { type LatestSubmission } from '../components/board/MyStandingPanel.vue';
import SegmentedControl from '../components/chrome/SegmentedControl.vue';
import type { LeaderboardBoard } from '../components/board/types';
import { readAPIError } from '../lib/http';
import { acceptsSubmissions, formatShortTime, problemAPI, problemPath, type Lab, type Problem } from '../lib/labs';
import { isAuthenticated } from '../lib/session';

const props = defineProps<{
  lab: Lab;
  problem: Problem;
}>();

const board = ref<LeaderboardBoard | null>(null);
const loading = ref(true);
const hidden = ref(false);
const error = ref<string | null>(null);
const latest = ref<LatestSubmission | null>(null);
/** The metric the viewer just picked, shown before its board arrives. */
const pendingMetric = ref<string | null>(null);
let requestSeq = 0;

const api = computed(() => problemAPI(props.lab.id, props.problem.id));
const metricUnits = computed(() => Object.fromEntries(props.problem.metrics.map((metric) => [metric.id, metric.unit])));
const acceptingSubmissions = computed(() => acceptsSubmissions(props.problem));
const selectedMetric = computed(
  () => board.value?.metrics.find((metric) => metric.id === board.value?.selected_metric) ?? null
);
const metricOptions = computed(() => (board.value?.metrics ?? []).map((metric) => ({ value: metric.id, label: metric.name })));
const rankedCount = computed(() => board.value?.rows.filter((row) => row.rank > 0).length ?? 0);
const lastUpdated = computed(() => {
  const times = (board.value?.rows ?? []).map((row) => Date.parse(row.updated_at)).filter((value) => !Number.isNaN(value));
  return times.length ? Math.max(...times) : null;
});
const sortHint = computed(() =>
  selectedMetric.value ? `按 ${selectedMetric.value.name} ${selectedMetric.value.sort === 'asc' ? '从低到高' : '从高到低'}` : ''
);

function metricFromLocation() {
  return new URLSearchParams(window.location.search).get('by')?.trim() ?? '';
}

function setMetricInLocation(metricId: string) {
  const url = new URL(window.location.href);
  url.searchParams.set('by', metricId);
  window.history.replaceState(window.history.state, '', `${url.pathname}${url.search}${url.hash}`);
}

async function readErrorCode(response: Response) {
  try {
    const payload = (await response.json()) as { error?: { code?: string; message?: string } };
    return payload.error ?? null;
  } catch {
    return null;
  }
}

/** Switching metrics keeps the current rows on screen so they can slide into their new order. */
async function loadBoard(metricId: string) {
  const requestId = ++requestSeq;
  if (!board.value) loading.value = true;
  error.value = null;
  try {
    const query = metricId ? `?by=${encodeURIComponent(metricId)}` : '';
    const response = await fetch(`${api.value}/board${query}`, { credentials: 'include' });
    if (requestId !== requestSeq) return;
    if (response.status === 404) {
      const apiError = await readErrorCode(response);
      if (requestId !== requestSeq) return;
      if (apiError?.code === 'lab_hidden') {
        board.value = null;
        hidden.value = true;
        return;
      }
      throw new Error(apiError?.message ?? '题目不存在');
    }
    if (!response.ok) {
      throw new Error(await readAPIError(response, '排行榜加载失败'));
    }
    const next = (await response.json()) as LeaderboardBoard;
    if (requestId !== requestSeq) return;
    hidden.value = false;
    board.value = next;
    setMetricInLocation(next.selected_metric);
  } catch (requestError) {
    if (requestId === requestSeq) {
      error.value = requestError instanceof Error ? requestError.message : '排行榜加载失败';
    }
  } finally {
    if (requestId === requestSeq) loading.value = false;
  }
}

async function loadLatest() {
  latest.value = null;
  const response = await fetch(`${api.value}/history`, { credentials: 'include' });
  if (!response.ok) {
    throw new Error(await readAPIError(response, '提交记录加载失败'));
  }
  const payload = (await response.json()) as { submissions?: LatestSubmission[] };
  latest.value = payload.submissions?.[0] ?? null;
}

function selectMetric(metricId: string) {
  pendingMetric.value = metricId;
  void loadBoard(metricId).finally(() => {
    if (pendingMetric.value === metricId) pendingMetric.value = null;
  });
}

watch(
  api,
  () => {
    board.value = null;
    void loadBoard(metricFromLocation());
  },
  { immediate: true }
);

watch(
  () => [api.value, isAuthenticated.value] as const,
  ([, signedIn]) => {
    if (!signedIn) {
      latest.value = null;
      return;
    }
    loadLatest().catch((loadError: unknown) => {
      error.value = loadError instanceof Error ? loadError.message : '提交记录加载失败';
    });
  },
  { immediate: true }
);
</script>

<template>
  <section class="board-view">
    <div v-if="loading" class="board-view__skeleton" aria-busy="true" aria-label="正在加载排行榜">
      <div v-for="index in 8" :key="index" class="skeleton board-view__skeleton-row" />
    </div>
    <p v-else-if="error && !board" class="notice notice--danger" role="alert">{{ error }}</p>
    <LeaderboardHiddenState v-else-if="hidden" />

    <div v-else-if="board" class="with-aside">
      <div class="board-view__main">
        <p v-if="error" class="notice notice--danger board-view__inline-error" role="alert">{{ error }}</p>
        <div class="toolbar">
          <span>
            {{ rankedCount }} 人上榜<template v-if="sortHint"> · {{ sortHint }}</template>
          </span>
          <SegmentedControl
            v-if="metricOptions.length > 1"
            :options="metricOptions"
            :model-value="pendingMetric ?? board.selected_metric"
            label="排序指标"
            @update:model-value="selectMetric"
          />
          <span v-else-if="lastUpdated !== null" class="muted">最近更新 {{ formatShortTime(lastUpdated) }}</span>
        </div>
        <LeaderboardTable
          v-if="board.rows.length > 0"
          :rows="board.rows"
          :metrics="board.metrics"
          :selected-metric-id="board.selected_metric"
          :metric-units="metricUnits"
        />
        <LeaderboardEmptyState v-else />
      </div>

      <MyStandingPanel
        :history-to="`${problemPath(lab.id, problem.id)}/history`"
        :signed-in="isAuthenticated"
        :rows="board.rows"
        :metric="selectedMetric"
        :unit="selectedMetric ? metricUnits[selectedMetric.id] ?? '' : ''"
        :quota="board.quota"
        :latest="latest"
        :late-scores="board.late_scores"
        :accepting-submissions="acceptingSubmissions"
      />
    </div>
  </section>
</template>

<style scoped>
.board-view__skeleton {
  display: grid;
  gap: 10px;
}

.board-view__skeleton-row {
  height: 36px;
}

.board-view__inline-error {
  margin-bottom: 12px;
}
</style>
