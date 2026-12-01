<script setup lang="ts">
import { computed } from 'vue';
import { labPhaseLabel, labPhaseTone, type LabPhase } from '../../lib/labs';

const props = defineProps<{
  phase: LabPhase;
}>();

const tone = computed(() => labPhaseTone(props.phase));
</script>

<template>
  <span class="pill" :class="[`pill--${tone}`, { 'pill--live': phase === 'open' }]" :data-phase="phase">
    <span class="pill__dot" aria-hidden="true" />
    {{ labPhaseLabel(phase) }}
  </span>
</template>
