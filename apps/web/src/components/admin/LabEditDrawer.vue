<script setup lang="ts">
import { ref, watch } from 'vue';
import { parse as parseToml } from 'smol-toml';
import { authorizedAdminHeaders, readAPIError } from '../../lib/admin';

type MetricForm = { ID: string; Name: string; Sort: string; Unit: string };
type ManifestForm = {
  newLabId: string;
  labName: string;
  evalImage: string;
  evalTimeout: number;
  scheduleVisible: string;
  scheduleOpen: string;
  scheduleClose: string;
  quotaDaily: number;
  submitMaxSize: string;
  submitFiles: string[];
  metrics: MetricForm[];
  boardRankBy: string;
  boardPick: boolean;
};

const props = defineProps<{
  labId: string | null;
  open: boolean;
}>();

const emit = defineEmits<{
  (e: 'close'): void;
  (e: 'saved', labId: string): void;
}>();

const loading = ref(false);
const error = ref<string | null>(null);
const saving = ref(false);
const saveError = ref<string | null>(null);
const newFileInput = ref('');
const mode = ref<'form' | 'toml'>('form');
const tomlText = ref('');
const tomlError = ref<string | null>(null);

const newMetric = ref<MetricForm>({ ID: '', Name: '', Sort: 'desc', Unit: '' });

const form = ref<ManifestForm>({
  newLabId: '',
  labName: '',
  evalImage: '',
  evalTimeout: 300,
  scheduleVisible: '',
  scheduleOpen: '',
  scheduleClose: '',
  quotaDaily: 0,
  submitMaxSize: '1MB',
  submitFiles: [],
  metrics: [],
  boardRankBy: '',
  boardPick: false
});

/**
 * A datetime-local input shows and returns wall-clock time in the browser's
 * zone, and datetimeLocalToISO parses it back as local time, so the value
 * shown here must be local too. Formatting it in UTC shifted every saved
 * schedule by the UTC offset.
 */
function isoToDatetimeLocal(iso: string): string {
  if (!iso || iso.startsWith('0001')) return '';
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) {
    throw new Error(`invalid schedule timestamp: ${iso}`);
  }
  const pad = (value: number) => String(value).padStart(2, '0');
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

function datetimeLocalToISO(local: string): string {
  if (!local) return '0001-01-01T00:00:00Z';
  return new Date(local).toISOString();
}

function populateForm(data: Record<string, unknown>) {
  const m = data.manifest as Record<string, unknown> | undefined;
  if (!m) return;
  const lab = m.Lab as Record<string, unknown> | undefined;
  const submit = m.Submit as Record<string, unknown> | undefined;
  const evalSection = m.Eval as Record<string, unknown> | undefined;
  const quota = m.Quota as Record<string, unknown> | undefined;
  const schedule = m.Schedule as Record<string, unknown> | undefined;
  const board = m.Board as Record<string, unknown> | undefined;
  const metrics = (m.Metrics as MetricForm[] | undefined) ?? [];

  form.value = {
    newLabId: '',
    labName: String(lab?.Name ?? ''),
    evalImage: String(evalSection?.Image ?? ''),
    evalTimeout: Number(evalSection?.Timeout ?? 300),
    scheduleVisible: isoToDatetimeLocal(String(schedule?.Visible ?? '')),
    scheduleOpen: isoToDatetimeLocal(String(schedule?.Open ?? '')),
    scheduleClose: isoToDatetimeLocal(String(schedule?.Close ?? '')),
    quotaDaily: Number(quota?.Daily ?? 0),
    submitMaxSize: String(submit?.MaxSize ?? '1MB'),
    submitFiles: (submit?.Files as string[] | undefined) ?? [],
    metrics: metrics.map((m) => ({ ID: m.ID, Name: m.Name, Sort: m.Sort, Unit: m.Unit })),
    boardRankBy: String(board?.RankBy ?? ''),
    boardPick: Boolean(board?.Pick ?? false)
  };
}

