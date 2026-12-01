<script setup lang="ts">
import { onMounted, ref } from 'vue';
import { RouterLink } from 'vue-router';
import { readAPIError, webClientHeaders } from '../lib/http';
import DeviceKeyRow from '../components/profile/DeviceKeyRow.vue';
import VerdictBadge from '../components/chrome/VerdictBadge.vue';
import { formatShortTime, problemPath } from '../lib/labs';
import { login, refreshSession } from '../lib/session';

type Key = {
  id: number;
  public_key: string;
  device_name: string;
  created_at: string;
};

type RecentSubmission = {
  id: string;
  lab_id: string;
  problem_id: string;
  status: string;
  created_at: string;
};

type UserProfile = {
  user_id: number;
  student_id: string;
  nickname: string;
  recent_activity?: RecentSubmission[];
};

const profile = ref<UserProfile | null>(null);
const nicknameDraft = ref('');
const saving = ref(false);

const keys = ref<Key[]>([]);
const loading = ref(true);
const error = ref<string | null>(null);
const unauthorized = ref(false);
const saved = ref(false);

async function loadProfile() {
  error.value = null;
  try {
    const response = await fetch('/api/profile', { credentials: 'include' });
    if (response.status === 401) {
      unauthorized.value = true;
      return;
    }
    if (!response.ok) {
      throw new Error(await readAPIError(response, '个人信息加载失败'));
    }
    const payload = (await response.json()) as UserProfile;
    profile.value = payload;
    nicknameDraft.value = payload.nickname ?? '';
  } catch (requestError) {
    error.value = requestError instanceof Error ? requestError.message : '个人信息加载失败';
  }
}

async function loadKeys() {
  loading.value = true;
  error.value = null;
  try {
    const response = await fetch('/api/keys', { credentials: 'include' });
    if (response.status === 401) {
      unauthorized.value = true;
      return;
    }
    if (!response.ok) {
      throw new Error(await readAPIError(response, `设备列表加载失败（${response.status}）`));
    }
    const payload = (await response.json()) as { keys?: Key[] };
    keys.value = payload.keys ?? [];
  } catch (requestError) {
    error.value = requestError instanceof Error ? requestError.message : '设备列表加载失败';
  } finally {
    loading.value = false;
  }
}

async function saveNickname() {
  if (saving.value) return;
  saving.value = true;
  saved.value = false;
  error.value = null;
  try {
    const response = await fetch('/api/profile', {
      method: 'PUT',
      credentials: 'include',
      headers: { 'Content-Type': 'application/json', ...webClientHeaders },
      body: JSON.stringify({ nickname: nicknameDraft.value })
    });
    if (!response.ok) {
      throw new Error(await readAPIError(response, '昵称保存失败'));
    }
    profile.value = (await response.json()) as UserProfile;
    nicknameDraft.value = profile.value.nickname ?? nicknameDraft.value;
    saved.value = true;
    // The nav shows the nickname; pick up the new one.
    void refreshSession();
  } catch (requestError) {
    error.value = requestError instanceof Error ? requestError.message : '昵称保存失败';
  } finally {
    saving.value = false;
  }
}

onMounted(() => {
  void loadProfile();
  void loadKeys();
});
</script>

