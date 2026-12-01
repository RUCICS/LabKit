<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue';

type DeviceKey = {
  id: number;
  public_key: string;
  device_name: string;
  created_at: string;
};

const props = defineProps<{
  deviceKey: DeviceKey;
  createdAt: string;
}>();

const copyStatus = ref<'idle' | 'copied' | 'failed'>('idle');
let copyResetTimer: ReturnType<typeof window.setTimeout> | null = null;
let isMounted = true;

const copyLabel = computed(() => {
  if (copyStatus.value === 'copied') return '已复制';
  if (copyStatus.value === 'failed') return '复制失败';
  return '复制公钥';
});

async function writeClipboard(text: string) {
  if (navigator.clipboard?.writeText) {
    await navigator.clipboard.writeText(text);
    return;
  }

  const textarea = document.createElement('textarea');
  textarea.value = text;
  textarea.setAttribute('readonly', 'true');
  textarea.style.position = 'fixed';
  textarea.style.top = '-9999px';
  textarea.style.left = '-9999px';
  document.body.appendChild(textarea);
  textarea.select();

  const ok = document.execCommand?.('copy');
  textarea.remove();
  if (!ok) throw new Error('copy failed');
}

async function copyKey() {
  if (copyResetTimer) {
    window.clearTimeout(copyResetTimer);
    copyResetTimer = null;
  }
  copyStatus.value = 'idle';
  try {
    await writeClipboard(props.deviceKey.public_key);
    if (!isMounted) return;
    copyStatus.value = 'copied';
  } catch {
    if (!isMounted) return;
    copyStatus.value = 'failed';
  } finally {
    if (!isMounted) return;
    copyResetTimer = window.setTimeout(() => {
      copyStatus.value = 'idle';
      copyResetTimer = null;
    }, 1400);
  }
}

onBeforeUnmount(() => {
  isMounted = false;
  if (copyResetTimer) {
    window.clearTimeout(copyResetTimer);
    copyResetTimer = null;
  }
});
</script>

<template>
  <div class="device-key">
    <span class="device-key__icon" aria-hidden="true">
      <svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5"><rect x="2" y="3" width="12" height="8" rx="1.5" /><path d="M1 13.5h14" /></svg>
    </span>
    <div class="device-key__copy">
      <p class="device-key__name">{{ deviceKey.device_name }}</p>
      <p class="device-key__key mono" :title="deviceKey.public_key">{{ deviceKey.public_key }}</p>
    </div>
    <span class="device-key__meta">{{ createdAt }} 添加</span>
    <button class="button button--sm device-key__copy-button" type="button" @click="copyKey">
      {{ copyLabel }}
    </button>
  </div>
</template>

<style scoped>
.device-key {
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 12px 16px;
}

.device-key__icon {
  display: grid;
  place-items: center;
  width: 32px;
  height: 32px;
  flex: 0 0 auto;
  border-radius: var(--radius);
  background: var(--bg-muted);
  color: var(--text-2);
}

.device-key__copy {
  flex: 1;
  min-width: 0;
}

.device-key__name {
  font-weight: 500;
}

.device-key__key {
  overflow: hidden;
  color: var(--text-3);
  font-size: 12px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.device-key__meta {
  color: var(--text-3);
  font-size: 13px;
  white-space: nowrap;
}

.device-key__copy-button {
  min-width: 76px;
}

@media (max-width: 720px) {
  .device-key__meta {
    display: none;
  }
}
</style>
