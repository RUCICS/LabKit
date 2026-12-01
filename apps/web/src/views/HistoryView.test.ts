import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createApp, defineComponent, h, nextTick } from 'vue';
import { createMemoryHistory, createRouter } from 'vue-router';
import HistoryView from './HistoryView.vue';
import type { LeaderboardLabDetail } from '../components/board/types';

async function flushPromises() {
  await Promise.resolve();
  await Promise.resolve();
  await nextTick();
}

function jsonResponse(payload: unknown, status = 200) {
  return {
    ok: status >= 200 && status < 300,
    status,
    json: async () => payload,
    text: async () => JSON.stringify(payload)
  } as Response;
}

const perfLab: LeaderboardLabDetail = {
  id: 'perf',
  name: 'Perf',
  manifest: {
    Metrics: [{ ID: 'speedup', Name: 'Speedup', Sort: 'desc', Unit: 'x' }],
    Board: { RankBy: 'speedup' },
    Schedule: { Open: '2026-01-01T00:00:00Z', Close: '2099-01-01T00:00:00Z' },
    Submit: { Files: ['kernel.c'], MaxSize: '1MB' }
  }
};

/** HistoryView is a tab of the lab layout, which passes the lab id and detail down. */
async function mountHistory(labId = 'perf', lab: LeaderboardLabDetail | null = perfLab, query = '') {
  const el = document.createElement('div');
  document.body.appendChild(el);
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/labs/:labID/:tab', component: { render: () => null } }]
  });
  await router.push(`/labs/${labId}/history${query}`);
  await router.isReady();
  const app = createApp(defineComponent({ render: () => h(HistoryView, { labId, lab }) }));
  app.use(router);
  app.mount(el);
  await flushPromises();
  return {
    unmount() {
      app.unmount();
      el.remove();
    }
  };
}

function rowToggle(index: number) {
  return document.querySelectorAll<HTMLButtonElement>('[data-testid="history-item"] button')[index];
}

