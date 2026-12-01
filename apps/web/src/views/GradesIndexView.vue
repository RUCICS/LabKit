<script setup lang="ts">
import { onMounted, ref } from 'vue';
import { RouterLink, useRoute } from 'vue-router';
import GradeDetail from '../components/grade/GradeDetail.vue';
import { getMyGrades, type FinalGrade } from '../lib/grade';
import { login } from '../lib/session';

const route = useRoute();

type ViewState = 'loading' | 'ok' | 'unauthorized' | 'error';
const state = ref<ViewState>('loading');
const grades = ref<FinalGrade[]>([]);
const errorMessage = ref('');

async function load() {
  state.value = 'loading';
  errorMessage.value = '';
  const result = await getMyGrades();
  switch (result.status) {
    case 'ok':
      grades.value = result.grades;
      state.value = 'ok';
      break;
    case 'unauthorized':
      state.value = 'unauthorized';
      break;
    case 'error':
      errorMessage.value = result.message;
      state.value = 'error';
      break;
  }
}

onMounted(() => {
  void load();
});
</script>

<template>
  <div class="page" data-testid="grades-index">
    <header class="page-header">
      <div>
        <h1 class="page-header__title">我的成绩</h1>
        <p class="page-header__desc">各实验已发布的成绩。</p>
      </div>
    </header>

    <div v-if="state === 'loading'" class="skeleton" style="height: 180px" aria-busy="true" />

    <section v-else-if="state === 'unauthorized'" class="state">
      <p class="state__title">登录后查看成绩</p>
      <p class="state__desc">成绩只对本人可见。</p>
      <button class="button button--primary" type="button" @click="login(route.fullPath)">登录</button>
    </section>

    <section v-else-if="state === 'error'" class="state">
      <p class="state__title">成绩加载失败</p>
      <p class="state__desc">{{ errorMessage }}</p>
      <button class="button" type="button" @click="load">重试</button>
    </section>

    <section v-else-if="grades.length === 0" class="state" data-testid="grades-empty">
      <p class="state__title">暂无已发布的成绩</p>
      <p class="state__desc">助教发布后会显示在这里。</p>
    </section>

    <div v-else class="grades-index__list">
      <section v-for="g in grades" :key="g.lab_id" class="section" data-testid="grades-index-lab">
        <div class="section__head">
          <RouterLink :to="`/labs/${encodeURIComponent(g.lab_id)}/grade`" class="section__title mono grades-index__lab">
            {{ g.lab_id }}
          </RouterLink>
        </div>
        <GradeDetail :grade="g" />
      </section>
    </div>
  </div>
</template>

<style scoped>
.grades-index__list {
  display: grid;
  gap: 32px;
}

.grades-index__lab:hover {
  color: var(--accent);
}
</style>
