<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { RouterLink, useRouter } from 'vue-router';
import ProblemSwitcher from '../components/chrome/ProblemSwitcher.vue';
import SubmitPanel from '../components/submit/SubmitPanel.vue';
import type { QuotaSummary } from '../components/board/types';
import { useLab } from '../composables/useLab';
import { readAPIError } from '../lib/http';
import { acceptsSubmissions, describeSchedule, formatDateTime, labPath, problemAPI, problemPath, problemWindow } from '../lib/labs';
import { queueBanner, type QueueSummary } from '../lib/progress';
import { login } from '../lib/session';

const props = defineProps<{
  labId: string;
  problemId: string;
}>();

const router = useRouter();
const { lab, state: labState, error: labError } = useLab(() => props.labId);
const problem = computed(() => lab.value?.problems.find((entry) => entry.id === props.problemId) ?? null);
const quota = ref<QuotaSummary | null>(null);
const quotaState = ref<'loading' | 'ready' | 'unauthorized' | 'error'>('loading');
const quotaError = ref('');

const base = computed(() => problemPath(props.labId, props.problemId));
const bonus = computed(() => quota.value?.bonus?.remaining ?? 0);
const state = computed(() => {
  if (labState.value === 'loading') return 'loading';
  if (labState.value === 'not-found' || (labState.value === 'ready' && !problem.value)) return 'not-found';
  if (labState.value === 'error') return 'error';
  return quotaState.value;
});
const errorMessage = computed(() => (labState.value === 'error' ? labError.value : quotaError.value));

/** The quota comes with the history; a 401 there means the viewer must sign in. */
async function loadQuota() {
  quotaState.value = 'loading';
  try {
    const response = await fetch(`${problemAPI(props.labId, props.problemId)}/history`, { credentials: 'include' });
    if (response.status === 401) {
      quotaState.value = 'unauthorized';
      return;
    }
    if (!response.ok) {
      throw new Error(await readAPIError(response, '提交配额加载失败'));
    }
    quota.value = ((await response.json()) as { quota?: QuotaSummary }).quota ?? null;
    quotaState.value = 'ready';
  } catch (requestError) {
    quotaError.value = requestError instanceof Error ? requestError.message : '加载失败';
    quotaState.value = 'error';
  }
}

/** The queue as it stands, so a student sees the wait before submitting. */
const queue = ref<QueueSummary | null>(null);
async function loadQueue() {
  const response = await fetch('/api/queue');
  if (!response.ok) {
    throw new Error(await readAPIError(response, '评测队列加载失败'));
  }
  queue.value = (await response.json()) as QueueSummary;
}
const banner = computed(() => (queue.value ? queueBanner(queue.value) : ''));

function onSubmitted(result: { id: string }) {
  void router.push({ path: `${base.value}/history`, query: { submitted: result.id } });
}

watch(() => [props.labId, props.problemId] as const, () => void loadQuota(), { immediate: true });
// The banner is a courtesy: when the queue cannot be read, submitting still
// works, so the page goes on without it.
loadQueue().catch(() => {
  queue.value = null;
});
</script>

