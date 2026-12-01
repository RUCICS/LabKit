<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { authorizedAdminHeaders, readAPIError } from '../../lib/admin';
import { previewGradeCsv, type GradeCsvPreview } from '../../lib/csv';

type GradeStatus = {
  lab_id: string;
  total: number;
  published: number;
  unpublished: number;
  last_updated_at?: string;
};

const props = defineProps<{
  labId: string | null;
  labName: string;
  open: boolean;
}>();

const emit = defineEmits<{ (e: 'close'): void }>();

const statusLoading = ref(false);
const statusError = ref<string | null>(null);
const status = ref<GradeStatus | null>(null);

const dragActive = ref(false);
const file = ref<File | null>(null);
const preview = ref<GradeCsvPreview | null>(null);
const previewError = ref<string | null>(null);

const importing = ref(false);
const importError = ref<string | null>(null);
const importResult = ref<string | null>(null);

const publishConfirm = ref(false);
const publishing = ref(false);
const publishError = ref<string | null>(null);

const clearConfirm = ref(false);
const clearing = ref(false);
const clearError = ref<string | null>(null);

const busy = computed(() => importing.value || publishing.value || clearing.value);

function base(): string {
  return `/api/admin/labs/${encodeURIComponent(props.labId ?? '')}/grades`;
}

const missingColumns = computed(() => {
  if (!preview.value) return [] as string[];
  return preview.value.hasStudentId ? [] : ['student_id'];
});

const canImport = computed(
  () =>
    Boolean(file.value) &&
    Boolean(preview.value) &&
    missingColumns.value.length === 0 &&
    (preview.value?.dataRowCount ?? 0) > 0 &&
    !importing.value
);

watch(
  () => [props.open, props.labId] as const,
  ([open]) => {
    if (!open) return;
    resetState();
    void loadStatus();
  },
  { immediate: true }
);

function resetState() {
  statusError.value = null;
  status.value = null;
  dragActive.value = false;
  file.value = null;
  preview.value = null;
  previewError.value = null;
  importError.value = null;
  importResult.value = null;
  publishConfirm.value = false;
  publishError.value = null;
  clearConfirm.value = false;
  clearError.value = null;
}

async function loadStatus() {
  if (!props.labId) return;
  statusLoading.value = true;
  statusError.value = null;
  try {
    const res = await fetch(`${base()}/status`, { headers: authorizedAdminHeaders() });
    if (!res.ok) throw new Error(await readAPIError(res, 'Failed to load grade status.'));
    status.value = (await res.json()) as GradeStatus;
  } catch (e) {
    statusError.value = e instanceof Error ? e.message : 'Failed to load grade status.';
  } finally {
    statusLoading.value = false;
  }
}

async function onFilePicked(picked: File | null) {
  importResult.value = null;
  importError.value = null;
  previewError.value = null;
  preview.value = null;
  file.value = picked;
  if (!picked) return;
  try {
    const text = await readFileText(picked);
    preview.value = previewGradeCsv(text);
  } catch {
    previewError.value = '无法读取该文件。';
    file.value = null;
  }
}

// Blob.text() in modern browsers; FileReader fallback for environments (e.g.
// jsdom) that don't implement it.
function readFileText(target: File): Promise<string> {
  if (typeof target.text === 'function') {
    return target.text();
  }
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result ?? ''));
    reader.onerror = () => reject(reader.error ?? new Error('read failed'));
    reader.readAsText(target);
  });
}

function onInputChange(event: Event) {
  const input = event.target as HTMLInputElement;
  void onFilePicked(input.files?.[0] ?? null);
}

function onDrop(event: DragEvent) {
  dragActive.value = false;
  void onFilePicked(event.dataTransfer?.files?.[0] ?? null);
}

function clearFile() {
  file.value = null;
  preview.value = null;
  previewError.value = null;
}

async function doImport() {
  if (!props.labId || !file.value || !canImport.value) return;
  importing.value = true;
  importError.value = null;
  importResult.value = null;
  try {
    const form = new FormData();
    form.append('file', file.value);
    const res = await fetch(`${base()}/import`, {
      method: 'POST',
      headers: authorizedAdminHeaders(),
      body: form
    });
    if (!res.ok) throw new Error(await readAPIError(res, 'Import failed.'));
    const data = (await res.json()) as { imported?: number };
    importResult.value = `已导入 ${data.imported ?? 0} 条,尚未发布`;
    clearFile();
    await loadStatus();
  } catch (e) {
    importError.value = e instanceof Error ? e.message : 'Import failed.';
  } finally {
    importing.value = false;
  }
}

