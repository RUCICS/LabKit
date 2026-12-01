import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createApp, defineComponent, h, nextTick } from 'vue';
import { createMemoryHistory, createRouter } from 'vue-router';
import SubmitView from './SubmitView.vue';
import { json as jsonResponse, makeLab, makeProblem } from '../test/fixtures';

async function flushPromises() {
  for (let i = 0; i < 4; i++) {
    await Promise.resolve();
  }
  await nextTick();
}

const perfLab = makeLab({
  id: 'perf',
  name: 'Perf Lab',
  problems: [
    makeProblem({ id: 'p1', name: 'Edge Detection', submit: { files: ['kernel.c'], max_size: '256KB' } }),
    makeProblem({ id: 'p2', name: 'Range Query', submit: { files: ['query.c'], max_size: '256KB' } })
  ]
});

async function mountSubmit() {
  const el = document.createElement('div');
  document.body.appendChild(el);
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/:pathMatch(.*)*', component: { render: () => null } }]
  });
  await router.push('/labs/perf/p1/submit');
  await router.isReady();
  const app = createApp(defineComponent({ render: () => h(SubmitView, { labId: 'perf', problemId: 'p1' }) }));
  app.use(router);
  app.mount(el);
  await flushPromises();
  return {
    router,
    unmount() {
      app.unmount();
      el.remove();
    }
  };
}

beforeEach(() => {
  document.body.innerHTML = '';
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('SubmitView', () => {
  it('shows the manifest rules and opens the new submission in the records tab after submitting', async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === '/api/labs/perf') return jsonResponse(perfLab);
      if (url === '/api/labs/perf/problems/p1/history') {
        return jsonResponse({ submissions: [], quota: { daily: 10, used: 7, left: 3, reset_hint: '00:00 Asia/Shanghai' } });
      }
      if (url === '/api/labs/perf/problems/p1/submit' && init?.method === 'POST') {
        return jsonResponse({ id: 'sub-9', status: 'queued' }, 201);
      }
      throw new Error(`unexpected fetch ${url}`);
    });
    vi.stubGlobal('fetch', fetchMock);

    const view = await mountSubmit();

    const text = document.body.textContent ?? '';
    expect(text).toContain('提交新版本');
    expect(text).toContain('256KB');
    expect(text).toContain('3 / 10 次');
    expect(text).toContain('P1 · Edge Detection');
    expect(text).toContain('labkit submit p1');
    expect(document.querySelector('[data-testid="problem-switcher"]')?.textContent).toContain('P1');

    const input = document.querySelector<HTMLInputElement>('[data-testid="pick-kernel.c"]')!;
    Object.defineProperty(input, 'files', { value: [new File(['int x;'], 'k.c')], configurable: true });
    input.dispatchEvent(new Event('change'));
    await nextTick();
    document.querySelector('form')!.dispatchEvent(new Event('submit', { cancelable: true }));
    await vi.waitFor(() => expect(view.router.currentRoute.value.path).toBe('/labs/perf/p1/history'));

    expect(fetchMock).toHaveBeenCalledWith('/api/labs/perf/problems/p1/submit', expect.objectContaining({ method: 'POST' }));

    expect(view.router.currentRoute.value.path).toBe('/labs/perf/p1/history');
    expect(view.router.currentRoute.value.query.submitted).toBe('sub-9');

    view.unmount();
  });

  it('asks a signed-out visitor to sign in instead of showing the form', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL) =>
        String(input) === '/api/labs/perf' ? jsonResponse(perfLab) : jsonResponse({ error: { message: 'unauthorized' } }, 401)
      )
    );

    const view = await mountSubmit();

    expect(document.body.textContent).toContain('登录后才能提交');
    expect(document.querySelector('[data-testid="submit-panel"]')).toBeNull();

    view.unmount();
  });

  it('reports a problem the lab does not have', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL) =>
        String(input) === '/api/labs/perf' ? jsonResponse(makeLab({ id: 'perf', problems: [makeProblem({ id: 'p2' })] })) : jsonResponse({ quota: null })
      )
    );

    const view = await mountSubmit();

    expect(document.querySelector('[data-testid="problem-not-found"]')).not.toBeNull();
    expect(document.querySelector('[data-testid="submit-panel"]')).toBeNull();

    view.unmount();
  });
});
