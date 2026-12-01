<script setup lang="ts">
import { computed, ref } from 'vue';
import { RouterLink, useRoute, useRouter } from 'vue-router';
import { useSlidingIndicator } from '../../composables/useSlidingIndicator';

const props = defineProps<{
  tabs: Array<{ to: string; label: string }>;
  label: string;
}>();

const route = useRoute();
const router = useRouter();
const root = ref<HTMLElement | null>(null);

const activeIndex = computed(() =>
  props.tabs.findIndex((tab) => router.resolve(tab.to).path === route.path)
);

const { style, ready } = useSlidingIndicator(root, '.tabs__item--active', activeIndex);
</script>

<template>
  <nav ref="root" class="tabs" :aria-label="label">
    <RouterLink
      v-for="(tab, index) in tabs"
      :key="tab.to"
      :to="tab.to"
      class="tabs__item"
      :class="{ 'tabs__item--active': index === activeIndex }"
      :aria-current="index === activeIndex ? 'page' : undefined"
    >
      {{ tab.label }}
    </RouterLink>
    <span class="tabs__indicator" :class="{ 'is-ready': ready }" :style="style" aria-hidden="true" />
  </nav>
</template>
