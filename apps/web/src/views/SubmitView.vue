<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { RouterLink, useRouter } from 'vue-router';
import SubmitPanel from '../components/submit/SubmitPanel.vue';
import type { LeaderboardLabDetail, QuotaSummary } from '../components/board/types';
import { readAPIError } from '../lib/http';
import { describeSchedule, getLabPhase, getLabSchedule, getLabSubmit } from '../lib/labs';
import { login } from '../lib/session';

const props = defineProps<{
  labId: string;
}>();

const router = useRouter();
const lab = ref<LeaderboardLabDetail | null>(null);
const quota = ref<QuotaSummary | null>(null);
const state = ref<'loading' | 'ready' | 'unauthorized' | 'error'>('loading');
const errorMessage = ref('');

const schedule = computed(() => getLabSchedule(lab.value?.manifest));
const phase = computed(() => getLabPhase(schedule.value));
const submit = computed(() => getLabSubmit(lab.value?.manifest));
const base = computed(() => `/labs/${encodeURIComponent(props.labId)}`);
const cliCommand = computed(() => ['labkit submit', ...submit.value.files].join(' '));
const bonus = computed(() => quota.value?.bonus?.remaining ?? 0);

async function load() {
  state.value = 'loading';
  try {
    const [labResponse, historyResponse] = await Promise.all([
      fetch(`/api/labs/${encodeURIComponent(props.labId)}`),
      fetch(`/api/labs/${encodeURIComponent(props.labId)}/history`, { credentials: 'include' })
    ]);
    if (!labResponse.ok) {
      throw new Error(await readAPIError(labResponse, '实验信息加载失败'));
    }
    lab.value = (await labResponse.json()) as LeaderboardLabDetail;
    if (historyResponse.status === 401) {
      state.value = 'unauthorized';
      return;
    }
    if (!historyResponse.ok) {
      throw new Error(await readAPIError(historyResponse, '提交配额加载失败'));
    }
    quota.value = ((await historyResponse.json()) as { quota?: QuotaSummary }).quota ?? null;
    state.value = 'ready';
  } catch (requestError) {
    errorMessage.value = requestError instanceof Error ? requestError.message : '加载失败';
    state.value = 'error';
  }
}

function onSubmitted(result: { id: string }) {
  void router.push({ path: `${base.value}/history`, query: { submitted: result.id } });
}

watch(() => props.labId, () => void load(), { immediate: true });
</script>

<template>
  <div class="page submit-view" data-testid="page-shell">
    <header class="submit-view__header">
      <nav class="submit-view__crumbs" aria-label="面包屑">
        <RouterLink to="/">实验</RouterLink>
        <span aria-hidden="true">/</span>
        <RouterLink :to="`${base}/board`" class="mono">{{ labId }}</RouterLink>
        <span aria-hidden="true">/</span>
        <span>提交</span>
      </nav>
      <h1 class="page-header__title">提交新版本</h1>
      <p class="page-header__desc">
        {{ lab?.name || labId }}<template v-if="lab"> · {{ describeSchedule(schedule) }}</template>
      </p>
    </header>

    <div v-if="state === 'loading'" class="with-aside" aria-busy="true">
      <div class="skeleton" style="height: 220px" />
      <div class="skeleton" style="height: 220px" />
    </div>

    <p v-else-if="state === 'error'" class="notice notice--danger" role="alert">{{ errorMessage }}</p>

    <section v-else-if="state === 'unauthorized'" class="state">
      <p class="state__title">登录后才能提交</p>
      <p class="state__desc">使用学校账号登录，或在终端里用 <code>labkit submit</code> 提交。</p>
      <button type="button" class="button button--primary" @click="login()">登录</button>
    </section>

    <div v-else class="with-aside">
      <SubmitPanel
        :lab-id="labId"
        :files="submit.files"
        :max-size="submit.maxSize"
        :open="phase === 'open'"
        :quota="quota"
        @submitted="onSubmitted"
      />

      <aside class="panel">
        <div class="submit-view__rules">
          <div class="panel__label">提交须知</div>
          <div class="kv"><span>需要文件</span><span>{{ submit.files.join(', ') }}</span></div>
          <div v-if="submit.maxSize" class="kv"><span>大小限制</span><span>{{ submit.maxSize }}</span></div>
          <div v-if="quota" class="kv"><span>今日剩余</span><span>{{ quota.left }} / {{ quota.daily }} 次</span></div>
          <div v-if="bonus > 0" class="kv"><span>额外次数</span><span>{{ bonus }} 次</span></div>
        </div>
        <div class="panel__divider" />
        <div class="submit-view__rules">
          <div class="panel__label">也可以用命令行</div>
          <code class="submit-view__cli">{{ cliCommand }}</code>
        </div>
        <p class="muted submit-view__note">提交后会跳到「提交记录」，结果出来前无需刷新页面。</p>
      </aside>
    </div>
  </div>
</template>

<style scoped>
.submit-view {
  gap: 32px;
}

.submit-view__header {
  display: grid;
  gap: 6px;
}

.submit-view__crumbs {
  display: flex;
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
