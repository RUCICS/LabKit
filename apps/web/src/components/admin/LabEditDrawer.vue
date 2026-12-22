<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import SegmentedControl from '../chrome/SegmentedControl.vue';
import { authorizedAdminHeaders, readAPIError } from '../../lib/admin';
import {
  blankManifest,
  blankProblem,
  manifestFromToml,
  manifestToJSON,
  manifestToToml,
  type AdminLabManifest,
  type LabManifest,
  type ManifestProblem
} from '../../lib/manifest';

type Mode = 'form' | 'toml';
type ScheduleMode = 'inherit' | 'custom';
/** Editor state of one problem group, kept apart from the manifest that is sent. */
type ProblemUI = { key: number; expanded: boolean; schedule: ScheduleMode };

const props = defineProps<{
  /** The lab to edit, or null to import a new one. */
  labId: string | null;
  open: boolean;
}>();

const emit = defineEmits<{
  (e: 'close'): void;
  (e: 'saved', labId: string): void;
}>();

const MODES: Array<{ value: Mode; label: string }> = [
  { value: 'form', label: '表单' },
  { value: 'toml', label: 'TOML' }
];
const SCHEDULE_MODES: Array<{ value: ScheduleMode; label: string }> = [
  { value: 'inherit', label: '沿用实验' },
  { value: 'custom', label: '单独设置' }
];

/** Messages for the update rejections whose API text alone lacks context. */
const SAVE_ERRORS: Record<string, string> = {
  structural_update_rejected: '已有题目的提交文件、大小限制和指标不能修改',
  problem_has_submissions: '已有提交的题目不能删除',
  invalid_manifest: '配置有误'
};

const loading = ref(false);
const loadError = ref<string | null>(null);
const saving = ref(false);
const saveError = ref<string | null>(null);
const mode = ref<Mode>('form');
const form = ref<LabManifest>(blankManifest());
const problemUI = ref<ProblemUI[]>([]);
const tomlText = ref('');
const tomlError = ref<string | null>(null);
let nextKey = 0;
/** Only the latest manifest request may fill the form. */
let requestSeq = 0;

const title = computed(() => (props.labId ? form.value.lab.name || props.labId : '导入实验'));

function uiFor(problem: ManifestProblem, expanded: boolean): ProblemUI {
  return { key: nextKey++, expanded, schedule: Object.keys(problem.schedule).length > 0 ? 'custom' : 'inherit' };
}

function setManifest(manifest: LabManifest, expandFirst: boolean) {
  form.value = manifest;
  problemUI.value = manifest.problems.map((problem, index) => uiFor(problem, expandFirst && index === 0));
}

/**
 * datetime-local shows and returns wall-clock time in the browser's zone;
 * the manifest holds RFC 3339 times. Unedited values are never converted,
 * so they keep the offset they were written with.
 */
function toLocalInput(iso: string | undefined) {
  if (!iso) return '';
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) {
    throw new Error(`invalid manifest time: ${iso}`);
  }
  const pad = (value: number) => String(value).padStart(2, '0');
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

function fromLocalInput(event: Event) {
  const local = (event.target as HTMLInputElement).value;
  return local ? new Date(local).toISOString() : '';
}

function setProblemTime(problem: ManifestProblem, key: 'open' | 'close' | 'late_close', event: Event) {
  const value = fromLocalInput(event);
  const next = { ...problem.schedule };
  if (value) next[key] = value;
  else delete next[key];
  problem.schedule = next;
}

/** Empty removes the late window instead of saving an empty time. */
function setLabLateClose(event: Event) {
  const { late_close: _, ...rest } = form.value.schedule;
  const value = fromLocalInput(event);
  form.value.schedule = value ? { ...rest, late_close: value } : rest;
}

function shortTime(iso: string) {
  return toLocalInput(iso).slice(5).replace('T', ' ');
}

function splitList(event: Event) {
  return (event.target as HTMLInputElement).value
    .split(',')
    .map((item) => item.trim())
    .filter(Boolean);
}

