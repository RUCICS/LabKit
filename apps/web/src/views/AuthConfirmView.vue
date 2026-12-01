<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue';
import { Check, TriangleAlert } from 'lucide-vue-next';

const params = new URLSearchParams(window.location.search);
const isWebSessionRecovery = computed(() => params.get('mode') === 'web-session');
const studentId = computed(() => params.get('student_id') ?? '');
const userKeyId = computed(() => params.get('user_key_id') ?? '');
const hasConfirmation = computed(
  () => isWebSessionRecovery.value || (studentId.value !== '' && userKeyId.value !== '')
);

const secondsRemaining = ref(5);
const autoCloseFailed = ref(false);
let countdownTimer: number | null = null;
let closeFallbackTimer: number | null = null;

function clearTimers() {
  if (countdownTimer !== null) {
    window.clearInterval(countdownTimer);
    countdownTimer = null;
  }
  if (closeFallbackTimer !== null) {
    window.clearTimeout(closeFallbackTimer);
    closeFallbackTimer = null;
  }
}

onMounted(() => {
  if (!hasConfirmation.value) {
    return;
  }

  countdownTimer = window.setInterval(() => {
    secondsRemaining.value -= 1;
    if (secondsRemaining.value > 0) {
      return;
    }
    clearTimers();
    window.close();
    closeFallbackTimer = window.setTimeout(() => {
      autoCloseFailed.value = true;
    }, 200);
  }, 1000);
});

onBeforeUnmount(() => {
  clearTimers();
});
</script>

<template>
  <main class="auth">
    <section class="auth__card">
      <div class="auth__brand"><span class="topnav__logo" aria-hidden="true">L</span>LabKit</div>
      <div v-if="hasConfirmation" class="confirm">
        <span class="confirm__icon confirm__icon--ok" aria-hidden="true"><Check :size="22" :stroke-width="2.6" /></span>
        <div>
          <h1 class="auth__title">{{ isWebSessionRecovery ? '浏览器会话已恢复' : '设备已授权' }}</h1>
          <p class="auth__desc">
            <template v-if="isWebSessionRecovery">现在可以回到 LabKit 继续操作。</template>
            <template v-else>公钥已绑定到学号 <b class="mono">{{ studentId }}</b>（Key {{ userKeyId }}），现在可以回到终端使用 LabKit。</template>
          </p>
        </div>
        <p class="auth__foot">
          {{ autoCloseFailed ? '页面没有自动关闭，可以直接关掉这个标签页。' : `页面将在 ${Math.max(secondsRemaining, 0)} 秒后关闭` }}
        </p>
      </div>
      <div v-else class="confirm">
        <span class="confirm__icon confirm__icon--warn" aria-hidden="true"><TriangleAlert :size="22" :stroke-width="2.4" /></span>
        <div>
          <h1 class="auth__title">授权未完成</h1>
          <p class="auth__desc">缺少必要参数，请回到终端重新运行 <code>labkit auth</code>。</p>
        </div>
      </div>
    </section>
  </main>
</template>

<style scoped>
.confirm {
  display: grid;
  gap: 16px;
}

.confirm__icon {
  display: grid;
  place-items: center;
  width: 44px;
  height: 44px;
  border-radius: 50%;
  animation: confirm-pop 420ms var(--ease-out) 120ms both;
}

.confirm__icon--ok {
  background: var(--success-soft);
  color: var(--success);
}

.confirm__icon--warn {
  background: var(--warning-soft);
  color: var(--warning);
}

@keyframes confirm-pop {
  from {
    opacity: 0;
    transform: scale(0.6);
  }
  to {
    opacity: 1;
    transform: none;
  }
}
</style>
