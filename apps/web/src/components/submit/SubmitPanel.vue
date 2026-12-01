<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue';
import SegmentedControl from '../chrome/SegmentedControl.vue';
import type { QuotaSummary } from '../board/types';
import { readAPIError, webClientHeaders } from '../../lib/http';
import { problemAPI } from '../../lib/labs';

type Mode = 'upload' | 'paste';

type FileEntry = {
  mode: Mode;
  /** A file picked from disk; sent byte-for-byte in upload mode. */
  picked: File | null;
  /** Text typed or pasted; sent in paste mode. */
  text: string;
  dragging: boolean;
};

const props = defineProps<{
  labId: string;
  problemId: string;
  /** File names the manifest requires, in manifest order. */
  files: string[];
  maxSize?: string;
  open: boolean;
  quota?: QuotaSummary | null;
}>();

const emit = defineEmits<{
  submitted: [result: { id: string; quota: QuotaSummary | null }];
}>();

const MODES: Array<{ value: Mode; label: string }> = [
  { value: 'upload', label: '上传文件' },
  { value: 'paste', label: '粘贴代码' }
];

const entries = reactive<Record<string, FileEntry>>({});
const submitting = ref(false);
const error = ref<string | null>(null);

watch(
  () => props.files,
  (names) => {
    for (const name of names) {
      entries[name] ??= { mode: 'upload', picked: null, text: '', dragging: false };
    }
  },
  { immediate: true }
);

function hasContent(entry: FileEntry | undefined) {
  if (!entry) return false;
  return entry.mode === 'upload' ? entry.picked !== null : entry.text.trim() !== '';
}

const missing = computed(() => props.files.filter((name) => !hasContent(entries[name])).length);
const ready = computed(() => props.files.length > 0 && missing.value === 0);
const bonusLeft = computed(() => props.quota?.bonus?.remaining ?? 0);
const dailyExhausted = computed(() => props.quota !== null && props.quota !== undefined && props.quota.left <= 0);
/** Out of daily and bonus submissions: the API would refuse, so say so up front. */
const quotaExhausted = computed(() => dailyExhausted.value && bonusLeft.value <= 0);

function pick(name: string, event: Event) {
  const input = event.target as HTMLInputElement;
  const file = input.files?.[0] ?? null;
  input.value = '';
  if (file) {
    entries[name].picked = file;
    entries[name].mode = 'upload';
  }
}

function drop(name: string, event: DragEvent) {
  entries[name].dragging = false;
  const file = event.dataTransfer?.files?.[0];
  if (file) {
    entries[name].picked = file;
  }
}

function clearPicked(name: string) {
  entries[name].picked = null;
}

function formatBytes(size: number) {
  if (size < 1000) return `${size} B`;
  if (size < 1000 * 1000) return `${(size / 1000).toFixed(1)} KB`;
  return `${(size / 1000 / 1000).toFixed(1)} MB`;
}

async function submit() {
  if (!ready.value || submitting.value || !props.open) return;
  submitting.value = true;
  error.value = null;
  try {
    const form = new FormData();
    for (const name of props.files) {
      const entry = entries[name];
      // The API matches each part's filename against the manifest exactly,
      // so the manifest name is used whatever the picked file was called.
      const blob = entry.mode === 'upload' && entry.picked ? entry.picked : new Blob([entry.text], { type: 'text/plain' });
      form.append('files', blob, name);
    }
    const response = await fetch(`${problemAPI(props.labId, props.problemId)}/submit`, {
      method: 'POST',
      credentials: 'include',
      headers: { ...webClientHeaders },
      body: form
    });
    if (!response.ok) {
      throw new Error(await readAPIError(response, `提交失败（${response.status}）`));
    }
    const payload = (await response.json()) as { id: string; quota?: QuotaSummary };
    emit('submitted', { id: payload.id, quota: payload.quota ?? null });
  } catch (requestError) {
    error.value = requestError instanceof Error ? requestError.message : '提交失败';
  } finally {
    submitting.value = false;
  }
}
</script>

