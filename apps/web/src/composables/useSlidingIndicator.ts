import { nextTick, onBeforeUnmount, onMounted, ref, watch, type Ref, type WatchSource } from 'vue';

/**
 * Positions an indicator (tab underline, segmented thumb) under the active
 * item of `container` and lets CSS transition it between items. The first
 * placement happens without a transition so it does not slide in from 0.
 */
export function useSlidingIndicator(container: Ref<HTMLElement | null>, activeSelector: string, trigger: WatchSource) {
  const style = ref<Record<string, string>>({ opacity: '0' });
  const ready = ref(false);

  function measure() {
    const active = container.value?.querySelector<HTMLElement>(activeSelector);
    if (!active) {
      style.value = { ...style.value, opacity: '0' };
      return;
    }
    style.value = {
      opacity: '1',
      width: `${active.offsetWidth}px`,
      transform: `translateX(${active.offsetLeft}px)`
    };
    if (!ready.value) {
      requestAnimationFrame(() => {
        ready.value = true;
      });
    }
  }

  let observer: ResizeObserver | null = null;

  onMounted(() => {
    void nextTick(measure);
    if (typeof ResizeObserver !== 'undefined' && container.value) {
      observer = new ResizeObserver(() => measure());
      observer.observe(container.value);
    }
  });

  onBeforeUnmount(() => observer?.disconnect());

  watch(trigger, () => void nextTick(measure), { flush: 'post' });

  return { style, ready };
}