async function doPublish() {
  if (!props.labId) return;
  publishing.value = true;
  publishError.value = null;
  try {
    const res = await fetch(`${base()}/publish`, { method: 'POST', headers: authorizedAdminHeaders() });
    if (!res.ok) throw new Error(await readAPIError(res, 'Publish failed.'));
    publishConfirm.value = false;
    await loadStatus();
  } catch (e) {
    publishError.value = e instanceof Error ? e.message : 'Publish failed.';
  } finally {
    publishing.value = false;
  }
}

async function doClear() {
  if (!props.labId) return;
  clearing.value = true;
  clearError.value = null;
  try {
    const res = await fetch(base(), { method: 'DELETE', headers: authorizedAdminHeaders() });
    if (!res.ok) throw new Error(await readAPIError(res, 'Clear failed.'));
    clearConfirm.value = false;
    importResult.value = null;
    await loadStatus();
  } catch (e) {
    clearError.value = e instanceof Error ? e.message : 'Clear failed.';
  } finally {
    clearing.value = false;
  }
}

function downloadTemplate() {
  const csv =
    [
      'student_id,track,ratio,perf_score,percentile,board_score,total,remark',
      '2026001,throughput,1.2,85,0.91,14,86.5,',
      '2026002,latency,1.0,70,0.5,10,72,申诉后 +2'
    ].join('\n') + '\n';
  const blob = new Blob([csv], { type: 'text/csv;charset=utf-8' });
  const url = URL.createObjectURL(blob);
  const link = document.createElement('a');
  link.href = url;
  link.download = 'grades-template.csv';
  document.body.appendChild(link);
  link.click();
  link.remove();
  URL.revokeObjectURL(url);
}

function formatUpdated(iso?: string): string {
  if (!iso) return '—';
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return iso;
  return new Intl.DateTimeFormat('zh-CN', { dateStyle: 'medium', timeStyle: 'short' }).format(date);
}

function onClose() {
  if (busy.value) return;
  emit('close');
}
</script>