<template>
  <div class="page submit-view" data-testid="page-shell">
    <header class="submit-view__header">
      <nav class="submit-view__crumbs" aria-label="面包屑">
        <RouterLink to="/">实验</RouterLink>
        <span aria-hidden="true">/</span>
        <RouterLink :to="labPath(labId)">{{ lab?.name || labId }}</RouterLink>
        <span aria-hidden="true">/</span>
        <ProblemSwitcher v-if="lab && problem" :lab="lab" :problem-id="problemId" />
        <RouterLink v-else :to="base" class="mono">{{ problemId }}</RouterLink>
        <span aria-hidden="true">/</span>
        <span>提交</span>
      </nav>
      <h1 class="page-header__title">{{ problem?.phase === 'late' ? '补交' : '提交新版本' }}</h1>
      <p class="page-header__desc">
        <template v-if="lab && problem">
          {{ problem.id }} · {{ problem.name }} · {{ describeSchedule(problem.phase, problemWindow(problem)) }}
        </template>
        <template v-else>&nbsp;</template>
      </p>
    </header>

    <p v-if="state === 'ready' && banner" class="notice submit-view__queue" data-testid="queue-banner">{{ banner }}</p>
    <p v-if="state === 'ready' && problem?.phase === 'late'" class="notice submit-view__queue" data-testid="late-notice">
      这道题已于 {{ formatDateTime(problemWindow(problem).close) }} 截止。现在提交会记为补交：照常评测，但不进入排行榜。
    </p>
    <div v-if="state === 'loading'" class="with-aside" aria-busy="true">
      <div class="skeleton" style="height: 220px" />
      <div class="skeleton" style="height: 220px" />
    </div>

    <section v-else-if="state === 'not-found'" class="state" data-testid="problem-not-found">
      <p class="state__title">题目不存在或尚未公开</p>
      <p class="state__desc">检查一下链接，或回到实验列表。</p>
      <RouterLink to="/" class="button">实验列表</RouterLink>
    </section>

    <p v-else-if="state === 'error'" class="notice notice--danger" role="alert">{{ errorMessage }}</p>

    <section v-else-if="state === 'unauthorized'" class="state">
      <p class="state__title">登录后才能提交</p>
      <p class="state__desc">使用学校账号登录，或在终端里用 <code>labkit submit {{ problemId }}</code> 提交。</p>
      <button type="button" class="button button--primary" @click="login()">登录</button>
    </section>

    <div v-else-if="problem" class="with-aside">
      <SubmitPanel
        :lab-id="labId"
        :problem-id="problemId"
        :files="problem.submit.files"
        :max-size="problem.submit.max_size"
        :open="acceptsSubmissions(problem)"
        :quota="quota"
        @submitted="onSubmitted"
      />

      <aside class="panel">
        <div class="submit-view__rules">
          <div class="panel__label">提交须知</div>
          <div class="kv"><span>需要文件</span><span>{{ problem.submit.files.join(', ') }}</span></div>
          <div class="kv"><span>大小限制</span><span>{{ problem.submit.max_size }}</span></div>
          <div class="kv"><span>评测超时</span><span>{{ problem.eval.timeout }}s</span></div>
          <div v-if="quota" class="kv"><span>今日剩余</span><span>{{ quota.left }} / {{ quota.daily }} 次</span></div>
          <div v-if="bonus > 0" class="kv"><span>额外次数</span><span>{{ bonus }} 次</span></div>
        </div>
        <div class="panel__divider" />
        <div class="submit-view__rules">
          <div class="panel__label">也可以用命令行</div>
          <code class="submit-view__cli">labkit submit {{ problem.id }}</code>
          <RouterLink to="/cli" class="submit-view__install">还没安装？安装命令行工具 →</RouterLink>
        </div>
        <p class="muted submit-view__note">在题目目录里可以省略 <span class="mono">{{ problem.id }}</span>，文件按题目配置自动收集。</p>
        <p class="muted submit-view__note">提交后会跳到「提交记录」，结果出来前无需刷新页面。</p>
      </aside>
    </div>
  </div>
</template>

<style scoped>
.submit-view__queue {
  margin-bottom: 16px;
}

.submit-view {
  gap: 32px;
}

.submit-view__header {
  display: grid;
  gap: 6px;
}

.submit-view__crumbs {
  display: flex;
  align-items: center;
  gap: 6px;
  color: var(--text-3);
  font-size: 13px;
}

.submit-view__crumbs a:hover {
  color: var(--text);
}

.page-header__desc {
  margin-top: 0;
}

.submit-view__rules {
  display: grid;
  gap: 6px;
}

.submit-view__rules .panel__label {
  margin-bottom: 2px;
}

.submit-view__install {
  display: inline-block;
  margin-top: 8px;
  color: var(--accent);
  font-size: 12.5px;
}

.submit-view__cli {
  display: block;
  padding: 10px 12px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--bg);
  font-size: 12.5px;
  overflow-x: auto;
  white-space: nowrap;
}

.submit-view__note {
  font-size: 12.5px;
}
</style>