<template>
  <section class="submit-panel" data-testid="submit-panel">
    <div v-if="!open" class="state">
      <p class="state__title">当前不接受提交</p>
      <p class="state__desc">这道题还没开放或已经截止。</p>
    </div>

    <form v-else class="submit-panel__form" @submit.prevent="submit">
      <section v-for="name in files" :key="name" class="submit-file">
        <header class="submit-file__head">
          <div>
            <span class="submit-file__name mono">{{ name }}</span>
            <span class="submit-file__meta">必需<template v-if="maxSize"> · 总大小不超过 {{ maxSize }}</template></span>
          </div>
          <SegmentedControl v-model="entries[name].mode" :options="MODES" :label="`${name} 提交方式`" />
        </header>

        <input
          :id="`pick-${name}`"
          class="submit-file__input"
          type="file"
          :data-testid="`pick-${name}`"
          @change="pick(name, $event)"
        />

        <Transition name="fade" mode="out-in">
          <div v-if="entries[name].mode === 'upload' && entries[name].picked" :key="'picked'" class="submit-file__chip">
            <span class="submit-file__icon" aria-hidden="true">
              <svg width="18" height="18" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4"><path d="M4 1.5h5l3 3v10H4z" /><path d="M9 1.5v3h3" /></svg>
            </span>
            <div class="submit-file__chip-text">
              <div class="mono">{{ entries[name].picked!.name }}</div>
              <div class="muted">{{ formatBytes(entries[name].picked!.size) }} · 将以 {{ name }} 提交</div>
            </div>
            <label class="button button--sm" :for="`pick-${name}`">更换</label>
            <button type="button" class="button button--sm button--ghost" @click="clearPicked(name)">移除</button>
          </div>

          <label
            v-else-if="entries[name].mode === 'upload'"
            :key="'drop'"
            class="submit-file__drop"
            :class="{ 'is-dragging': entries[name].dragging }"
            :for="`pick-${name}`"
            @dragover.prevent="entries[name].dragging = true"
            @dragleave.prevent="entries[name].dragging = false"
            @drop.prevent="drop(name, $event)"
          >
            <span class="submit-file__icon" aria-hidden="true">
              <svg width="18" height="18" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4"><path d="M8 11V3M4.5 6.5L8 3l3.5 3.5M2.5 11v2.5h11V11" /></svg>
            </span>
            <span>
              <b>拖入文件</b>，或 <span class="submit-file__link">点击选择</span>
              <span class="submit-file__hint">文件名不必一致，会按 {{ name }} 提交</span>
            </span>
          </label>

          <textarea
            v-else
            :key="'paste'"
            v-model="entries[name].text"
            class="input submit-file__editor"
            :data-testid="`editor-${name}`"
            :aria-label="`${name} 内容`"
            spellcheck="false"
            rows="14"
            :placeholder="`粘贴 ${name} 的完整内容`"
          />
        </Transition>
      </section>

      <footer class="submit-panel__footer">
        <button class="button button--primary submit-panel__submit" type="submit" :disabled="!ready || submitting || quotaExhausted">
          {{ submitting ? '提交中…' : '提交评测' }}
        </button>
        <span v-if="quotaExhausted" class="submit-panel__warn" data-testid="quota-exhausted">今日次数和额外次数都已用完，{{ quota?.reset_hint }} 后可再提交</span>
        <span v-else-if="dailyExhausted" class="submit-panel__warn" data-testid="quota-bonus-hint">
          今日次数已用完，本次将消耗 1 次额外次数（剩 {{ bonusLeft }} 次）
        </span>
        <span v-else class="muted">
          <template v-if="missing > 0">还差 {{ missing }} 个文件 · </template>提交将消耗 1 次<template v-if="quota">（今日剩余 {{ quota.left }} 次）</template>
        </span>
      </footer>
      <Transition name="fade">
        <p v-if="error" class="notice notice--danger" role="alert">{{ error }}</p>
      </Transition>
    </form>
  </section>
</template>

<style scoped>
.submit-panel__form {
  display: grid;
  gap: 28px;
}

.submit-file {
  display: grid;
  gap: 10px;
}

.submit-file__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
}

.submit-file__name {
  font-size: 14px;
  font-weight: 650;
}

.submit-file__meta {
  margin-left: 8px;
  color: var(--text-3);
  font-size: 13px;
}

.submit-file__input {
  position: absolute;
  width: 1px;
  height: 1px;
  opacity: 0;
  pointer-events: none;
}

.submit-file__drop,
.submit-file__chip {
  display: flex;
  align-items: center;
  gap: 14px;
  min-height: 72px;
  padding: 14px 18px;
  border-radius: var(--radius-lg);
}

.submit-file__drop {
  border: 1px dashed var(--border-strong);
  color: var(--text-2);
  cursor: pointer;
  transition: border-color 160ms ease, background-color 160ms ease;
}

.submit-file__drop b {
  color: var(--text);
  font-weight: 500;
}

.submit-file__drop:hover,
.submit-file__drop.is-dragging {
  border-color: var(--accent);
  background: var(--accent-soft);
}

.submit-file__link {
  color: var(--accent);
  font-weight: 500;
}

.submit-file__hint {
  display: block;
  color: var(--text-3);
  font-size: 12.5px;
}

.submit-file__chip {
  border: 1px solid var(--border);
}

.submit-file__chip-text {
  flex: 1;
  min-width: 0;
  font-size: 13px;
}

.submit-file__chip-text .mono {
  overflow: hidden;
  color: var(--text);
  font-size: 13.5px;
  font-weight: 500;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.submit-file__icon {
  display: grid;
  place-items: center;
  width: 36px;
  height: 36px;
  flex: 0 0 auto;
  border-radius: var(--radius);
  background: var(--bg-muted);
  color: var(--text-2);
}

.submit-file__editor {
  min-height: 260px;
}

.submit-panel__footer {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 14px;
  padding-top: 20px;
  border-top: 1px solid var(--border);
  font-size: 13px;
}

.submit-panel__warn {
  color: var(--warning);
}

.submit-panel__submit {
  height: 40px;
  padding: 0 20px;
  font-size: 14px;
}
</style>
