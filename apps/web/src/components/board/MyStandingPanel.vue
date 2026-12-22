<script setup lang="ts">
import { computed } from 'vue';
import { RouterLink } from 'vue-router';
import AnimatedNumber from '../chrome/AnimatedNumber.vue';
import VerdictBadge from '../chrome/VerdictBadge.vue';
import type { LeaderboardMetric, LeaderboardRow, LeaderboardScore, QuotaSummary } from './types';
import { formatScore, formatShortTime, metricDecimals } from '../../lib/labs';
import { login } from '../../lib/session';

export interface LatestSubmission {
  status: string;
  verdict?: string;
  created_at: string;
}

const props = defineProps<{
  /** The viewer's submission history for this problem. */
  historyTo: string;
  signedIn: boolean;
  rows: LeaderboardRow[];
  metric: LeaderboardMetric | null;
  unit: string;
  quota?: QuotaSummary | null;
  latest: LatestSubmission | null;
  /** The viewer's best late result; it holds no place on the board. */
  lateScores?: LeaderboardScore[];
  /** Daily quota only matters while the lab accepts submissions. */
  acceptingSubmissions: boolean;
}>();

const me = computed(() => props.rows.find((row) => row.current_user) ?? null);
const isPass = computed(() => props.metric?.kind === 'pass');
const ranked = computed(() => props.rows.filter((row) => row.rank > 0).length);
const myScore = computed(() =>
  me.value && props.metric ? me.value.scores.find((score) => score.metric_id === props.metric!.id)?.value : undefined
);
const lateScore = computed(() => props.lateScores?.find((score) => score.metric_id === props.metric?.id)?.value);
const decimals = computed(() =>
  props.metric ? metricDecimals(props.rows.map((row) => row.scores.find((score) => score.metric_id === props.metric!.id)?.value)) : 2
);
/** Distance to the row above; the leader instead sees their lead over second place. */
const gap = computed(() => {
  if (!me.value || me.value.rank <= 0 || !props.metric) return null;
  const leading = me.value.rank === 1;
  const otherRank = leading ? 2 : me.value.rank - 1;
  const other = props.rows.find((row) => row.rank === otherRank);
  const otherScore = other?.scores.find((score) => score.metric_id === props.metric!.id)?.value;
  if (typeof otherScore !== 'number' || typeof myScore.value !== 'number') return null;
  return { label: leading ? '领先第 2 名' : `距第 ${otherRank} 名`, value: Math.abs(otherScore - myScore.value) };
});
const quotaPercent = computed(() =>
  props.quota && props.quota.daily > 0 ? Math.round((props.quota.left / props.quota.daily) * 100) : 0
);
const bonus = computed(() => props.quota?.bonus?.remaining ?? 0);
</script>

