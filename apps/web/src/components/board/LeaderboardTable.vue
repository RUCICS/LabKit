<script setup lang="ts">
import { computed } from 'vue';
import type { LeaderboardMetric, LeaderboardRow } from './types';
import { formatScore, formatShortTime, metricDecimals } from '../../lib/labs';

const props = defineProps<{
  rows: LeaderboardRow[];
  metrics: LeaderboardMetric[];
  selectedMetricId: string;
  metricUnits: Record<string, string>;
}>();

const isTrackBased = computed(() => props.rows.some((row) => typeof row.track === 'string' && row.track.length > 0));
const metricNames = computed(() => Object.fromEntries(props.metrics.map((metric) => [metric.id, metric.name])));
/** Ranked by a pass mark: only those who passed hold a place, ordered by when. */
const passBoard = computed(() => props.metrics.find((metric) => metric.id === props.selectedMetricId)?.kind === 'pass');

// Rows carry no user id and nicknames repeat (the default is "匿名"), so the
// key is the nickname plus its occurrence count. Unique nicknames keep their
// identity across a re-sort, which is what drives the row-move animation.
const entries = computed(() => {
  const seen = new Map<string, number>();
  return props.rows.map((row) => {
    const count = seen.get(row.nickname) ?? 0;
    seen.set(row.nickname, count + 1);
    const participates =
      (!isTrackBased.value || row.track === props.selectedMetricId) && (!passBoard.value || scoreFor(row, props.selectedMetricId) === 1);
    return { row, key: `${row.nickname}#${count}`, participates, rank: row.rank > 0 ? row.rank : null };
  });
});

const decimals = computed(() =>
  Object.fromEntries(
    props.metrics.map((metric) => [metric.id, metricDecimals(props.rows.map((row) => scoreFor(row, metric.id)))])
  )
);

function scoreFor(row: LeaderboardRow, metricId: string) {
  return row.scores.find((score) => score.metric_id === metricId)?.value;
}

function medalClass(rank: number | null) {
  return rank !== null && rank <= 3 ? `board-table__rank--${rank}` : '';
}
</script>

<template>
  <div class="board-table">
    <table class="data-table">
      <thead>
        <tr>
          <th class="board-table__rank-col">排名</th>
          <th>昵称</th>
          <th v-if="isTrackBased" class="board-table__track-col">赛道</th>
          <th
            v-for="metric in metrics"
            :key="metric.id"
            class="is-num board-table__metric-col"
            :class="{ 'is-selected': metric.id === selectedMetricId }"
          >
            {{ metric.name }}<span v-if="metric.id === selectedMetricId && metric.kind !== 'pass'" aria-hidden="true">
              {{ metric.sort === 'asc' ? ' ↑' : ' ↓' }}</span>
          </th>
          <th class="is-num board-table__time-col">{{ passBoard ? '通过时间' : '更新时间' }}</th>
        </tr>
      </thead>
      <TransitionGroup tag="tbody" name="row">
        <tr
          v-for="entry in entries"
          :key="entry.key"
          data-testid="leaderboard-row"
          :class="{
            'board-table__row--current': entry.row.current_user,
            'board-table__row--unranked': !entry.participates
          }"
        >
          <td>
            <span class="board-table__rank" :class="medalClass(entry.rank)">{{ entry.rank ?? '—' }}</span>
          </td>
          <td class="board-table__name">
            <span>{{ entry.row.nickname }}</span>
            <span v-if="entry.row.current_user" class="board-table__me">我</span>
          </td>
          <td v-if="isTrackBased" class="board-table__track">{{ entry.row.track ? metricNames[entry.row.track] ?? entry.row.track : '—' }}</td>
          <td
            v-for="metric in metrics"
            :key="metric.id"
            class="is-num"
            :class="metric.id === selectedMetricId ? 'board-table__score--selected' : 'is-muted'"
          >
            <template v-if="metric.kind === 'pass'">{{ scoreFor(entry.row, metric.id) === 1 ? '✓ 已通过' : '未通过' }}</template>
            <template v-else>
              {{ formatScore(scoreFor(entry.row, metric.id), decimals[metric.id]) }}<span
                v-if="metricUnits[metric.id]"
                class="board-table__unit"
              >{{ metricUnits[metric.id] }}</span>
            </template>
          </td>
          <td class="is-num is-muted board-table__time">{{ passBoard && !entry.participates ? '—' : formatShortTime(entry.row.updated_at) }}</td>
        </tr>
      </TransitionGroup>
    </table>
  </div>
</template>

<style scoped>
.board-table {
  overflow-x: auto;
}

.board-table__rank-col {
  width: 64px;
}

.board-table__track-col {
  width: 120px;
}

.board-table__metric-col {
  width: 136px;
}

.board-table__time-col {
  width: 120px;
}

.data-table th.is-selected {
  color: var(--text);
}

.board-table__rank {
  display: inline-grid;
  place-items: center;
  min-width: 24px;
  height: 24px;
  padding: 0 4px;
  border-radius: 12px;
  color: var(--text-3);
  font-family: var(--font-mono);
  font-size: 12.5px;
  font-weight: 600;
  transition: background-color 300ms ease, color 300ms ease;
}

.board-table__rank--1,
.board-table__rank--2,
.board-table__rank--3 {
  color: #fff;
}

.board-table__rank--1 {
  background: var(--gold);
}

.board-table__rank--2 {
  background: var(--silver);
}

.board-table__rank--3 {
  background: var(--bronze);
}

.board-table__name {
  font-weight: 500;
  white-space: nowrap;
}

.board-table__me {
  display: inline-flex;
  align-items: center;
  height: 18px;
  margin-left: 8px;
  padding: 0 6px;
  border-radius: 4px;
  background: var(--accent);
  color: var(--text-on-accent);
  font-size: 11px;
  font-weight: 600;
  vertical-align: 1px;
}

.board-table__track {
  color: var(--text-2);
  font-size: 13px;
}

.board-table__score--selected {
  font-weight: 600;
}

.board-table__unit {
  margin-left: 2px;
  color: var(--text-3);
  font-weight: 400;
}

.board-table__time {
  font-size: 13px;
  white-space: nowrap;
}

.board-table__row--current {
  background: var(--accent-soft);
}

.data-table tbody tr.board-table__row--current:hover {
  background: var(--accent-soft);
}

.board-table__row--unranked {
  opacity: 0.45;
}

@media (max-width: 720px) {
  .board-table__time-col,
  .board-table__time {
    display: none;
  }

  .board-table__metric-col {
    width: auto;
  }
}
</style>
