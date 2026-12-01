<script setup lang="ts">
import { computed, onMounted, ref } from 'vue';
import type { PublicLab } from '../components/board/types';
import LabRow from '../components/labs/LabRow.vue';
import { readAPIError } from '../lib/http';
import { getLabPhase, getLabSchedule } from '../lib/labs';

const labs = ref<PublicLab[]>([]);
const loading = ref(true);
const loadError = ref<string | null>(null);

const groups = computed(() => {
  const withPhase = labs.value.map((lab) => ({ lab, phase: getLabPhase(getLabSchedule(lab.manifest)) }));
  return [
    { key: 'active', title: '进行中 / 即将开放', labs: withPhase.filter((entry) => entry.phase !== 'closed').map((entry) => entry.lab) },
    { key: 'closed', title: '已结束', labs: withPhase.filter((entry) => entry.phase === 'closed').map((entry) => entry.lab) }
  ].filter((group) => group.labs.length > 0);
});

async function loadLabs() {
  loading.value = true;
  loadError.value = null;
  try {
    const response = await fetch('/api/labs');
    if (!response.ok) {
      throw new Error(await readAPIError(response, `实验列表加载失败（${response.status}）`));
    }
    const payload = (await response.json()) as { labs: PublicLab[] };
    labs.value = payload.labs ?? [];
  } catch (error) {
    loadError.value = error instanceof Error ? error.message : '实验列表加载失败';
  } finally {
    loading.value = false;
  }
}

onMounted(() => {
  void loadLabs();
});
</script>

<template>
  <div class="page lab-list" data-testid="page-shell">
    <header class="page-header">
      <div>
        <h1 class="page-header__title">实验</h1>
        <p class="page-header__desc">
          <template v-if="!loading && !loadError">共 {{ labs.length }} 个实验，点击进入排行榜</template>
          <template v-else>&nbsp;</template>
        </p>
      </div>
    </header>

    <div v-if="loading" class="lab-list__skeleton" aria-busy="true" aria-label="正在加载实验">
      <div v-for="index in 3" :key="index" class="skeleton" />
    </div>
    <div v-else-if="loadError" class="state">
      <p class="state__title">实验列表加载失败</p>
      <p class="state__desc">{{ loadError }}</p>
      <button type="button" class="button" @click="loadLabs">重试</button>
    </div>
    <div v-else-if="labs.length === 0" class="state">
      <p class="state__title">还没有公开的实验</p>
      <p class="state__desc">实验开放后会出现在这里。</p>
    </div>

    <section v-for="group in groups" v-else :key="group.key" class="lab-list__group">
      <h2 class="lab-list__group-title">{{ group.title }}</h2>
      <ul class="lab-list__rows">
        <li v-for="lab in group.labs" :key="lab.id">
          <LabRow :lab="lab" />
        </li>
      </ul>
    </section>
  </div>
</template>

<style scoped>
.lab-list {
  gap: 40px;
}

.lab-list__skeleton {
  display: grid;
  gap: 12px;
}

.lab-list__skeleton .skeleton {
  height: 64px;
}

.lab-list__group-title {
  margin-bottom: 10px;
  color: var(--text-3);
  font-size: 12.5px;
  font-weight: 500;
}

.lab-list__rows {
  margin: 0;
  padding: 0;
  list-style: none;
  border-top: 1px solid var(--border);
}

.lab-list__rows > li {
  border-bottom: 1px solid var(--border);
}
</style>