function populateFormFromTomlParsed(parsed: Record<string, unknown>) {
  const lab = parsed.lab as Record<string, unknown> | undefined;
  const submit = parsed.submit as Record<string, unknown> | undefined;
  const evalSection = parsed.eval as Record<string, unknown> | undefined;
  const quota = parsed.quota as Record<string, unknown> | undefined;
  const schedule = parsed.schedule as Record<string, unknown> | undefined;
  const board = parsed.board as Record<string, unknown> | undefined;
  const rawMetrics = (parsed.metric as Array<Record<string, unknown>> | undefined) ?? [];

  function toDatetimeLocal(val: unknown): string {
    if (!val) return '';
    if (val instanceof Date) return isoToDatetimeLocal(val.toISOString());
    return isoToDatetimeLocal(String(val));
  }

  form.value = {
    newLabId: String(lab?.id ?? ''),
    labName: String(lab?.name ?? ''),
    evalImage: String(evalSection?.image ?? ''),
    evalTimeout: Number(evalSection?.timeout ?? 300),
    scheduleVisible: toDatetimeLocal(schedule?.visible),
    scheduleOpen: toDatetimeLocal(schedule?.open),
    scheduleClose: toDatetimeLocal(schedule?.close),
    quotaDaily: Number(quota?.daily ?? 0),
    submitMaxSize: String(submit?.max_size ?? '1MB'),
    submitFiles: (submit?.files as string[] | undefined) ?? [],
    metrics: rawMetrics.map((m) => ({
      ID: String(m.id ?? ''),
      Name: String(m.name ?? ''),
      Sort: String(m.sort ?? 'desc'),
      Unit: String(m.unit ?? '')
    })),
    boardRankBy: String(board?.rank_by ?? ''),
    boardPick: Boolean(board?.pick ?? false)
  };
}

function formToToml(f: ManifestForm): string {
  const id = props.labId ?? f.newLabId;
  const lines: string[] = [];

  lines.push('[lab]');
  lines.push(`id = ${tomlStr(id)}`);
  lines.push(`name = ${tomlStr(f.labName)}`);
  lines.push('');

  lines.push('[submit]');
  lines.push(`files = [${f.submitFiles.map(tomlStr).join(', ')}]`);
  lines.push(`max_size = ${tomlStr(f.submitMaxSize)}`);
  lines.push('');

  lines.push('[eval]');
  lines.push(`image = ${tomlStr(f.evalImage)}`);
  lines.push(`timeout = ${f.evalTimeout}`);
  lines.push('');

  lines.push('[quota]');
  lines.push(`daily = ${f.quotaDaily}`);
  lines.push('');

  for (const m of f.metrics) {
    lines.push('[[metric]]');
    lines.push(`id = ${tomlStr(m.ID)}`);
    lines.push(`name = ${tomlStr(m.Name)}`);
    lines.push(`sort = ${tomlStr(m.Sort)}`);
    lines.push(`unit = ${tomlStr(m.Unit)}`);
    lines.push('');
  }

  lines.push('[board]');
  lines.push(`rank_by = ${tomlStr(f.boardRankBy)}`);
  lines.push(`pick = ${f.boardPick}`);
  lines.push('');

  lines.push('[schedule]');
  if (f.scheduleVisible) lines.push(`visible = ${datetimeLocalToISO(f.scheduleVisible)}`);
  if (f.scheduleOpen) lines.push(`open = ${datetimeLocalToISO(f.scheduleOpen)}`);
  if (f.scheduleClose) lines.push(`close = ${datetimeLocalToISO(f.scheduleClose)}`);

  return lines.join('\n').trimEnd() + '\n';
}

function tomlStr(s: string): string {
  return JSON.stringify(s);
}

async function fetchLab(labId: string) {
  loading.value = true;
  error.value = null;
  try {
    const res = await fetch(`/api/admin/labs/${encodeURIComponent(labId)}`, {
      headers: authorizedAdminHeaders()
    });
    if (!res.ok) throw new Error(await readAPIError(res, '实验配置加载失败'));
    const data = await res.json() as Record<string, unknown>;
    populateForm(data);
    tomlText.value = formToToml(form.value);
  } catch (e) {
    error.value = e instanceof Error ? e.message : '实验配置加载失败';
  } finally {
    loading.value = false;
  }
}

watch(
  () => [props.open, props.labId] as const,
  ([open, labId]) => {
    if (!open) return;
    saveError.value = null;
    tomlError.value = null;
    mode.value = 'form';
    if (labId) {
      void fetchLab(labId);
    } else {
      form.value = {
        newLabId: '', labName: '', evalImage: '', evalTimeout: 300,
        scheduleVisible: '', scheduleOpen: '', scheduleClose: '',
        quotaDaily: 0, submitMaxSize: '1MB', submitFiles: [],
        metrics: [], boardRankBy: '', boardPick: false
      };
      tomlText.value = formToToml(form.value);
    }
  },
  { immediate: true }
);

function switchToToml() {
  tomlText.value = formToToml(form.value);
  mode.value = 'toml';
}