<template>
  <Teleport to="body">
    <Transition name="drawer">
      <div v-if="open" class="overlay" data-testid="grades-drawer" @click.self="onClose">
        <aside class="drawer">
          <div class="drawer__head">
            <div>
              <div class="drawer__title">成绩管理</div>
              <div class="drawer__sub">{{ labName || labId }} · {{ labId }}</div>
            </div>
            <button type="button" class="button button--ghost button--icon" aria-label="关闭" :disabled="busy" @click="onClose">✕</button>
          </div>

          <div class="drawer__body">
            <!-- STATUS -->
            <section class="section">
              <div class="section__label">当前状态</div>
              <p v-if="statusLoading" class="section__muted">加载中…</p>
              <p v-else-if="statusError" class="section__error">{{ statusError }}</p>
              <template v-else-if="status">
                <div class="stats">
                  <div class="stat">
                    <span class="stat__num" data-testid="grades-total">{{ status.total }}</span>
                    <span class="stat__label">已导入</span>
                  </div>
                  <div class="stat">
                    <span class="stat__num stat__num--ok" data-testid="grades-published">{{ status.published }}</span>
                    <span class="stat__label">已发布</span>
                  </div>
                  <div class="stat">
                    <span class="stat__num stat__num--pending" data-testid="grades-pending">{{ status.unpublished }}</span>
                    <span class="stat__label">待发布</span>
                  </div>
                </div>
                <p class="section__hint">
                  {{ status.total === 0 ? '尚未导入任何成绩。' : `最近更新:${formatUpdated(status.last_updated_at)}` }}
                </p>
              </template>
            </section>

            <!-- UPLOAD -->
            <section class="section">
              <div class="section__label">导入 CSV</div>
              <label
                class="drop"
                :class="{ 'drop--active': dragActive }"
                @dragover.prevent="dragActive = true"
                @dragleave.prevent="dragActive = false"
                @drop.prevent="onDrop"
              >
                <input
                  type="file"
                  accept=".csv,text/csv"
                  class="drop__input"
                  data-testid="grades-file"
                  @change="onInputChange"
                />
                <span class="drop__icon" aria-hidden="true"><svg width="18" height="18" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4"><path d="M8 11V3M4.5 6.5L8 3l3.5 3.5M2.5 11v2.5h11V11" /></svg></span>
                <span class="drop__text">
                  <strong>{{ file ? file.name : '拖入 CSV 或点击选择文件' }}</strong>
                  <span class="drop__sub">按列名匹配,需包含 student_id 列</span>
                </span>
              </label>

              <p v-if="previewError" class="section__error">{{ previewError }}</p>

              <div v-if="preview" class="preview" data-testid="grades-preview">
                <div class="preview__cols">
                  <span
                    v-for="col in preview.columns"
                    :key="col"
                    class="chip"
                    :class="{ 'chip--key': col.toLowerCase() === 'student_id' }"
                  >{{ col }}</span>
                </div>

                <p v-if="missingColumns.length" class="section__error">
                  缺少必需列：{{ missingColumns.join('、') }}
                </p>
                <p v-else class="preview__count">共 {{ preview.dataRowCount }} 行待导入(预览前 {{ preview.rows.length }} 行)</p>

                <div v-if="preview.rows.length" class="preview__table-wrap">
                  <table class="preview__table">
                    <thead>
                      <tr><th v-for="col in preview.columns" :key="col">{{ col }}</th></tr>
                    </thead>
                    <tbody>
                      <tr v-for="(row, ri) in preview.rows" :key="ri">
                        <td v-for="(cell, ci) in preview.columns" :key="ci">{{ row[ci] ?? '' }}</td>
                      </tr>
                    </tbody>
                  </table>
                </div>
              </div>

              <p v-if="importError" class="section__error">{{ importError }}</p>
              <p v-if="importResult" class="section__ok" data-testid="grades-import-result">{{ importResult }}</p>

              <div class="section__actions">
                <button
                  type="button"
                  class="button"
                  :disabled="!canImport"
                  data-testid="grades-import"
                  @click="doImport"
                >{{ importing ? '导入中…' : '导入(不立即发布)' }}</button>
                <button
                  v-if="file"
                  type="button"
                  class="button button--secondary"
                  :disabled="importing"
                  @click="clearFile"
                >移除文件</button>
              </div>
              <p class="section__hint">导入后默认<strong>未发布</strong>,学生看不到;核对无误后再发布。</p>
            </section>

            <!-- PUBLISH -->
            <section v-if="status" class="section">
              <div class="section__label">发布</div>
              <template v-if="status.total === 0">
                <p class="section__muted">导入成绩后可在此发布。</p>
              </template>
              <template v-else-if="status.unpublished === 0">
                <p class="section__ok">全部 {{ status.published }} 条成绩均已发布。</p>
              </template>
              <template v-else>
                <p class="section__hint">有 <strong>{{ status.unpublished }}</strong> 条待发布。发布后学生立即可见。</p>
                <p v-if="publishError" class="section__error">{{ publishError }}</p>
                <div v-if="!publishConfirm" class="section__actions">
                  <button type="button" class="button button--primary" data-testid="grades-publish" @click="publishConfirm = true">
                    发布 {{ status.unpublished }} 条成绩
                  </button>
                </div>
                <div v-else class="confirm">
                  <span class="confirm__text">确认发布?学生将立即看到成绩。</span>
                  <div class="section__actions">
                    <button type="button" class="button button--secondary" :disabled="publishing" @click="publishConfirm = false">取消</button>
                    <button type="button" class="button button--primary" :disabled="publishing" data-testid="grades-publish-confirm" @click="doPublish">
                      {{ publishing ? '发布中…' : '确认发布' }}
                    </button>
                  </div>
                </div>
              </template>
            </section>

            <!-- FORMAT HELP -->
            <details class="help">
              <summary class="help__summary">CSV 格式说明</summary>
              <div class="help__body">
                <p>UTF-8、首行表头、<strong>按列名匹配</strong>(列序随意)。</p>
                <ul class="help__list">
                  <li><code>student_id</code>(必需)— 学号,定位学生</li>
                  <li><code>total</code> / <code>总评</code>(可选)— 作为头条成绩显示</li>
                  <li><code>remark</code> / <code>备注</code>(可选)— 备注</li>
                  <li><strong>其余任意列</strong> — 原样展示给学生,<strong>列名即标签</strong>(可用中文,如「性能分(85%)」)</li>
                </ul>
                <p class="help__note">单元格留空则该项不显示给该学生。平台不理解各 Lab 的算分口径,完全由 CSV 决定展示。</p>
                <button type="button" class="button button--secondary" @click="downloadTemplate">下载模板</button>
              </div>
            </details>

            <!-- DANGER -->
            <section v-if="status && status.total > 0" class="section section--danger">
              <div class="section__label">危险操作</div>
              <p v-if="clearError" class="section__error">{{ clearError }}</p>
              <div v-if="!clearConfirm" class="section__actions">
                <button type="button" class="button button--danger" data-testid="grades-clear" @click="clearConfirm = true">
                  清空本 Lab 全部成绩
                </button>
              </div>
              <div v-else class="confirm">
                <span class="confirm__text">将删除全部 {{ status.total }} 条成绩(含已发布),不可撤销。</span>
                <div class="section__actions">
                  <button type="button" class="button button--secondary" :disabled="clearing" @click="clearConfirm = false">取消</button>
                  <button type="button" class="button button--danger" :disabled="clearing" data-testid="grades-clear-confirm" @click="doClear">
                    {{ clearing ? '清空中…' : '确认清空' }}
                  </button>
                </div>
              </div>
            </section>
          </div>

          <div class="drawer__footer">
            <button type="button" class="button button--secondary" :disabled="busy" @click="onClose">关闭</button>
          </div>
        </aside>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.drawer__body {
  display: grid;
  align-content: start;
  gap: 28px;
}

