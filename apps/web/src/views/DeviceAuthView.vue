<script setup lang="ts">
import { computed, nextTick, ref, type ComponentPublicInstance } from 'vue';

const rawQueryCode = (new URLSearchParams(window.location.search).get('user_code') ?? '')
  .replace(/[^a-zA-Z0-9]/g, '')
  .toUpperCase()
  .slice(0, 8);

const code = ref(Array.from({ length: 8 }, (_, index) => rawQueryCode[index] ?? ''));
const errorMessage = ref('');
const isSubmitting = ref(false);
const activeIndex = ref(Math.min(rawQueryCode.length, 7));
const inputs = ref<HTMLInputElement[]>([]);

const codeLength = computed(() => code.value.join('').length);
const formattedCode = computed(() => {
  const joined = code.value.join('');
  if (joined.length <= 4) {
    return joined;
  }
  return `${joined.slice(0, 4)}-${joined.slice(4)}`;
});

function setInputRef(index: number) {
  return (el: Element | ComponentPublicInstance | null) => {
    if (el instanceof HTMLInputElement) {
      inputs.value[index] = el;
    }
  };
}

function focusInput(index: number) {
  const next = inputs.value[index];
  if (!next) {
    return;
  }
  activeIndex.value = index;
  next.focus();
  setTimeout(() => next.select(), 0);
}

function handleInput(index: number, event: Event) {
  const target = event.target as HTMLInputElement | null;
  const nextValue = (target?.value ?? '').replace(/[^a-zA-Z0-9]/g, '').toUpperCase();
  code.value[index] = nextValue.slice(-1);
  if (target) {
    target.value = code.value[index];
  }
  if (errorMessage.value !== '') {
    errorMessage.value = '';
  }
  if (code.value[index] !== '' && index < code.value.length - 1) {
    focusInput(index + 1);
  }
}

function handleKeydown(index: number, event: KeyboardEvent) {
  if (event.key === 'Backspace' && code.value[index] === '' && index > 0) {
    event.preventDefault();
    code.value[index - 1] = '';
    focusInput(index - 1);
    return;
  }
  if (event.key === 'ArrowLeft' && index > 0) {
    event.preventDefault();
    focusInput(index - 1);
    return;
  }
  if (event.key === 'ArrowRight' && index < code.value.length - 1) {
    event.preventDefault();
    focusInput(index + 1);
    return;
  }
  if (event.key === 'Enter' && codeLength.value === 8) {
    event.preventDefault();
    submit();
  }
}

function handlePaste(index: number, event: ClipboardEvent) {
  event.preventDefault();
  const pasted = (event.clipboardData?.getData('text') ?? '')
    .replace(/[^a-zA-Z0-9]/g, '')
    .toUpperCase();
  if (pasted === '') {
    return;
  }
  for (let offset = 0; offset < pasted.length && index + offset < code.value.length; offset += 1) {
    code.value[index + offset] = pasted[offset];
  }
  if (errorMessage.value !== '') {
    errorMessage.value = '';
  }
  const nextIndex = Math.min(index + pasted.length, code.value.length - 1);
  nextTick(() => focusInput(nextIndex));
}

function submit() {
  if (codeLength.value !== 8) {
    errorMessage.value = '验证码无效或已过期，请检查终端中的验证码';
    return;
  }
  isSubmitting.value = true;
  window.location.assign(`/api/device/verify?user_code=${encodeURIComponent(formattedCode.value)}`);
}

function handleSubmit(event: Event) {
  event.preventDefault();
  submit();
}
</script>

<template>
  <main class="auth">
    <section class="auth__card">
      <div class="auth__brand"><span class="topnav__logo" aria-hidden="true">L</span>LabKit</div>
      <div>
        <h1 class="auth__title">授权命令行设备</h1>
        <p class="auth__desc">输入终端里 <code>labkit auth</code> 显示的 8 位验证码。</p>
      </div>
      <form class="device-auth__form" @submit="handleSubmit">
        <div class="code-group">
          <input
                v-for="index in 4"
                :key="index - 1"
                :ref="setInputRef(index - 1)"
                class="code-input"
                :class="{ filled: code[index - 1] !== '', error: errorMessage !== '' }"
                data-testid="user-code-cell"
                type="text"
                maxlength="1"
                autocomplete="off"
                :aria-label="`验证码第 ${index} 位`"
                :value="code[index - 1]"
                @focus="focusInput(index - 1)"
                @input="handleInput(index - 1, $event)"
                @keydown="handleKeydown(index - 1, $event)"
                @paste="handlePaste(index - 1, $event)"
              />
          <span class="code-sep" aria-hidden="true">–</span>
          <input
                v-for="index in 4"
                :key="4 + index - 1"
                :ref="setInputRef(4 + index - 1)"
                class="code-input"
                :class="{ filled: code[4 + index - 1] !== '', error: errorMessage !== '' }"
                data-testid="user-code-cell"
                type="text"
                maxlength="1"
                autocomplete="off"
                :aria-label="`验证码第 ${4 + index} 位`"
                :value="code[4 + index - 1]"
                @focus="focusInput(4 + index - 1)"
                @input="handleInput(4 + index - 1, $event)"
                @keydown="handleKeydown(4 + index - 1, $event)"
                @paste="handlePaste(4 + index - 1, $event)"
              />
        </div>
        <button class="button button--primary auth__wide" :disabled="codeLength < 8 || isSubmitting" type="submit">
          {{ isSubmitting ? '正在跳转…' : '确认授权' }}
        </button>
        <p v-if="errorMessage" class="notice notice--danger" role="alert">{{ errorMessage }}</p>
      </form>
      <p class="auth__foot">授权后，该设备的公钥会绑定到你的学号，可以在「个人设置」里查看。</p>
    </section>
  </main>
</template>

<style scoped>
.device-auth__form {
  display: grid;
  gap: 16px;
}

.code-group {
  display: flex;
  align-items: center;
  gap: 6px;
}

.code-sep {
  padding: 0 2px;
  color: var(--text-3);
}

.code-input {
  width: 0;
  min-width: 0;
  max-width: 44px;
  flex: 1 1 0;
  height: 48px;
  padding: 0;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius);
  background: var(--bg);
  color: var(--text);
  font-family: var(--font-mono);
  font-size: 20px;
  font-weight: 600;
  text-align: center;
  text-transform: uppercase;
  transition: border-color 140ms ease, box-shadow 140ms ease, transform 140ms var(--ease-out);
}

.code-input:focus {
  outline: none;
  border-color: var(--accent);
  box-shadow: var(--focus-ring);
}

.code-input.filled {
  animation: cell-fill 180ms var(--ease-out);
}

.code-input.error {
  border-color: var(--danger);
}

@keyframes cell-fill {
  50% {
    transform: scale(1.06);
  }
}
</style>
