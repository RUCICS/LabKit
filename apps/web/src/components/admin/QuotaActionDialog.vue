<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { authorizedAdminHeaders, readAPIError } from '../../lib/admin';

type Action = 'reset-daily' | 'grant-bonus' | 'reset-bonus';

const props = defineProps<{
  labId: string;
  labName: string;
  action: Action | null;
}>();

const emit = defineEmits<{
  (e: 'close'): void;
  (e: 'done', summary: string): void;
}>();

const delta = ref<string>('5');
const previewLoading = ref(false);
const previewError = ref<string | null>(null);
const participants = ref<number | null>(null);
const submitting = ref(false);
const submitError = ref<string | null>(null);

const isOpen = computed(() => props.action !== null);

const config = computed(() => {
  switch (props.action) {
    case 'reset-daily':
      return {
        title: '重置今日配额',
        destructive: true,
        confirmLabel: '确认重置',
        endpoint: () => `/api/admin/labs/${encodeURIComponent(props.labId)}/quota/reset`,
        previewEndpoint: null as null | (() => string),
        previewPayload: null as null | object,
        applyPayload: () => ({} as Record<string, unknown>),
        description:
            '清空本实验所有人今天的已用次数。已有提交记录保留，操作不可撤销。',
        needsDelta: false,
      };
    case 'grant-bonus':
      return {
        title: '发放额外次数',
        destructive: false,
        confirmLabel: '确认发放',
        endpoint: () => `/api/admin/labs/${encodeURIComponent(props.labId)}/quota/bonus`,
        previewEndpoint: () => `/api/admin/labs/${encodeURIComponent(props.labId)}/quota/bonus`,
        previewPayload: { dry_run: true, delta: parseDelta() } as Record<string, unknown>,
        applyPayload: () => ({ delta: parseDelta() } as Record<string, unknown>),
        description:
          '给每位参与者的额外次数加上这个数。负数表示收回（最低到 0），不能为 0。',
        needsDelta: true,
      };
    case 'reset-bonus':
      return {
        title: '清零额外次数',
        destructive: true,
        confirmLabel: '确认重置',
        endpoint: () => `/api/admin/labs/${encodeURIComponent(props.labId)}/quota/bonus/reset`,
        previewEndpoint: () => `/api/admin/labs/${encodeURIComponent(props.labId)}/quota/bonus/reset`,
        previewPayload: { dry_run: true } as Record<string, unknown>,
        applyPayload: () => ({} as Record<string, unknown>),
        description:
          '把本实验所有参与者的额外次数设为 0，操作不可撤销。',
        needsDelta: false,
      };
    default:
      return null;
  }
});

function parseDelta(): number {
  const n = Number.parseInt(delta.value, 10);
  return Number.isFinite(n) ? n : 0;
}

const deltaValid = computed(() => {
  if (!config.value?.needsDelta) return true;
  const n = parseDelta();
  return Number.isInteger(n) && n !== 0 && Math.abs(n) <= 999;
});

const confirmLabel = computed(() => {
  if (!config.value) return '';
  if (config.value.needsDelta) {
    const n = parseDelta();
    if (n > 0) return `发放 +${n}`;
    if (n < 0) return `收回 ${Math.abs(n)}`;
    return config.value.confirmLabel;
  }
  return config.value.confirmLabel;
});

watch(
  () => props.action,
  async (next) => {
    if (next === null) return;
    delta.value = '5';
    participants.value = null;
    previewError.value = null;
    submitError.value = null;
    submitting.value = false;
    await runPreview();
  },
  { immediate: true },
);

watch(delta, async (_, prev) => {
  if (!isOpen.value || !config.value?.needsDelta || prev === delta.value) return;
  if (!deltaValid.value) {
    return;
  }
  await runPreview();
});