.section {
  gap: 12px;
}

.section__label {
  font-size: 13.5px;
  font-weight: 600;
}

.section__muted,
.section__hint {
  color: var(--text-3);
  font-size: 13px;
}

.section__hint strong {
  color: var(--text-2);
}

.section__error {
  color: var(--danger);
  font-size: 13px;
}

.section__ok {
  color: var(--success);
  font-size: 13px;
}

.section__actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.stats {
  grid-template-columns: repeat(3, minmax(0, 1fr));
}

.stat__num {
  font-family: var(--font-mono);
  font-size: 22px;
  font-weight: 650;
  font-variant-numeric: tabular-nums;
}

.stat__num--ok {
  color: var(--success);
}

.stat__num--pending {
  color: var(--warning);
}

.stat__label {
  color: var(--text-3);
  font-size: 12.5px;
}

.drop {
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 16px 18px;
  border: 1px dashed var(--border-strong);
  border-radius: var(--radius-lg);
  cursor: pointer;
  transition: border-color 160ms ease, background-color 160ms ease;
}

.drop:hover,
.drop--active {
  border-color: var(--accent);
  background: var(--accent-soft);
}

.drop__input {
  position: absolute;
  width: 1px;
  height: 1px;
  opacity: 0;
}

.drop__icon {
  display: grid;
  place-items: center;
  width: 36px;
  height: 36px;
  flex: 0 0 auto;
  border-radius: var(--radius);
  background: var(--bg-muted);
  color: var(--text-2);
}

.drop__text {
  display: grid;
  font-size: 13.5px;
}

.drop__text strong {
  font-weight: 500;
}

.drop__sub {
  color: var(--text-3);
  font-size: 12.5px;
}

.preview {
  display: grid;
  gap: 10px;
}

.preview__cols {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.chip {
  display: inline-flex;
  align-items: center;
  height: 22px;
  padding: 0 8px;
  border-radius: 999px;
  background: var(--bg-muted);
  color: var(--text-2);
  font-family: var(--font-mono);
  font-size: 12px;
}

.chip--key {
  background: var(--accent-soft);
  color: var(--accent);
}

.preview__count {
  color: var(--text-2);
  font-size: 13px;
}

.preview__table-wrap {
  overflow-x: auto;
  border: 1px solid var(--border);
  border-radius: var(--radius);
}

.preview__table {
  width: 100%;
  border-collapse: collapse;
  font-size: 12.5px;
}

.preview__table th,
.preview__table td {
  padding: 6px 10px;
  border-bottom: 1px solid var(--border);
  text-align: left;
  white-space: nowrap;
}

.preview__table th {
  background: var(--bg-subtle);
  color: var(--text-3);
  font-weight: 500;
}

.preview__table tr:last-child td {
  border-bottom: 0;
}

.confirm {
  display: grid;
  gap: 10px;
  padding: 12px 14px;
  border-radius: var(--radius);
  background: var(--warning-soft);
}

.confirm__text {
  color: var(--warning);
  font-size: 13px;
}

.help {
  border-top: 1px solid var(--border);
  padding-top: 16px;
}

.help__summary {
  color: var(--text-2);
  font-size: 13.5px;
  cursor: pointer;
}

.help__body {
  display: grid;
  gap: 8px;
  margin-top: 10px;
  color: var(--text-2);
  font-size: 13px;
}

.help__list {
  margin: 0;
  padding-left: 18px;
}

.help__note {
  color: var(--text-3);
}

.help__body .button {
  justify-self: start;
}

.section--danger {
  padding: 16px;
  border: 1px solid color-mix(in srgb, var(--danger) 30%, transparent);
  border-radius: var(--radius-lg);
}

.section--danger .section__label {
  color: var(--danger);
}

.section--danger .confirm {
  background: var(--danger-soft);
}

.section--danger .confirm__text {
  color: var(--danger);
}
</style>
