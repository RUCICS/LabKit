<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue';
import AdminShell from '../components/admin/AdminShell.vue';
import VerdictBadge from '../components/chrome/VerdictBadge.vue';
import { formatShortTime } from '../lib/labs';
import {
  authorizedAdminHeaders,
  fileNameFromDisposition,
  readAPIError
} from '../lib/admin';

type QueueJob = {
  id: string;
  submission_id: string;
  user_id: number;
  status: string;
  attempts: number;
  available_at: string;
  worker_id?: string;
  last_error?: string;
  started_at?: string;
  finished_at?: string;
  created_at: string;
  updated_at: string;
};

type QueueStatus = {
  lab_id: string;
  jobs: QueueJob[];
};

const props = defineProps<{
  labId?: string;
}>();

const queue = ref<QueueStatus | null>(null);
const loading = ref(true);
const error = ref<string | null>(null);
const actionBusy = ref<'reeval' | 'export' | ''>('');
const actionError = ref<string | null>(null);
const actionNotice = ref<string | null>(null);
let requestSeq = 0;

const resolvedLabId = computed(() => props.labId ?? labIdFromPath(window.location.pathname));
const queueStats = computed(() => {
  const jobs = queue.value?.jobs ?? [];
  return {
    total: jobs.length,
    running: jobs.filter((job) => job.status === 'running').length,
    queued: jobs.filter((job) => job.status === 'queued').length
  };
});

function labIdFromPath(pathname: string) {
  const match = pathname.match(/\/admin\/labs\/([^/]+)\/queue/);
  return match?.[1] ?? '';
}

function formatTime(value: string) {
  return formatShortTime(value);
}

async function loadQueue() {
  const requestId = ++requestSeq;
  const labId = resolvedLabId.value;
  loading.value = true;
  error.value = null;
  queue.value = null;

  if (!labId) {
    error.value = '缺少实验 ID。';
    loading.value = false;
    return;
  }

  try {
    const response = await fetch(`/api/admin/labs/${encodeURIComponent(labId)}/queue`, {
      headers: authorizedAdminHeaders()
    });
    if (requestId !== requestSeq) {
      return;
    }
    if (!response.ok) {
      throw new Error(await readAPIError(response, `队列加载失败（${response.status}）`));
    }
    queue.value = (await response.json()) as QueueStatus;
  } catch (requestError) {
    if (requestId !== requestSeq) {
      return;
    }
    error.value = requestError instanceof Error ? requestError.message : '队列加载失败';
  } finally {
    if (requestId === requestSeq) {
      loading.value = false;
    }
  }
}

async function triggerReevaluation() {
  if (!resolvedLabId.value) {
    return;
  }
  actionBusy.value = 'reeval';
  actionError.value = null;
  actionNotice.value = null;
  try {
    const response = await fetch(`/api/admin/labs/${encodeURIComponent(resolvedLabId.value)}/reeval`, {
      method: 'POST',
      headers: authorizedAdminHeaders()
    });
    if (!response.ok) {
      throw new Error(await readAPIError(response, '重新评测提交失败'));
    }
    const payload = (await response.json()) as { jobs_created?: number };
    const count = payload.jobs_created ?? 0;
    actionNotice.value = `已加入 ${count} 个重新评测任务。`;
    await loadQueue();
  } catch (requestError) {
    actionError.value =
      requestError instanceof Error ? requestError.message : '重新评测提交失败';
  } finally {
    actionBusy.value = '';
  }
}

async function exportGrades() {
  if (!resolvedLabId.value) {
    return;
  }
  actionBusy.value = 'export';
  actionError.value = null;
  actionNotice.value = null;
  try {
    const response = await fetch(`/api/admin/labs/${encodeURIComponent(resolvedLabId.value)}/grades`, {
      headers: authorizedAdminHeaders()
    });
    if (!response.ok) {
      throw new Error(await readAPIError(response, '成绩导出失败'));
    }
    const blob = await response.blob();
    const objectURL = URL.createObjectURL(blob);
    const link = document.createElement('a');
    link.href = objectURL;
    link.download = fileNameFromDisposition(
      response.headers.get('Content-Disposition'),
      `${resolvedLabId.value}-grades.csv`
    );
    document.body.appendChild(link);
    link.click();
    link.remove();
    URL.revokeObjectURL(objectURL);
    actionNotice.value = '成绩已导出。';
  } catch (requestError) {
    actionError.value =
      requestError instanceof Error ? requestError.message : '成绩导出失败';
  } finally {
    actionBusy.value = '';
  }
}

