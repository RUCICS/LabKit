<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue';
import { RouterLink, useRoute } from 'vue-router';
import { formatDate, labPath, problemPath, lateEnd, problemWindow, type Lab, type Problem } from '../../lib/labs';

const props = defineProps<{
  lab: Lab;
  problemId: string;
}>();

const route = useRoute();
const open = ref(false);
const root = ref<HTMLElement | null>(null);

function statusLine(problem: Problem) {
  const window = problemWindow(problem);
  switch (problem.phase) {
    case 'upcoming':
      return `${formatDate(window.open)}开放`;
    case 'late':
      return `补交中 · ${formatDate(lateEnd(window))}结束`;
    case 'closed':
      return `已结束 · ${formatDate(window.close)}截止`;
    default:
      return `进行中 · ${formatDate(window.close)}截止`;
  }
}

function close() {
  open.value = false;
}

function onDocClick(event: MouseEvent) {
  if (event.target instanceof Node && root.value?.contains(event.target)) return;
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

// Picking an entry navigates; the menu must not survive into the next page.
watch(() => route.fullPath, close);

onBeforeUnmount(() => {
  document.removeEventListener('click', onDocClick);
  document.removeEventListener('keydown', onKey);
});
</script>

<template>
  <span ref="root" class="switcher">
    <button
      type="button"
      class="switcher__chip"
      :class="{ 'is-open': open }"
      :aria-expanded="open"
      aria-haspopup="menu"
      aria-label="切换题目"
      data-testid="problem-switcher"
      @click="open = !open"
    >
      {{ problemId }}
      <svg width="12" height="12" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><path d="M4 6l4 4 4-4" /></svg>
    </button>
    <Transition name="menu">
      <span v-if="open" class="switcher__menu" role="menu" data-testid="problem-switcher-menu">
        <RouterLink
          v-for="problem in lab.problems"
          :key="problem.id"
          :to="problemPath(lab.id, problem.id)"
          class="switcher__item"
          :class="{ 'is-current': problem.id === problemId }"
          :aria-current="problem.id === problemId ? 'page' : undefined"
          role="menuitem"
        >
          <span class="mono switcher__label">{{ problem.id }}</span>
          <span class="switcher__name">{{ problem.name }}</span>
          <small>{{ statusLine(problem) }}</small>
        </RouterLink>
        <span class="switcher__divider" role="separator" />
        <RouterLink :to="labPath(lab.id)" class="switcher__item" role="menuitem">
          <span />
          <span class="switcher__overview">实验概览</span>
          <small />
        </RouterLink>
      </span>
    </Transition>
  </span>
</template>

<style scoped>
.switcher {
  position: relative;
  display: inline-flex;
}

.switcher__chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  height: 22px;
  margin: -1px 0;
  padding: 0 6px 0 7px;
  border: 0;
  border-radius: var(--radius-sm);
  background: var(--bg-muted);
  color: var(--text);
  font: inherit;
  font-weight: 500;
  cursor: pointer;
  transition: background-color 120ms ease;
}

.switcher__chip:hover,
.switcher__chip.is-open {
  background: var(--border);
}

.switcher__chip svg {
  transition: transform 160ms var(--ease-out);
}

.switcher__chip.is-open svg {
  transform: rotate(180deg);
}

.switcher__menu {
  position: absolute;
  top: calc(100% + 6px);
  left: 0;
  z-index: 30;
  width: 300px;
  padding: 6px;
  border: 1px solid var(--border);
  border-radius: 10px;
  background: var(--bg);
  box-shadow: var(--shadow-lg);
  transform-origin: top left;
}

.switcher__item {
  display: grid;
  grid-template-columns: 28px minmax(0, 1fr) auto;
  align-items: center;
  gap: 6px;
  padding: 7px 8px;
  border-radius: var(--radius-sm);
  color: var(--text);
  font-size: 13.5px;
  transition: background-color 100ms ease;
}

.switcher__item:hover,
.switcher__item.is-current {
  background: var(--bg-subtle);
}

.switcher__label {
  color: var(--text-3);
  font-size: 12.5px;
  overflow: hidden;
  text-overflow: ellipsis;
}

.switcher__name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.switcher__overview {
  color: var(--text-2);
}

.switcher__item small {
  color: var(--text-3);
  font-size: 12px;
  white-space: nowrap;
}

.switcher__divider {
  display: block;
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

@media (max-width: 720px) {
  .switcher__menu {
    width: min(300px, calc(100vw - 32px));
  }
}
</style>