function switchToForm() {
  tomlError.value = null;
  try {
    const parsed = parseToml(tomlText.value) as Record<string, unknown>;
    populateFormFromTomlParsed(parsed);
    mode.value = 'form';
  } catch (e) {
    tomlError.value = e instanceof Error ? e.message : 'TOML 格式有误';
  }
}

function addFile() {
  const f = newFileInput.value.trim();
  if (f && !form.value.submitFiles.includes(f)) {
    form.value.submitFiles = [...form.value.submitFiles, f];
  }
  newFileInput.value = '';
}

function removeFile(name: string) {
  form.value.submitFiles = form.value.submitFiles.filter((f) => f !== name);
}

function addMetric() {
  const m = newMetric.value;
  if (!m.ID.trim()) return;
  if (form.value.metrics.some((x) => x.ID === m.ID.trim())) return;
  form.value.metrics = [
    ...form.value.metrics,
    { ID: m.ID.trim(), Name: m.Name.trim() || m.ID.trim(), Sort: m.Sort, Unit: m.Unit.trim() }
  ];
  if (!form.value.boardRankBy) form.value.boardRankBy = m.ID.trim();
  newMetric.value = { ID: '', Name: '', Sort: 'desc', Unit: '' };
}

function removeMetric(index: number) {
  const removed = form.value.metrics[index];
  form.value.metrics = form.value.metrics.filter((_, i) => i !== index);
  if (form.value.boardRankBy === removed.ID) {
    form.value.boardRankBy = form.value.metrics[0]?.ID ?? '';
  }
}

function buildJsonPayload() {
  const f = form.value;
  const id = props.labId ?? f.newLabId;
  return JSON.stringify({
    Lab: { ID: id, Name: f.labName, Tags: {} },
    Submit: { Files: f.submitFiles, MaxSize: f.submitMaxSize },
    Eval: { Image: f.evalImage, Timeout: f.evalTimeout },
    Quota: { Daily: f.quotaDaily, Free: [] },
    Metrics: f.metrics,
    Board: { RankBy: f.boardRankBy, Pick: f.boardPick },
    Schedule: {
      Visible: datetimeLocalToISO(f.scheduleVisible),
      Open: datetimeLocalToISO(f.scheduleOpen),
      Close: datetimeLocalToISO(f.scheduleClose)
    }
  });
}

async function save() {
  saveError.value = '';
  const isNew = !props.labId;
  const body = mode.value === 'toml' ? tomlText.value : buildJsonPayload();
  const contentType = mode.value === 'toml' ? 'text/plain' : 'application/json';
  const url = isNew
    ? '/api/admin/labs'
    : `/api/admin/labs/${encodeURIComponent(props.labId!)}`;
  const method = isNew ? 'POST' : 'PUT';

  saving.value = true;
  try {
    const res = await fetch(url, {
      method,
      headers: authorizedAdminHeaders({ 'Content-Type': contentType }),
      body
    });
    if (!res.ok) throw new Error(await readAPIError(res, '实验保存失败'));
    const data = await res.json() as { id?: string };
    emit('saved', data.id ?? props.labId ?? '');
  } catch (e) {
    saveError.value = e instanceof Error ? e.message : '实验保存失败';
  } finally {
    saving.value = false;
  }
}
</script>