beforeEach(() => {
  document.body.innerHTML = '';
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe('HistoryView', () => {
  it('lists submissions with their scores and expands a detail with the evaluator report', async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith('/api/labs/perf/history')) {
        return jsonResponse({
          submissions: [
            { id: '22222222-2222-7222-8222-222222222222', status: 'queued', created_at: '2026-03-31T11:00:00Z' },
            {
              id: '11111111-1111-7111-8111-111111111111',
              status: 'done',
              verdict: 'scored',
              created_at: '2026-03-31T10:00:00Z',
              finished_at: '2026-03-31T10:02:00Z',
              scores: [{ metric_id: 'speedup', value: 8.06 }]
            },
            {
              id: '33333333-3333-7333-8333-333333333333',
              status: 'done',
              verdict: 'build_failed',
              message: "kernel.c:42:5: error: use of undeclared identifier '__m256i'",
              created_at: '2026-03-31T09:00:00Z'
            }
          ],
          quota: { daily: 3, used: 1, left: 2, reset_hint: '00:00 Asia/Shanghai' }
        });
      }
      if (url.endsWith('/api/labs/perf/submissions/11111111-1111-7111-8111-111111111111')) {
        return jsonResponse({
          id: '11111111-1111-7111-8111-111111111111',
          status: 'done',
          verdict: 'scored',
          created_at: '2026-03-31T10:00:00Z',
          scores: [{ metric_id: 'speedup', value: 8.06 }],
          detail: { format: 'markdown', content: '### Timing\n\n| run | time (s) |\n|---|---|\n| 1 | 0.0412 |' }
        });
      }
      throw new Error(`unexpected fetch ${url}`);
    });
    vi.stubGlobal('fetch', fetchMock);

    const view = await mountHistory();

    const text = document.body.textContent ?? '';
    expect(text).toContain('共 3 次');
    expect(text).toContain('今日剩余 2 / 3 次');
    expect(text).toContain('排队中');
    expect(text).toContain('编译失败');
    expect(text).toContain("use of undeclared identifier '__m256i'");
    // The score is in the list itself, with the metric's name and unit.
    expect(document.querySelectorAll('[data-testid="history-item"]')[1]?.textContent).toContain('Speedup 8.06x');

    rowToggle(1).click();
    await flushPromises();

    expect(rowToggle(1).getAttribute('aria-expanded')).toBe('true');
    const detail = document.querySelectorAll('[data-testid="history-detail"]')[1];
    expect(detail?.querySelector('table')?.textContent).toContain('0.0412');

    view.unmount();
  });

  it('polls until pending submissions finish', async () => {
    vi.useFakeTimers();
    let historyCalls = 0;
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith('/api/labs/perf/history')) {
        historyCalls++;
        const status = historyCalls === 1 ? 'queued' : 'done';
        return jsonResponse({
          submissions: [{ id: '33333333-3333-7333-8333-333333333333', status, created_at: '2026-12-01T10:00:00Z' }],
          quota: { daily: 5, used: 1, left: 4, reset_hint: '' }
        });
      }
      return jsonResponse({ error: { message: 'not found' } }, 404);
    });
    vi.stubGlobal('fetch', fetchMock);

    const view = await mountHistory();
    await flushPromises();
    expect(historyCalls).toBe(1);

    await vi.advanceTimersByTimeAsync(3000);
    await flushPromises();
    expect(historyCalls).toBe(2);

    // The submission has finished, so no further polling is scheduled.
    await vi.advanceTimersByTimeAsync(10000);
    expect(historyCalls).toBe(2);

    view.unmount();
  });

  it('refetches an expanded detail once its submission finishes', async () => {
    vi.useFakeTimers();
    const id = '44444444-4444-7444-8444-444444444444';
    let finished = false;
    let detailCalls = 0;
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith('/api/labs/perf/history')) {
        return jsonResponse({
          submissions: [{ id, status: finished ? 'done' : 'queued', verdict: finished ? 'scored' : undefined, created_at: '2026-12-01T10:00:00Z' }]
        });
      }
      if (url.endsWith(`/api/labs/perf/submissions/${id}`)) {
        detailCalls++;
        return jsonResponse(
          finished
            ? { id, status: 'done', verdict: 'scored', created_at: '2026-12-01T10:00:00Z', scores: [{ metric_id: 'speedup', value: 3.5 }] }
            : { id, status: 'queued', created_at: '2026-12-01T10:00:00Z' }
        );
      }
      return jsonResponse({ error: { message: 'not found' } }, 404);
    });
    vi.stubGlobal('fetch', fetchMock);

    const view = await mountHistory();
    await flushPromises();
    rowToggle(0).click();
    await flushPromises();
    expect(detailCalls).toBe(1);
    expect(document.body.textContent).not.toContain('3.50');

    finished = true;
    await vi.advanceTimersByTimeAsync(3000);
    await flushPromises();
    await flushPromises();

    expect(detailCalls).toBe(2);
    expect(document.querySelector('[data-testid="history-detail"]')?.textContent).toContain('Speedup');
    expect(document.querySelector('[data-testid="history-detail"]')?.textContent).toContain('3.50');

    view.unmount();
  });

  it('highlights the submission just made from the submit page', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () =>
        jsonResponse({
          submissions: [
            { id: 'new-1', status: 'queued', created_at: '2026-12-01T10:00:00Z' },
            { id: 'old-1', status: 'done', verdict: 'error', created_at: '2026-12-01T09:00:00Z' }
          ]
        })
      )
    );

    const view = await mountHistory('perf', perfLab, '?submitted=new-1');

    const items = document.querySelectorAll('[data-testid="history-item"]');
    expect(items[0]?.classList.contains('history-item--fresh')).toBe(true);
    expect(items[1]?.classList.contains('history-item--fresh')).toBe(false);

    view.unmount();
  });

  it('asks a signed-out visitor to sign in', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => jsonResponse({ error: { message: 'unauthorized' } }, 401)));

    const view = await mountHistory();

    expect(document.body.textContent).toContain('登录后查看你的提交记录');

    view.unmount();
  });
});
