<script setup lang="ts">
import { ref, watch } from 'vue';
import { RouterView } from 'vue-router';
import LabHeader from '../components/chrome/LabHeader.vue';
import type { LeaderboardLabDetail } from '../components/board/types';
import { readAPIError } from '../lib/http';

const props = defineProps<{
  labId: string;
}>();

const lab = ref<LeaderboardLabDetail | null>(null);
const error = ref<string | null>(null);
let requestSeq = 0;

// A 404 here means "unknown or not yet visible"; the tab content asks its own
// endpoint, which tells those apart, so the layout only reports other errors.
async function loadLab(labId: string) {
  const requestId = ++requestSeq;
  lab.value = null;
  error.value = null;
  try {
    const response = await fetch(`/api/labs/${encodeURIComponent(labId)}`);
    if (requestId !== requestSeq) return;
    if (response.status === 404) return;
    if (!response.ok) {
      throw new Error(await readAPIError(response, '实验信息加载失败'));
    }
    lab.value = (await response.json()) as LeaderboardLabDetail;
  } catch (requestError) {
    if (requestId === requestSeq) {
      error.value = requestError instanceof Error ? requestError.message : '实验信息加载失败';
    }
  }
}

watch(() => props.labId, (labId) => void loadLab(labId), { immediate: true });
</script>

<template>
  <div class="page lab-layout" data-testid="page-shell">
    <LabHeader :lab-id="labId" :lab="lab" />
    <p v-if="error" class="notice notice--danger" role="alert">{{ error }}</p>
    <RouterView v-slot="{ Component, route }">
      <Transition name="page" mode="out-in">
        <component :is="Component" :key="route.path" :lab-id="labId" :lab="lab" />
      </Transition>
    </RouterView>
  </div>
</template>

<style scoped>
.lab-layout {
  gap: 32px;
}
</style>
