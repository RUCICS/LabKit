<script setup lang="ts">
import { RouterLink, RouterView } from 'vue-router';
import LabHeader from '../components/chrome/LabHeader.vue';
import { useLab } from '../composables/useLab';

const props = defineProps<{
  labId: string;
}>();

const { lab, state, error } = useLab(() => props.labId);
</script>

<template>
  <div class="page lab-layout" data-testid="page-shell">
    <LabHeader :lab-id="labId" :lab="lab" />
    <div v-if="state === 'loading'" class="skeleton lab-layout__skeleton" aria-busy="true" aria-label="正在加载实验" />
    <section v-else-if="state === 'not-found'" class="state" data-testid="lab-not-found">
      <p class="state__title">实验不存在或尚未公开</p>
      <p class="state__desc">检查一下链接，或回到实验列表。</p>
      <RouterLink to="/" class="button">实验列表</RouterLink>
    </section>
    <p v-else-if="state === 'error'" class="notice notice--danger" role="alert">{{ error }}</p>
    <RouterView v-else-if="lab" v-slot="{ Component, route }">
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

.lab-layout__skeleton {
  height: 240px;
}
</style>
