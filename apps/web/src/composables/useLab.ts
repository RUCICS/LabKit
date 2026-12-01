import { ref, watch, type WatchSource } from 'vue';
import { readAPIError } from '../lib/http';
import type { Lab } from '../lib/labs';

export type LabLoadState = 'loading' | 'ready' | 'not-found' | 'error';

/**
 * Loads `GET /api/labs/{lab}` whenever the id changes. The session cookie is
 * sent so a signed-in viewer also gets their standing on every problem. The
 * API answers 404 both for an unknown lab and for one not yet visible.
 */
export function useLab(labId: WatchSource<string>) {
  const lab = ref<Lab | null>(null);
  const state = ref<LabLoadState>('loading');
  const error = ref('');
  let requestSeq = 0;

  async function load(id: string) {
    const requestId = ++requestSeq;
    lab.value = null;
    state.value = 'loading';
    error.value = '';
    try {
      const response = await fetch(`/api/labs/${encodeURIComponent(id)}`, { credentials: 'include' });
      if (requestId !== requestSeq) return;
      if (response.status === 404) {
        state.value = 'not-found';
        return;
      }
      if (!response.ok) {
        throw new Error(await readAPIError(response, '实验信息加载失败'));
      }
      const next = (await response.json()) as Lab;
      if (requestId !== requestSeq) return;
      lab.value = next;
      state.value = 'ready';
    } catch (requestError) {
      if (requestId !== requestSeq) return;
      error.value = requestError instanceof Error ? requestError.message : '实验信息加载失败';
      state.value = 'error';
    }
  }

  watch(labId, (id) => void load(id), { immediate: true });

  return { lab, state, error };
}
