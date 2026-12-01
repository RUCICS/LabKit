<script setup lang="ts">
import { ref } from 'vue';
import { useRouter } from 'vue-router';
import { sessionToken, rememberToken } from '../lib/admin';

const token = ref('');
const remember = ref(false);
const error = ref('');
const router = useRouter();

function submit() {
  error.value = '';
  const value = token.value.trim();
  if (!value) {
    error.value = '请输入管理员令牌。';
    return;
  }
  if (remember.value) {
    rememberToken(value);
  } else {
    sessionToken(value);
  }
  void router.push({ name: 'admin-labs' });
}
</script>

<template>
  <main class="auth" data-testid="admin-login">
    <section class="auth__card">
      <div class="auth__brand"><span class="topnav__logo" aria-hidden="true">L</span>LabKit</div>
      <div>
        <h1 class="auth__title">管理后台</h1>
        <p class="auth__desc">输入管理员令牌继续。</p>
      </div>
      <form class="admin-login__form" @submit.prevent="submit">
        <label class="field">
          <span>管理员令牌</span>
          <input v-model="token" type="password" autocomplete="current-password" placeholder="admin_sk_…" />
        </label>
        <label class="admin-login__remember">
          <input v-model="remember" type="checkbox" />
          <span>在这台设备上记住<span class="muted">（存于 localStorage，仅限可信设备）</span></span>
        </label>
        <p v-if="error" class="notice notice--danger" role="alert">{{ error }}</p>
        <button type="submit" class="button button--primary auth__wide">进入后台</button>
      </form>
    </section>
  </main>
</template>

<style scoped>
.admin-login__form {
  display: grid;
  gap: 16px;
}

.admin-login__remember {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  color: var(--text-2);
  font-size: 13px;
  cursor: pointer;
}

.admin-login__remember input {
  margin-top: 4px;
}
</style>