function overrideTag(problem: ManifestProblem) {
  const { open, close, late_close: lateClose } = problem.schedule;
  const parts = [open && '开放', close && '截止', lateClose && '补交'].filter(Boolean);
  return parts.length ? `${parts.join('与')}单独设置` : '';
}

function setScheduleMode(index: number, next: ScheduleMode) {
  problemUI.value[index].schedule = next;
  if (next === 'inherit') {
    form.value.problems[index].schedule = {};
  }
}

function addProblem() {
  const problem = blankProblem();
  form.value.problems.push(problem);
  problemUI.value.push(uiFor(problem, true));
}

function removeProblem(index: number) {
  form.value.problems.splice(index, 1);
  problemUI.value.splice(index, 1);
}

function addMetric(problem: ManifestProblem) {
  problem.metrics.push({ id: '', name: '', sort: 'desc', unit: '' });
}

function removeMetric(problem: ManifestProblem, index: number) {
  const [removed] = problem.metrics.splice(index, 1);
  if (problem.board.rank_by === removed.id) {
    problem.board.rank_by = problem.metrics[0]?.id ?? '';
  }
}

async function fetchLab(labId: string) {
  const requestId = ++requestSeq;
  loading.value = true;
  loadError.value = null;
  try {
    const res = await fetch(`/api/admin/labs/${encodeURIComponent(labId)}`, { headers: authorizedAdminHeaders() });
    if (!res.ok) throw new Error(await readAPIError(res, '实验配置加载失败'));
    const data = (await res.json()) as AdminLabManifest;
    if (requestId !== requestSeq) return;
    setManifest(data.manifest, false);
  } catch (e) {
    if (requestId !== requestSeq) return;
    loadError.value = e instanceof Error ? e.message : '实验配置加载失败';
  } finally {
    if (requestId === requestSeq) loading.value = false;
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
      // Drop whatever an earlier lab's load left behind.
      requestSeq++;
      loading.value = false;
      loadError.value = null;
      setManifest(blankManifest(), true);
    }
  },
  { immediate: true }
);

function switchMode(next: Mode) {
  tomlError.value = null;
  if (next === 'toml') {
    try {
      tomlText.value = manifestToToml(form.value);
    } catch (e) {
      tomlError.value = e instanceof Error ? e.message : '无法生成 TOML';
      return;
    }
    mode.value = 'toml';
    return;
  }
  try {
    setManifest(manifestFromToml(tomlText.value), false);
    mode.value = 'form';
  } catch (e) {
    tomlError.value = e instanceof Error ? e.message : 'TOML 格式有误';
  }
}

async function readSaveError(res: Response) {
  try {
    const payload = (await res.json()) as { error?: { code?: string; message?: string } };
    const message = payload.error?.message?.trim() ?? '';
    const context = payload.error?.code ? SAVE_ERRORS[payload.error.code] : undefined;
    if (context) return message ? `${context}：${message}` : context;
    if (message) return message;
  } catch {
    // Not JSON; fall through to the status line.
  }
  return `实验保存失败（${res.status}）`;
}

