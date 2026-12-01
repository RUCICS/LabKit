<script setup lang="ts">
import { materialURL } from '../../lib/labs';

defineProps<{
  labId: string;
  names: string[];
}>();
</script>

<template>
  <ul class="materials" data-testid="material-links">
    <li v-for="name in names" :key="name">
      <a :href="materialURL(labId, name)" :download="name" class="materials__link">
        <svg width="15" height="15" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" aria-hidden="true">
          <path d="M8 2.5v8M4.5 7L8 10.5 11.5 7M2.5 13.5h11" />
        </svg>
        <span class="mono">{{ name }}</span>
      </a>
    </li>
  </ul>
</template>

<style scoped>
.materials {
  display: grid;
  gap: 6px;
  margin: 0;
  padding: 0;
  list-style: none;
}

.materials__link {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 7px 10px;
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  color: var(--text);
  font-size: 13px;
  text-decoration: none;
}

.materials__link:hover {
  border-color: var(--accent);
  color: var(--accent);
}
</style>