<template>
  <div class="page profile-view" data-testid="page-shell">
    <header class="page-header">
      <div>
        <h1 class="page-header__title">个人设置</h1>
        <p class="page-header__desc">
          <template v-if="profile">学号 <span class="mono">{{ profile.student_id }}</span></template>
          <template v-else>&nbsp;</template>
        </p>
      </div>
    </header>

    <section v-if="unauthorized" class="state">
      <p class="state__title">登录后查看个人设置</p>
      <button type="button" class="button button--primary" @click="login()">登录</button>
    </section>

    <template v-else>
      <p v-if="error" class="notice notice--danger" role="alert">{{ error }}</p>

      <section class="settings-row">
        <div>
          <h2 class="settings-row__title">昵称</h2>
          <p class="settings-row__desc">显示在所有实验的排行榜上。</p>
        </div>
        <form class="profile-view__form" @submit.prevent="saveNickname">
          <label class="visually-hidden" for="nickname">昵称</label>
          <input id="nickname" v-model="nicknameDraft" class="input" autocomplete="nickname" @input="saved = false" />
          <button class="button profile-view__button" type="submit" :disabled="saving">
            {{ saving ? '保存中…' : '保存' }}
          </button>
          <Transition name="fade">
            <span v-if="saved" class="profile-view__saved">已保存</span>
          </Transition>
        </form>
      </section>

      <section class="settings-row">
        <div>
          <h2 class="settings-row__title">设备密钥</h2>
          <p class="settings-row__desc">用 <code>labkit auth</code> 授权过的设备。</p>
        </div>
        <div>
          <div v-if="loading" class="skeleton" style="height: 64px" />
          <p v-else-if="keys.length === 0" class="muted profile-view__empty">还没有授权过设备。在终端运行 <code>labkit auth</code> 即可添加。</p>
          <ul v-else class="profile-view__list">
            <li v-for="key in keys" :key="key.id">
              <DeviceKeyRow :device-key="key" :created-at="formatShortTime(key.created_at)" />
            </li>
          </ul>
        </div>
      </section>

      <section class="settings-row">
        <div>
          <h2 class="settings-row__title">最近提交</h2>
          <p class="settings-row__desc">所有实验里最近的提交。</p>
        </div>
        <div>
          <p v-if="(profile?.recent_activity?.length ?? 0) === 0" class="muted profile-view__empty">还没有提交。</p>
          <ul v-else class="profile-view__list">
            <li v-for="item in profile?.recent_activity" :key="item.id">
              <RouterLink :to="`${problemPath(item.lab_id, item.problem_id)}/history`" class="profile-view__activity">
                <VerdictBadge :value="item.status" />
                <span class="mono profile-view__lab">{{ item.lab_id }}/{{ item.problem_id }}</span>
                <span class="num muted">{{ formatShortTime(item.created_at) }}</span>
              </RouterLink>
            </li>
          </ul>
        </div>
      </section>
    </template>
  </div>
</template>

<style scoped>
.profile-view {
  gap: 0;
}

.profile-view > .page-header {
  margin-bottom: 32px;
}

.profile-view > .notice {
  margin-bottom: 20px;
}

.settings-row {
  display: grid;
  grid-template-columns: 240px minmax(0, 1fr);
  gap: 32px;
  padding: 28px 0;
  border-top: 1px solid var(--border);
}

.settings-row__title {
  font-size: 15px;
  font-weight: 600;
}

.settings-row__desc {
  margin-top: 4px;
  color: var(--text-3);
  font-size: 13px;
}

.profile-view__form {
  display: flex;
  align-items: center;
  gap: 8px;
  max-width: 460px;
}

.profile-view__form .input {
  flex: 1;
}

.profile-view__saved {
  color: var(--success);
  font-size: 13px;
  white-space: nowrap;
}

.profile-view__list {
  margin: 0;
  padding: 0;
  list-style: none;
  border: 1px solid var(--border);
  border-radius: var(--radius-lg);
  overflow: hidden;
}

.profile-view__list > li + li {
  border-top: 1px solid var(--border);
}

.profile-view__activity {
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 12px 16px;
  transition: background-color 120ms ease;
}

.profile-view__activity:hover {
  background: var(--bg-subtle);
}

.profile-view__lab {
  flex: 1;
  font-size: 13px;
}

.profile-view__activity .num {
  font-size: 13px;
}

.profile-view__empty {
  padding-top: 6px;
  font-size: 13.5px;
}

@media (max-width: 720px) {
  .settings-row {
    grid-template-columns: minmax(0, 1fr);
    gap: 12px;
  }
}
</style>