async function runPreview() {
  const cfg = config.value;
  if (!cfg?.previewEndpoint || !cfg.previewPayload) {
    // Reset-daily has no preview endpoint; fall back to fetching participant
    // count via the bonus dry-run (which shares CountLabParticipants).
    await previewParticipants();
    return;
  }
  previewLoading.value = true;
  previewError.value = null;
  try {
    const payload = props.action === 'grant-bonus'
      ? { ...cfg.previewPayload, delta: parseDelta() }
      : cfg.previewPayload;
    const res = await fetch(cfg.previewEndpoint(), {
      method: 'POST',
      headers: authorizedAdminHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify(payload),
    });
    if (!res.ok) {
      previewError.value = await readAPIError(res, '人数预估失败');
      return;
    }
    const data = (await res.json()) as { lab_participants?: number };
    participants.value = data.lab_participants ?? null;
  } catch {
    previewError.value = '人数预估失败';
  } finally {
    previewLoading.value = false;
  }
}

async function previewParticipants() {
  previewLoading.value = true;
  previewError.value = null;
  try {
    // Cheapest available count source: bonus dry-run with a no-op delta.
    // Server validates delta != 0, so we send 1 and ignore the response side.
    const res = await fetch(`/api/admin/labs/${encodeURIComponent(props.labId)}/quota/bonus`, {
      method: 'POST',
      headers: authorizedAdminHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({ delta: 1, dry_run: true }),
    });
    if (!res.ok) {
      previewError.value = await readAPIError(res, '人数预估失败');
      return;
    }
    const data = (await res.json()) as { lab_participants?: number };
    participants.value = data.lab_participants ?? null;
  } catch {
    previewError.value = '人数预估失败';
  } finally {
    previewLoading.value = false;
  }
}

async function apply() {
  const cfg = config.value;
  if (!cfg) return;
  if (cfg.needsDelta && !deltaValid.value) return;
  submitting.value = true;
  submitError.value = null;
  try {
    const init: RequestInit = {
      method: 'POST',
      headers: authorizedAdminHeaders({ 'Content-Type': 'application/json' }),
    };
    if (cfg.needsDelta) {
      init.body = JSON.stringify(cfg.applyPayload());
    } else if (props.action === 'reset-bonus') {
      init.body = JSON.stringify({});
    }
    const res = await fetch(cfg.endpoint(), init);
    if (!res.ok) {
      submitError.value = await readAPIError(res, '操作失败');
      return;
    }
    const data = (await res.json()) as Record<string, unknown>;
    emit('done', summarize(cfg.title, data));
  } catch {
    submitError.value = '网络错误';
  } finally {
    submitting.value = false;
  }
}

function summarize(title: string, data: Record<string, unknown>): string {
  const affected = (data.users_affected ?? data.rows_affected) as number | undefined;
  if (typeof affected === 'number') {
    return `${title}：已更新 ${affected} 人。`;
  }
  return `${title}：已完成。`;
}

function onClose() {
  if (submitting.value) return;
  emit('close');
}
</script>

