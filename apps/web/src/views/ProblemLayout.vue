<script setup lang="ts">
import { computed } from 'vue';
import { RouterLink, RouterView } from 'vue-router';
import LabHeader from '../components/chrome/LabHeader.vue';
import { useLab } from '../composables/useLab';
import { labPath } from '../lib/labs';

const props = defineProps<{
  labId: string;
  problemId: string;
}>();

// Keyed by lab in main.ts: switching problems of one lab keeps this layout
// and its header mounted, and only the tab content changes.
const { lab, state, error } = useLab(() => props.labId);
const problem = computed(() => lab.value?.problems.find((entry) => entry.id === props.problemId) ?? null);
</script>

<template>
  <div class="page lab-layout" data-testid="page-shell">
    <LabHeader :lab-id="labId" :lab="lab" :problem-id="problemId" />
    <div v-if="state === 'loading'" class="skeleton lab-layout__skeleton" aria-busy="true" aria-label="正在加载题目" />
    <section v-else-if="state === 'not-found'" class="state" data-testid="lab-not-found">
      <p class="state__title">实验不存在或尚未公开</p>
      <p class="state__desc">检查一下链接，或回到实验列表。</p>
      <RouterLink to="/" class="button">实验列表</RouterLink>
    </section>
    <p v-else-if="state === 'error'" class="notice notice--danger" role="alert">{{ error }}</p>
    <section v-else-if="lab && !problem" class="state" data-testid="problem-not-found">
      <p class="state__title">本实验没有题目「{{ problemId }}」</p>
      <p class="state__desc">在实验概览里查看全部题目。</p>
      <RouterLink :to="labPath(labId)" class="button">实验概览</RouterLink>
    </section>
    <RouterView v-else-if="lab && problem" v-slot="{ Component, route }">
      <Transition name="page" mode="out-in">
        <component :is="Component" :key="route.path" :lab="lab" :problem="problem" />
      </Transition>
    </RouterView>
  </div>
</template>

<style scoped>
.lab-layout {
  gap: 32px;
}

.lab-layout__skeleton {
  height: 240px;
}
</style>
