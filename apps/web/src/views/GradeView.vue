<script setup lang="ts">
import { ref, watch } from 'vue';
import { useRoute } from 'vue-router';
import GradeDetail from '../components/grade/GradeDetail.vue';
import type { LeaderboardLabDetail } from '../components/board/types';
import { getMyGrade, type FinalGrade } from '../lib/grade';
import { login } from '../lib/session';

const props = defineProps<{
  labId: string;
  lab: LeaderboardLabDetail | null;
}>();

const route = useRoute();

type ViewState = 'loading' | 'ok' | 'unpublished' | 'unauthorized' | 'error';
const state = ref<ViewState>('loading');
const grade = ref<FinalGrade | null>(null);
const errorMessage = ref('');

async function load() {
  state.value = 'loading';
  errorMessage.value = '';
  const result = await getMyGrade(props.labId);
  switch (result.status) {
    case 'ok':
      grade.value = result.grade;
      state.value = 'ok';
      break;
    case 'unpublished':
      grade.value = null;
      state.value = 'unpublished';
      break;
    case 'unauthorized':
      grade.value = null;
      state.value = 'unauthorized';
      break;
    case 'error':
      errorMessage.value = result.message;
      state.value = 'error';
      break;
  }
}

watch(() => props.labId, () => void load(), { immediate: true });
</script>

<template>
  <section class="grade-view" data-testid="grade-view">
    <div v-if="state === 'loading'" class="skeleton" style="height: 180px" aria-busy="true" />

    <section v-else-if="state === 'unauthorized'" class="state">
      <p class="state__title">登录后查看成绩</p>
      <p class="state__desc">成绩只对本人可见。</p>
      <button class="button button--primary" type="button" @click="login(route.fullPath)">登录</button>
    </section>

    <section v-else-if="state === 'unpublished'" class="state">
      <p class="state__title">成绩尚未发布</p>
      <p class="state__desc">助教发布后会显示在这里，请稍后再来。</p>
    </section>

    <section v-else-if="state === 'error'" class="state">
      <p class="state__title">成绩加载失败</p>
      <p class="state__desc">{{ errorMessage }}</p>
      <button class="button" type="button" @click="load">重试</button>
    </section>

    <template v-else-if="grade">
      <GradeDetail :grade="grade" />
      <p class="muted grade-view__note">成绩由助教导入，此处仅供查询。如有疑问请联系助教。</p>
    </template>
  </section>
</template>

<style scoped>
.grade-view {
  display: grid;
  gap: 16px;
}

.grade-view__note {
  font-size: 13px;
}
</style>