watch(
  () => resolvedLabId.value,
  () => {
    void loadQueue();
  }
);

onMounted(() => {
  void loadQueue();
});
</script>

<template>
  <AdminShell>
    <template #crumbs>
      <span aria-hidden="true">/</span>
      <span class="mono">{{ resolvedLabId }}</span>
      <span aria-hidden="true">/</span>
      <span aria-current="page">评测队列</span>
    </template>

    <div class="admin-queue" data-testid="admin-queue">
      <header class="page-header">
        <div>
          <h1 class="page-header__title">评测队列</h1>
          <p class="page-header__desc">
            <span class="mono">{{ resolvedLabId }}</span>
            <template v-if="queue"> · 最近 {{ queueStats.total }} 个任务 · {{ queueStats.running }} 个运行中 · {{ queueStats.queued }} 个排队中</template>
          </p>
        </div>
        <div class="page-header__actions">
          <button type="button" class="button button--ghost" :disabled="loading" @click="loadQueue">刷新</button>
          <button type="button" class="button" :disabled="actionBusy !== ''" @click="exportGrades">
            {{ actionBusy === 'export' ? '导出中…' : '导出排行 CSV' }}
          </button>
          <button type="button" class="button button--primary" :disabled="actionBusy !== ''" @click="triggerReevaluation">
            {{ actionBusy === 'reeval' ? '提交中…' : '全部重新评测' }}
          </button>
        </div>
      </header>

      <Transition name="fade">
        <p v-if="actionError" class="notice notice--danger" role="alert">{{ actionError }}</p>
        <p v-else-if="actionNotice" class="notice notice--success" role="status">{{ actionNotice }}</p>
      </Transition>

      <div v-if="loading" class="skeleton" style="height: 220px" aria-busy="true" />
      <p v-else-if="error" class="notice notice--danger" role="alert">{{ error }}</p>
      <section v-else-if="!queue || queue.jobs.length === 0" class="state">
        <p class="state__title">最近没有评测任务</p>
      </section>

      <div v-else class="table-wrap">
        <table class="data-table admin-queue__table" aria-label="评测任务">
          <thead>
            <tr>
              <th>状态</th>
              <th>任务</th>
              <th>提交</th>
              <th class="is-num">用户</th>
              <th class="is-num">尝试</th>
              <th>Worker</th>
              <th class="is-num">可执行于</th>
              <th class="is-num">更新于</th>
            </tr>
          </thead>
          <tbody>
            <template v-for="job in queue.jobs" :key="job.id">
              <tr :data-testid="`queue-row-${job.id}`">
                <td><VerdictBadge :value="job.status" /></td>
                <td class="mono admin-queue__id" :title="job.id">{{ job.id }}</td>
                <td class="mono admin-queue__id" :title="job.submission_id">{{ job.submission_id }}</td>
                <td class="is-num">{{ job.user_id }}</td>
                <td class="is-num">{{ job.attempts }}</td>
                <td class="mono admin-queue__muted">{{ job.worker_id || '—' }}</td>
                <td class="is-num is-muted">{{ formatTime(job.available_at) }}</td>
                <td class="is-num is-muted">{{ formatTime(job.updated_at) }}</td>
              </tr>
              <tr v-if="job.last_error" class="admin-queue__error-row">
                <td colspan="8">
                  <details class="admin-queue__error" :data-testid="`job-${job.id}-error`">
                    <summary>最近一次错误</summary>
                    <pre>{{ job.last_error }}</pre>
                  </details>
                </td>
              </tr>
            </template>
          </tbody>
        </table>
      </div>
    </div>
  </AdminShell>
</template>

<style scoped>
.admin-queue {
  display: grid;
  gap: 24px;
}

.admin-queue__id {
  max-width: 160px;
  overflow: hidden;
  color: var(--text-2);
  font-size: 12.5px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.admin-queue__muted {
  color: var(--text-3);
  font-size: 12.5px;
}

.admin-queue__error-row td {
  height: auto;
  padding-top: 0;
  padding-bottom: 10px;
}

.admin-queue__table tbody tr:has(+ .admin-queue__error-row) td {
  border-bottom: 0;
}

.admin-queue__error summary {
  color: var(--danger);
  font-size: 12.5px;
  cursor: pointer;
}

.admin-queue__error pre {
  margin: 8px 0 0;
  padding: 10px 12px;
  border-radius: var(--radius);
  background: var(--danger-soft);
  color: var(--danger);
  font-size: 12px;
  white-space: pre-wrap;
}
</style>