<template>
  <aside class="panel standing" :class="{ 'standing--signed-in': signedIn }" data-testid="my-standing">
    <template v-if="!signedIn">
      <div class="standing__title">登录后查看你的排名</div>
      <p class="standing__desc">还能看到距上一名的差距和今日剩余提交次数。</p>
      <button type="button" class="button" @click="login()">登录</button>
    </template>

    <template v-else>
      <div>
        <div class="panel__label">{{ isPass ? '通过情况' : '我的排名' }}</div>
        <template v-if="isPass">
          <div v-if="me && myScore === 1" class="standing__rank" data-testid="standing-passed">
            已通过<small v-if="me.rank > 0">第 {{ me.rank }} 个通过</small>
          </div>
          <div v-else-if="me" class="standing__none">未通过</div>
          <div v-else class="standing__none">{{ lateScore === undefined ? '还没有提交' : '没有按时提交的成绩' }}</div>
        </template>
        <div v-else-if="me && me.rank > 0" class="standing__rank num">
          #<AnimatedNumber :value="me.rank" :from="ranked" :duration="700" /><small>/ {{ ranked }}</small>
        </div>
        <div v-else-if="me" class="standing__none">当前指标不是你的赛道</div>
        <div v-else class="standing__none">还没有上榜</div>
      </div>

      <div v-if="me && metric && !isPass" class="standing__rows">
        <div class="kv">
          <span>我的 {{ metric.name }}</span>
          <span>{{ formatScore(myScore, decimals) }}{{ unit }}</span>
        </div>
        <div v-if="gap" class="kv">
          <span>{{ gap.label }}</span>
          <span>{{ formatScore(gap.value, decimals) }}{{ unit }}</span>
        </div>
      </div>

      <div v-if="lateScore !== undefined" class="kv" data-testid="late-score">
        <span>补交成绩</span>
        <span>{{ isPass ? (lateScore === 1 ? '已通过' : '未通过') : `${formatScore(lateScore, metricDecimals([lateScore]))}${unit}` }}</span>
      </div>

      <div v-if="latest" class="kv">
        <span>最近一次</span>
        <span class="standing__latest">
          <VerdictBadge :value="latest.verdict || latest.status" />
          <span class="standing__time">{{ formatShortTime(latest.created_at) }}</span>
        </span>
      </div>

      <template v-if="quota && acceptingSubmissions">
        <div class="panel__divider" />
        <div class="standing__rows">
          <div class="kv">
            <span>今日剩余提交</span>
            <span>{{ quota.left }} / {{ quota.daily }}</span>
          </div>
          <div class="meter"><div class="meter__fill" :style="{ width: `${quotaPercent}%` }" /></div>
          <div v-if="bonus > 0" class="panel__label">另有 {{ bonus }} 次额外次数</div>
          <div class="panel__label">每天 {{ quota.reset_hint }} 重置</div>
        </div>
      </template>

      <RouterLink :to="historyTo" class="standing__link">查看提交记录 →</RouterLink>
    </template>
  </aside>
</template>

<style scoped>
.standing {
  position: sticky;
  top: calc(var(--nav-height) + 24px);
}

.standing__title {
  font-size: 15px;
  font-weight: 600;
}

.standing__desc {
  margin-top: -10px;
  color: var(--text-2);
  font-size: 13px;
}

.standing__rank {
  font-size: 36px;
  font-weight: 650;
  line-height: 1.2;
  letter-spacing: -0.02em;
}

.standing__rank small {
  margin-left: 6px;
  color: var(--text-3);
  font-size: 14px;
  font-weight: 400;
  letter-spacing: 0;
}

.standing__none {
  margin-top: 4px;
  color: var(--text-2);
  font-size: 15px;
  font-weight: 500;
}

.standing__rows {
  display: grid;
  gap: 8px;
}

.standing__rows .panel__label + .panel__label {
  margin-top: -6px;
}

.standing__latest {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-family: var(--font-sans) !important;
  font-weight: 400 !important;
}

.standing__time {
  color: var(--text-3);
  font-size: 12.5px;
}

.standing__link {
  color: var(--accent);
  font-size: 13.5px;
  font-weight: 500;
}

.standing__link:hover {
  color: var(--accent-hover);
}

@media (max-width: 720px) {
  .standing {
    position: static;
  }

  /* Phones: rank on the left, the key numbers beside it, no extras. */
  .standing--signed-in {
    grid-template-columns: auto minmax(0, 1fr);
    align-items: center;
    column-gap: 24px;
    row-gap: 6px;
    padding: 16px;
  }

  .standing--signed-in > :first-child {
    grid-row: span 3;
  }

  .standing--signed-in > :not(:first-child) {
    grid-column: 2;
  }

  .standing--signed-in .standing__rank {
    font-size: 30px;
  }

  .standing--signed-in .panel__divider,
  .standing--signed-in .meter,
  .standing--signed-in .standing__rows .panel__label,
  .standing--signed-in .standing__link {
    display: none;
  }

  .standing--signed-in .standing__rows {
    gap: 6px;
  }
}
</style>
