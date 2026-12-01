<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue';
import type { QuotaSummary } from '../board/types';
import { readAPIError, webClientHeaders } from '../../lib/http';

type FileEntry = {
  /** A file picked from disk; sent byte-for-byte when present. */
  picked: File | null;
  /** Text typed or pasted into the editor; used when nothing is picked. */
  text: string;
};

const props = defineProps<{
  labId: string;
  /** File names the manifest requires, in manifest order. */
  files: string[];
  maxSize?: string;
  open: boolean;
}>();

const emit = defineEmits<{
  submitted: [quota: QuotaSummary | null];
}>();

const entries = reactive<Record<string, FileEntry>>({});
const submitting = ref(false);
const error = ref<string | null>(null);
const notice = ref<string | null>(null);

watch(
  () => props.files,
  (names) => {
    for (const name of names) {
      entries[name] ??= { picked: null, text: '' };
    }
  },
  { immediate: true }
);

const ready = computed(() =>
  props.files.length > 0 &&
  props.files.every((name) => {
    const entry = entries[name];
    return entry && (entry.picked !== null || entry.text.trim() !== '');
  })
);

function pick(name: string, event: Event) {
  const input = event.target as HTMLInputElement;
  entries[name].picked = input.files?.[0] ?? null;
  input.value = '';
  notice.value = null;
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
  notice.value = null;
  try {
    const form = new FormData();
    for (const name of props.files) {
      const entry = entries[name];
      // The API matches each part's filename against the manifest exactly,
      // so the manifest name is used whatever the picked file was called.
      const blob = entry.picked ?? new Blob([entry.text], { type: 'text/plain' });
      form.append('files', blob, name);
    }
    const response = await fetch(`/api/labs/${encodeURIComponent(props.labId)}/submit`, {
      method: 'POST',
      credentials: 'include',
      headers: { ...webClientHeaders },
      body: form
    });
    if (!response.ok) {
      throw new Error(await readAPIError(response, `Submission failed: ${response.status}`));
    }
    const payload = (await response.json()) as { quota?: QuotaSummary };
    notice.value = '已提交，正在排队评测。';
    emit('submitted', payload.quota ?? null);
  } catch (requestError) {
    error.value = requestError instanceof Error ? requestError.message : 'Submission failed.';
  } finally {
    submitting.value = false;
  }
}
</script>

<template>
  <section class="submit-panel" data-testid="submit-panel">
    <header class="submit-panel__head">
      <h2 class="submit-panel__title">Submit</h2>
      <p class="submit-panel__hint">
        需要提交 {{ files.length }} 个文件<template v-if="maxSize">，每个不超过 {{ maxSize }}</template>。可以选择本地文件，也可以直接粘贴代码。
      </p>
    </header>

    <p v-if="!open" class="submit-panel__status">该 Lab 当前不接受提交。</p>

    <form v-else class="submit-panel__form" @submit.prevent="submit">
      <div v-for="name in files" :key="name" class="submit-panel__file">
        <div class="submit-panel__file-head">
          <span class="submit-panel__file-name">{{ name }}</span>
          <label class="button button--secondary submit-panel__pick">
            Choose file
            <input
              class="submit-panel__input"
              type="file"
              :data-testid="`pick-${name}`"
              @change="pick(name, $event)"
            />
          </label>
        </div>
        <p v-if="entries[name]?.picked" class="submit-panel__picked">
          <span>{{ entries[name].picked!.name }} · {{ formatBytes(entries[name].picked!.size) }}</span>
          <button type="button" class="submit-panel__clear" @click="clearPicked(name)">Clear</button>
        </p>
        <textarea
          v-else
          v-model="entries[name].text"
          class="submit-panel__editor"
          :data-testid="`editor-${name}`"
          :aria-label="`${name} 内容`"
          spellcheck="false"
          rows="12"
          :placeholder="`粘贴 ${name} 的内容`"
        />
      </div>

      <div class="submit-panel__actions">
        <button class="button" type="submit" :disabled="!ready || submitting">
          {{ submitting ? 'Submitting…' : 'Submit' }}
        </button>
        <p v-if="error" class="submit-panel__error" role="alert">{{ error }}</p>
        <p v-else-if="notice" class="submit-panel__notice" role="status">{{ notice }}</p>
      </div>
    </form>
  </section>
</template>

<style scoped>
.submit-panel {
  display: grid;
  gap: 16px;
  padding: 18px;
  border: 1px solid var(--border-default);
  border-radius: 10px;
  background: var(--bg-surface);
}

.submit-panel__head {
  display: grid;
  gap: 6px;
}

.submit-panel__title {
  margin: 0;
  font-family: var(--font-mono);
  font-size: 0.95rem;
}

.submit-panel__hint,
.submit-panel__status,
.submit-panel__picked,
.submit-panel__notice,
.submit-panel__error {
  margin: 0;
  color: var(--text-secondary);
}

.submit-panel__form {
  display: grid;
  gap: 16px;
}

.submit-panel__file {
  display: grid;
  gap: 8px;
}

.submit-panel__file-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.submit-panel__file-name {
  font-family: var(--font-mono);
  font-size: 0.85rem;
}

.submit-panel__pick {
  position: relative;
  cursor: pointer;
}

.submit-panel__pick:focus-within {
  box-shadow: var(--focus-ring);
}

.submit-panel__input {
  position: absolute;
  width: 1px;
  height: 1px;
  opacity: 0;
}

.submit-panel__picked {
  display: flex;
  align-items: center;
  gap: 12px;
  font-family: var(--font-mono);
  font-size: 0.8rem;
}

.submit-panel__clear {
  padding: 0;
  border: 0;
  background: none;
  color: var(--text-tertiary);
  font: inherit;
  cursor: pointer;
  transition: color 150ms ease;
}

.submit-panel__clear:hover,
.submit-panel__clear:focus-visible {
  color: var(--text-primary);
}

.submit-panel__editor {
  width: 100%;
  min-height: 12rem;
  padding: 12px;
  resize: vertical;
  border: 1px solid var(--border-default);
  border-radius: 10px;
  background: var(--bg-elevated);
  color: var(--text-primary);
  font-family: var(--font-mono);
  font-size: 0.8rem;
  line-height: 1.5;
  tab-size: 4;
  transition: border-color 150ms ease;
}

.submit-panel__editor:focus {
  outline: none;
  border-color: var(--border-strong);
  box-shadow: var(--focus-ring);
}

.submit-panel__actions {
  display: flex;
  align-items: center;
  gap: 16px;
}

.submit-panel__error {
  color: var(--color-error);
}

.submit-panel__notice {
  color: var(--color-scored);
}

@media (max-width: 767px) {
  .submit-panel__actions {
    flex-direction: column;
    align-items: start;
  }
}
</style>
