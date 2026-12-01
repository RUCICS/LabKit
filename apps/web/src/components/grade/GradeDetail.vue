<script setup lang="ts">
import { computed } from 'vue';
import type { FinalGrade } from '../../lib/grade';
import { formatDateTime } from '../../lib/labs';

const props = defineProps<{ grade: FinalGrade }>();

const hasTotal = computed(() => Boolean(props.grade.total && props.grade.total.trim()));
const items = computed(() => props.grade.items ?? []);
const remark = computed(() => props.grade.remark?.trim() ?? '');
const updatedAt = computed(() => formatDateTime(Date.parse(props.grade.updated_at ?? '')));
</script>

<template>
  <article class="grade-card" data-testid="grade-detail">
    <header class="grade-card__head">
      <div>
        <div class="grade-card__label">总评</div>
        <div v-if="hasTotal" class="grade-card__total num" data-testid="grade-total">{{ grade.total }}</div>
        <div v-else class="grade-card__total grade-card__total--none">—</div>
      </div>
      <p v-if="grade.updated_at" class="grade-card__updated">助教导入 · {{ updatedAt }} 更新</p>
    </header>

    <dl v-if="items.length" class="grade-card__items">
      <div v-for="(item, index) in items" :key="`${item.label}-${index}`" class="grade-card__item">
        <dt>{{ item.label }}</dt>
        <dd>{{ item.value }}</dd>
      </div>
    </dl>

    <p v-if="remark" class="grade-card__remark"><span>备注</span>{{ remark }}</p>
  </article>
</template>

<style scoped>
.grade-card {
  overflow: hidden;
  border: 1px solid var(--border);
  border-radius: var(--radius-lg);
}

.grade-card__head {
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 16px;
  padding: 22px 22px 18px;
}

.grade-card__label {
  color: var(--text-3);
  font-size: 13px;
}

.grade-card__total {
  font-size: 40px;
  font-weight: 650;
  line-height: 1.15;
  letter-spacing: -0.02em;
}

.grade-card__total--none {
  color: var(--text-3);
}

.grade-card__updated {
  color: var(--text-3);
  font-size: 13px;
}

.grade-card__items {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(140px, 1fr));
  border-top: 1px solid var(--border);
}

.grade-card__item {
  padding: 14px 22px;
  box-shadow: -1px 0 0 var(--border);
}

.grade-card__item dt {
  color: var(--text-3);
  font-size: 12.5px;
}

.grade-card__item dd {
  margin-top: 2px;
  font-family: var(--font-mono);
  font-size: 16px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

.grade-card__remark {
  padding: 14px 22px;
  border-top: 1px solid var(--border);
  background: var(--bg-subtle);
  color: var(--text-2);
  font-size: 13.5px;
}

.grade-card__remark span {
  margin-right: 12px;
  color: var(--text-3);
}
</style>
