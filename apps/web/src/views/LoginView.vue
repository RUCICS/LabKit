<script setup lang="ts">
import { computed, onMounted } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { isAuthenticated, login, refreshSession, sessionUser } from '../lib/session';

const route = useRoute();
const router = useRouter();

const nextPath = computed(() => {
  const raw = route.query.next;
  const value = typeof raw === 'string' ? raw : '';
  return value.startsWith('/') && !value.startsWith('//') ? value : '/';
});

function signIn() {
  login(nextPath.value);
}

function goNext() {
  void router.push(nextPath.value);
}

onMounted(() => {
  void refreshSession();
});
</script>

<template>
  <main class="auth" data-testid="login-view">
    <section class="auth__card">
      <div class="auth__brand"><span class="topnav__logo" aria-hidden="true">L</span>LabKit</div>
      <div v-if="isAuthenticated">
        <h1 class="auth__title">已登录</h1>
        <p class="auth__desc">当前账号：<span class="mono">{{ sessionUser?.student_id }}</span></p>
      </div>
      <div v-else>
        <h1 class="auth__title">登录 LabKit</h1>
        <p class="auth__desc">使用学校统一身份认证登录。</p>
      </div>
      <button v-if="isAuthenticated" class="button button--primary auth__wide" type="button" @click="goNext">继续</button>
      <button v-else class="button button--primary auth__wide" type="button" data-testid="sign-in" @click="signIn">
        微人大登录
      </button>
    </section>
  </main>
</template>
