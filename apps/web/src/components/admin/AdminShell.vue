<script setup lang="ts">
import { ref, computed } from 'vue';
import { RouterLink, useRouter } from 'vue-router';
import { readAdminToken, sessionToken, clearAdminToken } from '../../lib/admin';

const router = useRouter();
const tokenInputVisible = ref(false);
const tokenDraft = ref('');

const isAuthenticated = computed(() => readAdminToken() !== '');

function showTokenInput() {
  tokenDraft.value = '';
  tokenInputVisible.value = true;
}

function saveToken() {
  const value = tokenDraft.value.trim();
  if (value) {
    sessionToken(value);
  }
  tokenInputVisible.value = false;
}

function logout() {
  clearAdminToken();
  void router.push({ name: 'admin-login' });
}
</script>

<template>
  <div class="page admin-shell" data-testid="admin-shell">
    <div class="admin-shell__bar">
      <nav class="admin-shell__crumbs" aria-label="面包屑">
        <RouterLink :to="{ name: 'admin-labs' }">管理后台</RouterLink>
        <slot name="crumbs" />
      </nav>
      <div class="admin-shell__token">
        <form v-if="tokenInputVisible" class="admin-shell__token-form" @submit.prevent="saveToken">
          <input v-model="tokenDraft" type="password" class="input admin-shell__token-input" placeholder="新的管理员令牌" autofocus />
          <button type="submit" class="button button--sm">保存</button>
          <button type="button" class="button button--sm button--ghost" @click="tokenInputVisible = false">取消</button>
        </form>
        <template v-else>
          <span class="pill" :class="isAuthenticated ? 'pill--success' : 'pill--muted'">
            <span class="pill__dot" aria-hidden="true" />{{ isAuthenticated ? '管理员令牌已生效' : '未设置令牌' }}
          </span>
          <button type="button" class="button button--sm button--ghost" @click="showTokenInput">更换</button>
          <button type="button" class="button button--sm button--ghost" @click="logout">退出</button>
        </template>
      </div>
    </div>
    <slot />
  </div>
</template>

<style scoped>
.admin-shell {
  gap: 24px;
}

.admin-shell__bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px;
  min-height: 28px;
}

.admin-shell__crumbs {
  display: flex;
  align-items: center;
  gap: 6px;
  color: var(--text-3);
  font-size: 13px;
}

.admin-shell__crumbs a:hover {
  color: var(--text);
}

.admin-shell__token,
.admin-shell__token-form {
  display: flex;
  align-items: center;
  gap: 4px;
}

.admin-shell__token-input {
  width: 220px;
  height: 28px;
  font-size: 13px;
}
</style>