<template>
  <Teleport to="body">
    <Transition name="drawer">
      <div v-if="open" class="overlay" data-testid="lab-edit-drawer" @click.self="emit('close')">
        <aside class="drawer">
          <div class="drawer__head">
            <div>
              <div class="drawer__title">{{ labId ? '编辑实验' : '新建实验' }}</div>
              <div v-if="labId" class="drawer__sub">{{ labId }}</div>
            </div>
            <button type="button" class="button button--ghost button--icon" aria-label="关闭" @click="emit('close')">✕</button>
          </div>

          <!-- Mode tabs -->
          <div class="segmented drawer__tabs" role="tablist" aria-label="编辑方式">
            <button
              type="button"
              class="segmented__item drawer__tab"
              :aria-selected="mode === 'form'"
              @click="mode === 'toml' ? switchToForm() : undefined"
            >表单</button>
            <button
              type="button"
              class="segmented__item drawer__tab"
              :aria-selected="mode === 'toml'"
              @click="mode === 'form' ? switchToToml() : undefined"
            >TOML</button>
          </div>
          <p v-if="tomlError" class="notice notice--danger drawer__toml-error">{{ tomlError }}</p>

          <div v-if="loading" class="drawer__loading">加载中…</div>
          <div v-else-if="error" class="drawer__error">
            {{ error }}
            <button type="button" class="button button--secondary" @click="labId && fetchLab(labId)">重试</button>
          </div>

          <!-- TOML mode -->
          <div v-else-if="mode === 'toml'" class="drawer__body drawer__body--toml">
            <textarea
              v-model="tomlText"
              class="toml-editor"
              spellcheck="false"
              autocorrect="off"
              autocapitalize="off"
            />
          </div>

          <!-- Form mode -->
          <div v-else class="drawer__body">
            <!-- LAB -->
            <div class="form-group">
              <div class="form-group__label">基本信息</div>
              <div class="form-grid form-grid--2">
                <label v-if="!labId" class="field field--stacked" style="grid-column:1/-1">
                  <span>实验 ID <span class="field__required">*</span></span>
                  <input v-model="form.newLabId" type="text" placeholder="例如 perf-p1-edge" />
                </label>
                <label class="field field--stacked" style="grid-column:1/-1">
                  <span>名称</span>
                  <input v-model="form.labName" type="text" />
                </label>
                <label class="field field--stacked">
                  <span>评测镜像</span>
                  <input v-model="form.evalImage" type="text" placeholder="registry/image:tag" />
                </label>
                <label class="field field--stacked">
                  <span>超时（秒）</span>
                  <input v-model.number="form.evalTimeout" type="number" min="1" />
                </label>
              </div>
            </div>

            <!-- SCHEDULE -->
            <div class="form-group">
              <div class="form-group__label">时间安排</div>
              <div class="form-grid form-grid--3">
                <label class="field field--stacked">
                  <span>公开</span>
                  <input v-model="form.scheduleVisible" type="datetime-local" />
                </label>
                <label class="field field--stacked">
                  <span>开放</span>
                  <input v-model="form.scheduleOpen" type="datetime-local" />
                </label>
                <label class="field field--stacked">
                  <span>截止</span>
                  <input v-model="form.scheduleClose" type="datetime-local" />
                </label>
              </div>
            </div>

            <!-- QUOTA & FILES -->
            <div class="form-group">
              <div class="form-group__label">配额与文件</div>
              <div class="form-grid form-grid--2">
                <label class="field field--stacked">
                  <span>每日次数</span>
                  <input v-model.number="form.quotaDaily" type="number" min="0" />
                </label>
                <label class="field field--stacked">
                  <span>大小上限</span>
                  <input v-model="form.submitMaxSize" type="text" placeholder="1MB" />
                </label>
                <div class="field field--stacked" style="grid-column:1/-1">
                  <span>提交文件</span>
                  <div class="tag-list">
                    <span v-for="f in form.submitFiles" :key="f" class="tag">
                      {{ f }}
                      <button type="button" class="tag__remove" @click="removeFile(f)">✕</button>
                    </span>
                    <form class="tag-add" @submit.prevent="addFile">
                      <input v-model="newFileInput" type="text" placeholder="filename.c" class="tag-add__input" />
                      <button type="submit" class="button button--sm tag-add__btn">添加</button>
                    </form>
                  </div>
                </div>
              </div>
            </div>

            <!-- METRICS -->
            <div class="form-group">
              <div class="form-group__label">指标</div>
              <div v-for="(m, i) in form.metrics" :key="m.ID" class="metric-row">
                <span class="metric-row__id">{{ m.ID }}</span>
                <label class="field field--inline">
                  <span>名称</span>
                  <input v-model="form.metrics[i].Name" type="text" />
                </label>
                <label class="field field--inline">
                  <span>排序</span>
                  <select v-model="form.metrics[i].Sort">
                    <option value="asc">越小越好</option>
                    <option value="desc">越大越好</option>
                  </select>
                </label>
                <label class="field field--inline">
                  <span>单位</span>
                  <input v-model="form.metrics[i].Unit" type="text" style="width:60px" />
                </label>
                <button type="button" class="metric-row__remove" @click="removeMetric(i)" title="删除指标" aria-label="删除指标">✕</button>
              </div>

              <!-- Add new metric -->
              <form class="metric-add" @submit.prevent="addMetric">
                <input v-model="newMetric.ID" type="text" placeholder="id" class="metric-add__id" />
                <input v-model="newMetric.Name" type="text" placeholder="名称" class="metric-add__name" />
                <select v-model="newMetric.Sort" class="metric-add__sort">
                  <option value="asc">越小越好</option>
                  <option value="desc">越大越好</option>
                </select>
                <input v-model="newMetric.Unit" type="text" placeholder="单位" class="metric-add__unit" />
                <button type="submit" class="button button--sm metric-add__btn">添加</button>
              </form>
            </div>

            <!-- BOARD -->
            <div class="form-group">
              <div class="form-group__label">排行榜</div>
              <div class="form-grid form-grid--2">
                <label class="field field--stacked">
                  <span>默认排序指标</span>
                  <select v-model="form.boardRankBy">
                    <option v-for="m in form.metrics" :key="m.ID" :value="m.ID">{{ m.ID }}</option>
                  </select>
                </label>
                <label class="field field--stacked">
                  <span>赛道选择</span>
                  <select v-model="form.boardPick">
                    <option :value="false">关闭</option>
                    <option :value="true">开启</option>
                  </select>
                </label>
              </div>
            </div>
          </div>

          <div class="drawer__footer">
            <p v-if="saveError" class="notice notice--danger drawer__save-error">{{ saveError }}</p>
            <div class="drawer__footer-actions">
              <button type="button" class="button button--secondary" @click="emit('close')">取消</button>
              <button
                type="button"
                class="button"
                :disabled="saving || loading"
                @click="save"
              >{{ saving ? '保存中…' : (labId ? '保存修改' : '创建实验') }}</button>
            </div>
          </div>
        </aside>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.drawer__tabs {
  align-self: flex-start;
  margin: 14px 24px 0;
}