/** The whole lab is saved at once: JSON from the form, or the TOML text as written. */
async function save() {
  saveError.value = null;
  const isNew = !props.labId;
  const toml = mode.value === 'toml';
  saving.value = true;
  try {
    const res = await fetch(isNew ? '/api/admin/labs' : `/api/admin/labs/${encodeURIComponent(props.labId!)}`, {
      method: isNew ? 'POST' : 'PUT',
      headers: authorizedAdminHeaders({ 'Content-Type': toml ? 'text/plain' : 'application/json' }),
      body: toml ? tomlText.value : manifestToJSON(form.value)
    });
    if (!res.ok) throw new Error(await readSaveError(res));
    const data = (await res.json()) as { id: string };
    emit('saved', data.id);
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
              <div class="drawer__sub">{{ labId ? '编辑实验' : '整份导入，或逐项填写' }}</div>
              <div class="drawer__title">{{ title }}</div>
            </div>
            <div class="edit__head-actions">
              <SegmentedControl :options="MODES" :model-value="mode" label="编辑方式" @update:model-value="switchMode" />
              <button type="button" class="button button--ghost button--icon" aria-label="关闭" @click="emit('close')">✕</button>
            </div>
          </div>
          <p v-if="tomlError" class="notice notice--danger edit__toml-error" role="alert" data-testid="toml-error">{{ tomlError }}</p>

          <div v-if="loading" class="edit__status">加载中…</div>
          <div v-else-if="loadError" class="edit__status">
            {{ loadError }}
            <button type="button" class="button button--secondary" @click="labId && fetchLab(labId)">重试</button>
          </div>

          <div v-else-if="mode === 'toml'" class="drawer__body edit__body--toml">
            <textarea
              v-model="tomlText"
              class="edit__toml"
              aria-label="TOML 配置"
              data-testid="toml-editor"
              spellcheck="false"
              autocorrect="off"
              autocapitalize="off"
            />
          </div>

          <div v-else class="drawer__body edit__body">
            <section class="edit__section">
              <p class="edit__section-title">基本信息</p>
              <div class="edit__grid edit__grid--2">
                <label class="field">
                  <span>实验 ID</span>
                  <input v-model="form.lab.id" class="mono" type="text" :disabled="labId !== null" placeholder="perflab" data-testid="lab-id" />
                </label>
                <label class="field">
                  <span>名称</span>
                  <input v-model="form.lab.name" type="text" data-testid="lab-name" />
                </label>
              </div>
              <label class="field">
                <span>说明 <small class="muted">Markdown，显示在实验概览</small></span>
                <textarea v-model="form.lab.description" rows="4" />
              </label>
            </section>

            <section class="edit__section">
              <p class="edit__section-title">默认时间 <small class="muted">题目未单独设置时沿用</small></p>
              <div class="edit__grid edit__grid--2">
                <label class="field">
                  <span>可见</span>
                  <input type="datetime-local" :value="toLocalInput(form.schedule.visible)" @change="form.schedule.visible = fromLocalInput($event)" />
                </label>
                <label class="field">
                  <span>开放</span>
                  <input type="datetime-local" :value="toLocalInput(form.schedule.open)" @change="form.schedule.open = fromLocalInput($event)" />
                </label>
                <label class="field">
                  <span>截止</span>
                  <input type="datetime-local" :value="toLocalInput(form.schedule.close)" @change="form.schedule.close = fromLocalInput($event)" />
                </label>
                <label class="field">
                  <span>补交截止 <small class="muted">留空不接受补交</small></span>
                  <input type="datetime-local" :value="toLocalInput(form.schedule.late_close)" data-testid="lab-late-close" @change="setLabLateClose" />
                </label>
              </div>
            </section>

            <section class="edit__section">
              <p class="edit__section-title">题目 <small class="muted">{{ form.problems.length }} 道</small></p>
              <div
                v-for="(problem, index) in form.problems"
                :key="problemUI[index].key"
                class="group"
                :class="{ 'group--open': problemUI[index].expanded }"
                data-testid="problem-group"
              >
                <button
                  type="button"
                  class="group__head"
                  :aria-expanded="problemUI[index].expanded"
                  @click="problemUI[index].expanded = !problemUI[index].expanded"
                >
                  <svg class="chevron" :class="{ 'chevron--open': problemUI[index].expanded }" width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" aria-hidden="true"><path d="M3 6l5 5 5-5" /></svg>
                  <span class="mono group__id">{{ problem.id || '新题目' }}</span>
                  <b class="group__name">{{ problem.name }}</b>
                  <span v-if="overrideTag(problem)" class="tag group__tag">{{ overrideTag(problem) }}</span>
                </button>
                <div class="expand" :class="{ 'expand--open': problemUI[index].expanded }">
                  <div class="expand__inner">
                    <div class="group__body">
                      <div class="edit__grid edit__grid--2">
                        <label class="field">
                          <span>题目 ID</span>
                          <input v-model="problem.id" class="mono" type="text" placeholder="p1" data-testid="problem-id" />
                        </label>
                        <label class="field">
                          <span>名称</span>
                          <input v-model="problem.name" type="text" data-testid="problem-name" />
                        </label>
                      </div>
                      <label class="field">
                        <span>说明 <small class="muted">Markdown，显示在「题目说明」</small></span>
                        <textarea v-model="problem.description" rows="5" />
                      </label>
                      <div class="edit__grid edit__grid--2">
                        <label class="field">
                          <span>提交文件 <small class="muted">逗号分隔</small></span>
                          <input class="mono" type="text" :value="problem.submit.files.join(', ')" placeholder="kernel.c" @change="problem.submit.files = splitList($event)" />
                        </label>
                        <label class="field">
                          <span>大小限制</span>
                          <input v-model="problem.submit.max_size" class="mono" type="text" placeholder="1MB" />
                        </label>
                        <label class="field">
                          <span>评测镜像</span>
                          <input v-model="problem.eval.image" class="mono" type="text" placeholder="registry/image:tag" />
                        </label>
                        <label class="field">
                          <span>超时（秒）</span>
                          <input v-model.number="problem.eval.timeout" class="mono" type="number" min="1" />
                        </label>
                        <label class="field">
                          <span>每日次数</span>
                          <input v-model.number="problem.quota.daily" class="mono" type="number" min="1" data-testid="problem-daily" />
                        </label>
                        <label class="field">
                          <span>不计次的结果 <small class="muted">逗号分隔</small></span>
                          <input class="mono" type="text" :value="problem.quota.free.join(', ')" placeholder="build_failed" @change="problem.quota.free = splitList($event)" />
                        </label>
                      </div>

                      <div class="field">
                        <span>指标</span>
                        <div v-for="(metric, metricIndex) in problem.metrics" :key="metricIndex" class="metric">
                          <input v-model="metric.id" class="mono" type="text" placeholder="id" aria-label="指标 ID" />
                          <input v-model="metric.name" type="text" placeholder="名称" aria-label="指标名称" />
                          <select v-model="metric.sort" aria-label="排序">
                            <option value="desc">越大越好</option>
                            <option value="asc">越小越好</option>
                          </select>
                          <input v-model="metric.unit" class="mono" type="text" placeholder="单位" aria-label="单位" />
                          <button type="button" class="button button--sm button--ghost button--icon" aria-label="删除指标" @click="removeMetric(problem, metricIndex)">✕</button>
                        </div>
                        <button type="button" class="edit__add" @click="addMetric(problem)">+ 添加指标</button>
                      </div>

                      <div class="edit__grid edit__grid--2">
                        <label class="field">
                          <span>默认排序指标</span>
                          <select v-model="problem.board.rank_by">
                            <option v-for="metric in problem.metrics.filter((entry) => entry.id)" :key="metric.id" :value="metric.id">{{ metric.id }}</option>
                          </select>
                        </label>
                        <label class="field">
                          <span>赛道选择</span>
                          <select v-model="problem.board.pick">
                            <option :value="false">关闭</option>
                            <option :value="true">开启</option>
                          </select>
                        </label>
                      </div>

                      <div class="field">
                        <span>时间</span>
                        <SegmentedControl
                          :options="SCHEDULE_MODES"
                          :model-value="problemUI[index].schedule"
                          label="题目时间"
                          @update:model-value="(next) => setScheduleMode(index, next)"
                        />
                        <div v-if="problemUI[index].schedule === 'custom'" class="edit__grid edit__grid--2 group__schedule">
                          <label class="field">
                            <span>开放 <small class="muted">留空沿用 {{ form.schedule.open ? shortTime(form.schedule.open) : '实验' }}</small></span>
                            <input type="datetime-local" :value="toLocalInput(problem.schedule.open)" @change="setProblemTime(problem, 'open', $event)" />
                          </label>
                          <label class="field">
                            <span>截止 <small class="muted">留空沿用 {{ form.schedule.close ? shortTime(form.schedule.close) : '实验' }}</small></span>
                            <input type="datetime-local" :value="toLocalInput(problem.schedule.close)" @change="setProblemTime(problem, 'close', $event)" />
                          </label>
                          <label class="field">
                            <span>补交截止 <small class="muted">留空沿用{{ form.schedule.late_close ? ` ${shortTime(form.schedule.late_close)}` : '实验' }}；与截止相同则不接受补交</small></span>
                            <input type="datetime-local" :value="toLocalInput(problem.schedule.late_close)" @change="setProblemTime(problem, 'late_close', $event)" />
                          </label>
                        </div>
                      </div>

                      <button type="button" class="edit__remove" data-testid="remove-problem" @click="removeProblem(index)">删除这道题</button>
                    </div>
                  </div>
                </div>
              </div>
              <button type="button" class="edit__add" data-testid="add-problem" @click="addProblem">+ 添加题目</button>
              <p class="muted edit__hint">已有提交的题目不能删除；可以新增题目。</p>
            </section>
          </div>

          <div class="drawer__footer">
            <p v-if="saveError" class="notice notice--danger edit__save-error" role="alert" data-testid="save-error">{{ saveError }}</p>
            <span class="muted edit__footer-hint">保存时会整体校验时间顺序与题目 ID</span>
            <button type="button" class="button button--secondary" @click="emit('close')">取消</button>
            <button type="button" class="button button--primary" :disabled="saving || loading || loadError !== null" data-testid="save-lab" @click="save">
              {{ saving ? '保存中…' : labId ? '保存' : '导入' }}
            </button>
          </div>
        </aside>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.edit__head-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.edit__toml-error {
  margin: 12px 24px 0;
}

.edit__status {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 24px;
  color: var(--text-2);
}

.edit__body {
  display: grid;
  align-content: start;
  gap: 28px;
}

.edit__body--toml {
  display: flex;
}

.edit__toml {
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

.edit__toml:focus {
  outline: none;
  border-color: var(--accent);
  box-shadow: var(--focus-ring);
}

.edit__section {
  display: grid;
  gap: 12px;
}

.edit__section-title {
  font-size: 13.5px;
  font-weight: 600;
}

.edit__section-title small,
.field small {
  margin-left: 4px;
  font-size: 12px;
  font-weight: 400;
}

.edit__grid {
  display: grid;
  gap: 12px;
}

.edit__grid--2 {
  grid-template-columns: repeat(2, minmax(0, 1fr));
}

.group {
  border: 1px solid var(--border);
  border-radius: var(--radius-lg);
  transition: border-color 160ms ease;
}

.group--open {
  border-color: var(--border-strong);
}

.group__head {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  padding: 12px 14px;
  border: 0;
  background: none;
  color: var(--text);
  font: inherit;
  text-align: left;
  cursor: pointer;
}

.group__head .chevron {
  transform: rotate(-90deg);
}

.group__head .chevron--open {
  transform: rotate(0deg);
}

.group__id {
  color: var(--text-3);
  font-size: 13px;
}

.group__name {
  font-weight: 600;
}

.group__tag {
  margin-left: auto;
}

.group__body {
  display: grid;
  gap: 14px;
  padding: 4px 14px 16px;
}

.group__schedule {
  margin-top: 8px;
}

.metric {
  display: grid;
  grid-template-columns: 110px minmax(0, 1fr) 110px 70px 28px;
  gap: 8px;
  align-items: center;
}

.field .metric input,
.field .metric select {
  height: 32px;
}

.edit__add,
.edit__remove {
  justify-self: start;
  padding: 0;
  border: 0;
  background: none;
  color: var(--accent);
  font: inherit;
  font-size: 13.5px;
  font-weight: 500;
  cursor: pointer;
}

.edit__remove {
  color: var(--danger);
  font-size: 13px;
}

.edit__hint {
  font-size: 12px;
}

.drawer__footer {
  flex-wrap: wrap;
}

.edit__save-error {
  flex-basis: 100%;
}

.edit__footer-hint {
  margin-right: auto;
  font-size: 12.5px;
}

@media (max-width: 720px) {
  .edit__grid--2 {
    grid-template-columns: minmax(0, 1fr);
  }

  .metric {
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  }
}
</style>
