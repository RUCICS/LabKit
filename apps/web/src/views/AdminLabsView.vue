<script setup lang="ts">
import { onMounted, ref } from 'vue';
import { RouterLink } from 'vue-router';
import AdminShell from '../components/admin/AdminShell.vue';
import LabEditDrawer from '../components/admin/LabEditDrawer.vue';
import LabActionsMenu from '../components/admin/LabActionsMenu.vue';
import GradesDrawer from '../components/admin/GradesDrawer.vue';
import QuotaActionDialog from '../components/admin/QuotaActionDialog.vue';
import StatusBadge from '../components/chrome/StatusBadge.vue';
import { authorizedAdminHeaders, downloadRanking, readAPIError } from '../lib/admin';
import { formatDate, formatDateTime, type Lab, type Problem } from '../lib/labs';

type QuotaAction = 'reset-daily' | 'grant-bonus' | 'reset-bonus';
type ProblemTarget = { lab: Lab; problem: Problem };

const labs = ref<Lab[]>([]);
const loading = ref(true);
const error = ref<string | null>(null);
const drawerLabId = ref<string | null>(null);
const drawerOpen = ref(false);
const dialogTarget = ref<ProblemTarget | null>(null);
const dialogAction = ref<QuotaAction | null>(null);
const gradesLab = ref<Lab | null>(null);
const gradesOpen = ref(false);
const exporting = ref('');
const flash = ref<string | null>(null);

/** Every lab, including those students cannot see yet. */
async function loadLabs() {
  loading.value = true;
  error.value = null;
  try {
    const res = await fetch('/api/admin/labs', { headers: authorizedAdminHeaders() });
    if (!res.ok) throw new Error(await readAPIError(res, '实验列表加载失败'));
    const payload = (await res.json()) as { labs: Lab[] };
    labs.value = payload.labs;
  } catch (e) {
    error.value = e instanceof Error ? e.message : '实验列表加载失败';
  } finally {
    loading.value = false;
  }
}

function openEdit(labId: string | null) {
  drawerLabId.value = labId;
  drawerOpen.value = true;
}

function onDrawerClose() {
  drawerOpen.value = false;
}

async function onDrawerSaved() {
  drawerOpen.value = false;
  await loadLabs();
}

function labWindow(lab: Lab) {
  return `${formatDate(Date.parse(lab.schedule.open))} – ${formatDateTime(Date.parse(lab.schedule.close))}`;
}

/** What a problem changes about the lab schedule, or null when it inherits it. */
function problemWindow(problem: Problem) {
  const { open, close } = problem.schedule_override;
  const parts: string[] = [];
  if (open) parts.push(`开放改为 ${formatDate(Date.parse(open))}`);
  if (close) parts.push(`截止改为 ${formatDate(Date.parse(close))}`);
  return parts.length ? parts.join('，') : null;
}

function onPickAction(target: ProblemTarget, action: QuotaAction) {
  dialogTarget.value = target;
  dialogAction.value = action;
}

function openGrades(lab: Lab) {
  gradesLab.value = lab;
  gradesOpen.value = true;
}

function onGradesClose() {
  gradesOpen.value = false;
}

function onDialogClose() {
  dialogAction.value = null;
  dialogTarget.value = null;
}

function showFlash(summary: string) {
  flash.value = summary;
  window.setTimeout(() => {
    if (flash.value === summary) flash.value = null;
  }, 4000);
}

function onDialogDone(summary: string) {
  dialogAction.value = null;
  dialogTarget.value = null;
  showFlash(summary);
}

async function exportRanking(lab: Lab, problem: Problem) {
  const key = `${lab.id}/${problem.id}`;
  exporting.value = key;
  try {
    await downloadRanking(lab.id, problem.id);
  } catch (e) {
    showFlash(e instanceof Error ? e.message : '排名导出失败');
  } finally {
    if (exporting.value === key) exporting.value = '';
  }
}

onMounted(() => void loadLabs());
</script>

