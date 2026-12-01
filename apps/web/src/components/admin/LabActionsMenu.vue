<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue';

type Action = 'reset-daily' | 'grant-bonus' | 'reset-bonus';

const props = defineProps<{
  labId: string;
  problemId: string;
}>();

/** Identifies this problem's menu in test ids and labels. */
const target = computed(() => `${props.labId}-${props.problemId}`);

const emit = defineEmits<{
  (e: 'pick', action: Action): void;
}>();

const open = ref(false);
const root = ref<HTMLElement | null>(null);

function toggle() {
  open.value = !open.value;
}

function close() {
  open.value = false;
}

function pick(action: Action) {
  close();
  emit('pick', action);
}

function onDocClick(event: MouseEvent) {
  if (!open.value || !root.value) return;
  if (event.target instanceof Node && root.value.contains(event.target)) return;
  close();
}

function onKey(event: KeyboardEvent) {
  if (event.key === 'Escape') close();
}

watch(open, (next) => {
  if (next) {
    document.addEventListener('click', onDocClick);
    document.addEventListener('keydown', onKey);
  } else {
    document.removeEventListener('click', onDocClick);
    document.removeEventListener('keydown', onKey);
  }
});

onBeforeUnmount(() => {
  document.removeEventListener('click', onDocClick);
  document.removeEventListener('keydown', onKey);
});
</script>

<template>
  <div ref="root" class="lab-actions" :data-testid="`lab-actions-${target}`">
    <button
      type="button"
      class="button button--sm button--ghost button--icon lab-actions__trigger"
      :class="{ 'is-open': open }"
      :aria-expanded="open"
      :aria-haspopup="true"
      :aria-label="`${labId}/${problemId} 的更多操作`"
      :data-testid="`lab-actions-trigger-${target}`"
      @click.stop="toggle"
    >
      ⋯
    </button>
    <Transition name="menu">
      <div v-if="open" class="lab-actions__menu" role="menu">
        <button type="button" class="lab-actions__item" role="menuitem" :data-testid="`lab-actions-${target}-reset-daily`" @click="pick('reset-daily')">
          重置今日配额
          <span class="lab-actions__sub">清空本题所有人今天的已用次数</span>
        </button>
        <button type="button" class="lab-actions__item" role="menuitem" :data-testid="`lab-actions-${target}-grant-bonus`" @click="pick('grant-bonus')">
          发放额外次数
          <span class="lab-actions__sub">给本题每位参与者增加若干次</span>
        </button>
        <div class="lab-actions__divider" role="separator" />
        <button type="button" class="lab-actions__item lab-actions__item--danger" role="menuitem" :data-testid="`lab-actions-${target}-reset-bonus`" @click="pick('reset-bonus')">
          清零额外次数
          <span class="lab-actions__sub">移除本题所有额外次数</span>
        </button>
      </div>
    </Transition>
  </div>
</template>

<style scoped>
.lab-actions {
  position: relative;
  display: inline-block;
}

.lab-actions__trigger.is-open {
  background: var(--bg-muted);
  color: var(--text);
}

.lab-actions__menu {
  position: absolute;
  top: calc(100% + 6px);
  right: 0;
  z-index: 30;
  width: 248px;
  padding: 6px;
  border: 1px solid var(--border);
  border-radius: 10px;
  background: var(--bg);
  box-shadow: var(--shadow-lg);
  text-align: left;
  transform-origin: top right;
}

.lab-actions__item {
  display: block;
  width: 100%;
  padding: 8px 10px;
  border: 0;
  border-radius: var(--radius-sm);
  background: none;
  color: var(--text);
  font-size: 13.5px;
  text-align: left;
  cursor: pointer;
  transition: background-color 100ms ease;
}

.lab-actions__item:hover {
  background: var(--bg-subtle);
}

.lab-actions__item--danger {
  color: var(--danger);
}

.lab-actions__sub {
  display: block;
  color: var(--text-3);
  font-size: 12px;
}

.lab-actions__divider {
  height: 1px;
  margin: 4px 0;
  background: var(--border);
}

.menu-enter-active,
.menu-leave-active {
  transition: opacity 140ms ease, transform 180ms var(--ease-out);
}

.menu-enter-from,
.menu-leave-to {
  opacity: 0;
  transform: scale(0.97) translateY(-4px);
}
</style>