<template>
  <Transition name="dialog">
    <div
      v-if="isOpen && config"
      class="overlay dialog-overlay"
      data-testid="quota-action-dialog"
      @click.self="onClose"
    >
      <div class="dialog" role="dialog" aria-modal="true">
        <header class="dialog__head">
          <h2 class="dialog__title">{{ config.title }}</h2>
          <button type="button" class="button button--ghost button--icon" aria-label="关闭" :disabled="submitting" @click="onClose">✕</button>
        </header>

        <dl class="dialog__meta">
          <dt>实验</dt>
          <dd>
            <span>{{ labName }}</span>
            <code>{{ labId }}</code>
          </dd>
        </dl>

        <div v-if="config.needsDelta" class="dialog__field">
          <label class="dialog__field-label" for="delta-input">每位参与者增加</label>
          <input
            id="delta-input"
            v-model="delta"
            class="dialog__input"
            type="number"
            inputmode="numeric"
            step="1"
            data-testid="delta-input"
          />
        </div>

        <p :class="['dialog__desc', config.destructive ? 'dialog__desc--warn' : '']">
          {{ config.description }}
        </p>

        <div class="dialog__preview" data-testid="dialog-preview">
          <template v-if="previewLoading">
            <span class="dialog__preview-label">正在统计人数…</span>
          </template>
          <template v-else-if="previewError">
            <span class="dialog__preview-error">{{ previewError }}</span>
          </template>
          <template v-else-if="participants !== null">
            <span class="dialog__preview-count" data-testid="participant-count">{{ participants }}</span>
            <span class="dialog__preview-label">
              人受影响
              <span class="dialog__preview-sub">（在本实验有过提交的人）</span>
            </span>
          </template>
        </div>

        <p v-if="submitError" class="dialog__error">{{ submitError }}</p>

        <footer class="dialog__foot">
          <button type="button" class="button button--secondary" :disabled="submitting" @click="onClose">
            取消
          </button>
          <button
            type="button"
            :class="['button', config.destructive ? 'button--danger' : 'button--primary']"
            :disabled="submitting || (config.needsDelta && !deltaValid)"
            data-testid="dialog-confirm"
            @click="apply"
          >
            {{ submitting ? '处理中…' : confirmLabel }}
          </button>
        </footer>
      </div>
    </div>
  </Transition>
</template>

<style scoped>
.dialog-overlay {
  display: grid;
  place-items: center;
  padding: 16px;
}

.dialog {
  width: min(460px, 100%);
  display: grid;
  gap: 16px;
  padding: 22px 24px;
  border: 1px solid var(--border);
  border-radius: 14px;
  background: var(--bg);
  box-shadow: var(--shadow-lg);
}

.dialog__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.dialog__title {
  font-size: 16px;
  font-weight: 600;
}

.dialog__meta {
  display: flex;
  gap: 12px;
  margin: 0;
  font-size: 13.5px;
}

.dialog__meta dt {
  color: var(--text-3);
}

.dialog__meta dd {
  display: flex;
  gap: 8px;
}

.dialog__meta code {
  color: var(--text-3);
}

.dialog__field {
  display: grid;
  gap: 6px;
}

.dialog__field-label {
  color: var(--text-2);
  font-size: 13px;
  font-weight: 500;
}

.dialog__input {
  width: 120px;
  height: 34px;
  padding: 0 10px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-sm);
  background: var(--bg);
  font-family: var(--font-mono);
}

.dialog__input:focus {
  outline: none;
  border-color: var(--accent);
  box-shadow: var(--focus-ring);
}

.dialog__desc {
  color: var(--text-2);
  font-size: 13.5px;
}

.dialog__desc--warn {
  padding: 10px 12px;
  border-radius: var(--radius);
  background: var(--danger-soft);
  color: var(--danger);
}

.dialog__preview {
  display: flex;
  align-items: baseline;
  gap: 8px;
  padding: 12px 14px;
  border-radius: var(--radius);
  background: var(--bg-subtle);
  font-size: 13.5px;
}

.dialog__preview-count {
  font-family: var(--font-mono);
  font-size: 20px;
  font-weight: 650;
}

.dialog__preview-label {
  color: var(--text-2);
}

.dialog__preview-sub {
  color: var(--text-3);
  font-size: 12.5px;
}

.dialog__preview-error,
.dialog__error {
  color: var(--danger);
  font-size: 13px;
}

.dialog__foot {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}

.dialog-enter-active,
.dialog-leave-active {
  transition: opacity 180ms ease;
}

.dialog-enter-active .dialog,
.dialog-leave-active .dialog {
  transition: transform 220ms var(--ease-out);
}

.dialog-enter-from,
.dialog-leave-to {
  opacity: 0;
}

.dialog-enter-from .dialog,
.dialog-leave-to .dialog {
  transform: scale(0.97) translateY(4px);
}
</style>