<template>
  <AdminShell>
    <header class="page-header">
      <div>
        <h1 class="page-header__title">实验管理</h1>
        <p class="page-header__desc">配置按实验整份编辑；评测队列、排名导出和提交配额按题目管理；总评按实验导入与发布。</p>
      </div>
      <button type="button" class="button button--primary" @click="openEdit(null)">导入实验</button>
    </header>

    <div v-if="loading" class="skeleton" style="height: 180px" aria-busy="true" />
    <p v-else-if="error" class="notice notice--danger" role="alert">{{ error }}</p>
    <section v-else-if="labs.length === 0" class="state">
      <p class="state__title">还没有实验</p>
      <p class="state__desc">点击「导入实验」，填写表单或粘贴整份 TOML 配置。</p>
    </section>

    <div v-else class="table-wrap" data-testid="admin-labs">
      <table class="data-table admin-labs__table">
        <thead>
          <tr>
            <th>实验 / 题目</th>
            <th class="admin-labs__status-col">状态</th>
            <th class="admin-labs__window-col">开放时间</th>
            <th class="admin-labs__quota-col">每日次数</th>
            <th class="admin-labs__actions-col"><span class="visually-hidden">操作</span></th>
          </tr>
        </thead>
        <tbody v-for="lab in labs" :key="lab.id" class="admin-labs__group" :data-testid="`admin-lab-${lab.id}`">
          <tr class="admin-labs__lab">
            <td>
              <div class="admin-labs__name">{{ lab.name }}</div>
              <div class="mono muted admin-labs__id">
                {{ lab.id }} · {{ lab.problems.length }} 道题<span v-if="!lab.visible" class="admin-labs__hidden">未公开</span>
              </div>
            </td>
            <td><StatusBadge :phase="lab.phase" /></td>
            <td class="admin-labs__window">{{ labWindow(lab) }}</td>
            <td />
            <td class="admin-labs__actions">
              <button type="button" class="button button--sm button--ghost" @click="openEdit(lab.id)">编辑配置</button>
              <button type="button" class="button button--sm button--ghost" @click="openGrades(lab)">总评</button>
            </td>
          </tr>
          <tr
            v-for="problem in lab.problems"
            :key="problem.id"
            class="admin-labs__problem"
            :data-testid="`admin-problem-${lab.id}-${problem.id}`"
          >
            <td>
              <span class="mono admin-labs__pid">{{ problem.id }}</span>{{ problem.name }}
            </td>
            <td><StatusBadge :phase="problem.phase" /></td>
            <td class="admin-labs__window">
              <template v-if="problemWindow(problem)">{{ problemWindow(problem) }}</template>
              <span v-else class="muted">沿用实验</span>
            </td>
            <td class="num admin-labs__quota">{{ problem.quota.daily }}</td>
            <td class="admin-labs__actions">
              <RouterLink
                class="button button--sm button--ghost"
                :to="{ name: 'admin-queue', params: { labID: lab.id, problemID: problem.id } }"
              >
                队列
              </RouterLink>
              <button
                type="button"
                class="button button--sm button--ghost"
                :disabled="exporting === `${lab.id}/${problem.id}`"
                @click="exportRanking(lab, problem)"
              >
                导出排名
              </button>
              <LabActionsMenu :lab-id="lab.id" :problem-id="problem.id" @pick="(action) => onPickAction({ lab, problem }, action)" />
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <Transition name="toast">
      <p v-if="flash" class="admin-labs__flash" role="status" data-testid="admin-labs-flash">{{ flash }}</p>
    </Transition>

    <LabEditDrawer :lab-id="drawerLabId" :open="drawerOpen" @close="onDrawerClose" @saved="onDrawerSaved" />

    <QuotaActionDialog
      :lab-id="dialogTarget?.lab.id ?? ''"
      :problem-id="dialogTarget?.problem.id ?? ''"
      :problem-name="dialogTarget?.problem.name ?? ''"
      :action="dialogAction"
      @close="onDialogClose"
      @done="onDialogDone"
    />

    <GradesDrawer :lab-id="gradesLab?.id ?? null" :lab-name="gradesLab?.name ?? ''" :open="gradesOpen" @close="onGradesClose" />
  </AdminShell>
</template>

<style scoped>
.admin-labs__status-col {
  width: 100px;
}

.admin-labs__window-col {
  width: 220px;
}

.admin-labs__quota-col {
  width: 90px;
}

.admin-labs__actions-col {
  width: 270px;
}

.admin-labs__lab td {
  height: 60px;
}

.admin-labs__problem td {
  height: 46px;
}

/* A lab and its problems read as one group: only the group is ruled off. */
.admin-labs__group tr:not(:last-child) td {
  border-bottom-color: transparent;
}

.admin-labs__name {
  font-weight: 650;
}

.admin-labs__id {
  font-size: 12.5px;
}

.admin-labs__hidden {
  margin-left: 8px;
  padding: 0 6px;
  border: 1px solid var(--border);
  border-radius: 4px;
  color: var(--text-2);
  font-family: var(--font-sans);
  font-size: 12px;
}

.admin-labs__pid {
  display: inline-block;
  width: 72px;
  padding-left: 14px;
  overflow: hidden;
  color: var(--text-3);
  font-size: 12.5px;
  text-overflow: ellipsis;
  vertical-align: bottom;
}

.admin-labs__window {
  color: var(--text-2);
  font-size: 13px;
  white-space: nowrap;
}

.admin-labs__quota {
  color: var(--text-2);
}

.admin-labs__actions {
  text-align: right;
  white-space: nowrap;
}

.admin-labs__actions > * {
  vertical-align: middle;
}

.admin-labs__flash {
  position: fixed;
  left: 50%;
  bottom: 28px;
  z-index: 60;
  transform: translateX(-50%);
  padding: 10px 16px;
  border-radius: var(--radius);
  background: var(--text);
  color: var(--bg);
  font-size: 13.5px;
  box-shadow: var(--shadow-lg);
}

.toast-enter-active,
.toast-leave-active {
  transition: opacity 200ms ease, transform 260ms var(--ease-out);
}

.toast-enter-from,
.toast-leave-to {
  opacity: 0;
  transform: translate(-50%, 8px);
}
</style>
