<script setup lang="ts">
import { onMounted, ref } from 'vue';
import { RouterLink } from 'vue-router';
import AdminShell from '../components/admin/AdminShell.vue';
import LabEditDrawer from '../components/admin/LabEditDrawer.vue';
import LabActionsMenu from '../components/admin/LabActionsMenu.vue';
import GradesDrawer from '../components/admin/GradesDrawer.vue';
import QuotaActionDialog from '../components/admin/QuotaActionDialog.vue';
import StatusBadge from '../components/chrome/StatusBadge.vue';
import { authorizedAdminHeaders, readAPIError } from '../lib/admin';
import { formatDate, formatDateTime, getLabDailyQuota, getLabPhase, getLabSchedule } from '../lib/labs';
import type { PublicLab } from '../components/board/types';

type QuotaAction = 'reset-daily' | 'grant-bonus' | 'reset-bonus';

const labs = ref<PublicLab[]>([]);
const loading = ref(true);
const error = ref<string | null>(null);
const drawerLabId = ref<string | null>(null);
const drawerOpen = ref(false);
const dialogLab = ref<PublicLab | null>(null);
const dialogAction = ref<QuotaAction | null>(null);
const gradesLab = ref<PublicLab | null>(null);
const gradesOpen = ref(false);
const flash = ref<string | null>(null);

async function loadLabs() {
  loading.value = true;
  error.value = null;
  try {
    const res = await fetch('/api/labs', { headers: authorizedAdminHeaders() });
    if (!res.ok) throw new Error(await readAPIError(res, '实验列表加载失败'));
    const payload = (await res.json()) as { labs?: PublicLab[] };
    labs.value = payload.labs ?? [];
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

function labPhase(lab: PublicLab) {
  return getLabPhase(getLabSchedule(lab.manifest));
}

function labWindow(lab: PublicLab) {
  const { open, close } = getLabSchedule(lab.manifest);
  return `${formatDate(open)} – ${formatDateTime(close)}`;
}

function onPickAction(lab: PublicLab, action: QuotaAction) {
  dialogLab.value = lab;
  dialogAction.value = action;
}

function openGrades(lab: PublicLab) {
  gradesLab.value = lab;
  gradesOpen.value = true;
}

function onGradesClose() {
  gradesOpen.value = false;
}

function onDialogClose() {
  dialogAction.value = null;
  dialogLab.value = null;
}

function onDialogDone(summary: string) {
  flash.value = summary;
  dialogAction.value = null;
  dialogLab.value = null;
  window.setTimeout(() => {
    if (flash.value === summary) flash.value = null;
  }, 4000);
}

onMounted(() => void loadLabs());
</script>

<template>
  <AdminShell>
    <header class="page-header">
      <div>
        <h1 class="page-header__title">实验管理</h1>
        <p class="page-header__desc">编辑实验配置、查看评测队列、导入与发布成绩、调整提交配额。</p>
      </div>
      <button type="button" class="button button--primary" @click="openEdit(null)">新建实验</button>
    </header>

    <div v-if="loading" class="skeleton" style="height: 180px" aria-busy="true" />
    <p v-else-if="error" class="notice notice--danger" role="alert">{{ error }}</p>
    <section v-else-if="labs.length === 0" class="state">
      <p class="state__title">还没有实验</p>
      <p class="state__desc">点击「新建实验」，填写表单或粘贴 TOML 配置。</p>
    </section>

    <div v-else class="table-wrap" data-testid="admin-labs">
      <table class="data-table admin-labs__table">
        <thead>
          <tr>
            <th>实验</th>
            <th class="admin-labs__status-col">状态</th>
            <th class="admin-labs__window-col">开放时间</th>
            <th class="admin-labs__quota-col">每日次数</th>
            <th class="admin-labs__actions-col"><span class="visually-hidden">操作</span></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="lab in labs" :key="lab.id" class="admin-labs__row">
            <td>
              <div class="admin-labs__name">{{ lab.name }}</div>
              <div class="mono muted admin-labs__id">{{ lab.id }}</div>
            </td>
            <td><StatusBadge :phase="labPhase(lab)" /></td>
            <td class="admin-labs__window">{{ labWindow(lab) }}</td>
            <td class="num admin-labs__quota">{{ getLabDailyQuota(lab.manifest) || '不限' }}</td>
            <td class="admin-labs__actions">
              <button type="button" class="button button--sm button--ghost" @click="openEdit(lab.id)">编辑</button>
              <RouterLink class="button button--sm button--ghost" :to="{ name: 'admin-queue', params: { labID: lab.id } }">队列</RouterLink>
              <button type="button" class="button button--sm button--ghost" @click="openGrades(lab)">成绩</button>
              <LabActionsMenu :lab-id="lab.id" @pick="(action) => onPickAction(lab, action)" />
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
      :lab-id="dialogLab?.id ?? ''"
      :lab-name="dialogLab?.name ?? ''"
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
  width: 240px;
}

.admin-labs__row td {
  height: 60px;
}

.admin-labs__name {
  font-weight: 600;
}

.admin-labs__id {
  font-size: 12.5px;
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