.drawer__tab[aria-selected='true'] {
  background: var(--bg);
  box-shadow: 0 1px 2px rgba(0, 0, 0, 0.1);
}

.drawer__toml-error {
  margin: 12px 24px 0;
}

.drawer__loading,
.drawer__error {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 24px;
  color: var(--text-2);
}

.drawer__body {
  display: grid;
  align-content: start;
  gap: 28px;
}

.drawer__body--toml {
  display: flex;
}

.toml-editor {
  flex: 1;
  width: 100%;
  min-height: 480px;
  padding: 12px 14px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius);
  background: var(--bg-subtle);
  color: var(--text);
  font-family: var(--font-mono);
  font-size: 13px;
  line-height: 1.6;
  resize: none;
}

.toml-editor:focus {
  outline: none;
  border-color: var(--accent);
  box-shadow: var(--focus-ring);
}

.form-group {
  display: grid;
  gap: 12px;
}

.form-group__label {
  color: var(--text);
  font-size: 13.5px;
  font-weight: 600;
}

.form-grid {
  display: grid;
  gap: 12px;
}

.form-grid--2 {
  grid-template-columns: repeat(2, minmax(0, 1fr));
}

.form-grid--3 {
  grid-template-columns: repeat(3, minmax(0, 1fr));
}

.field__required {
  color: var(--danger);
}

.tag-list {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}

.tag {
  gap: 4px;
  height: 26px;
  padding: 0 4px 0 8px;
  font-family: var(--font-mono);
}

.tag__remove,
.metric-row__remove {
  border: 0;
  background: none;
  color: var(--text-3);
  cursor: pointer;
}

.tag__remove:hover,
.metric-row__remove:hover {
  color: var(--danger);
}

.tag-add {
  display: flex;
  gap: 6px;
}

.tag-add__input,
.metric-add input,
.metric-add select {
  height: 28px;
  padding: 0 8px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-sm);
  background: var(--bg);
  font-size: 13px;
}

.tag-add__input {
  width: 140px;
}

.metric-row {
  display: grid;
  grid-template-columns: 100px minmax(0, 1fr) 120px 80px 24px;
  align-items: end;
  gap: 10px;
  padding-bottom: 12px;
  border-bottom: 1px solid var(--border);
}

.metric-row__id {
  padding-bottom: 7px;
  font-family: var(--font-mono);
  font-size: 13px;
  font-weight: 600;
}

.field--inline input,
.field--inline select {
  width: 100% !important;
}

.metric-row__remove {
  padding-bottom: 8px;
}

.metric-add {
  display: grid;
  grid-template-columns: 100px minmax(0, 1fr) 120px 80px auto;
  gap: 10px;
}

.drawer__footer {
  flex-wrap: wrap;
}

.drawer__save-error {
  flex-basis: 100%;
}

.drawer__footer-actions {
  display: flex;
  gap: 8px;
}

@media (max-width: 720px) {
  .form-grid--2,
  .form-grid--3 {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
