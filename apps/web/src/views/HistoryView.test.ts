import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createApp, defineComponent, h, nextTick } from 'vue';
import { createMemoryHistory, createRouter } from 'vue-router';
import HistoryView from './HistoryView.vue';
import { json as jsonResponse, makeLab, makeProblem } from '../test/fixtures';

async function flushPromises() {
  await Promise.resolve();
  await Promise.resolve();
  await nextTick();
}

const kernel = makeProblem({
  id: 'p1',
  name: 'Edge Detection',
  metrics: [{ id: 'speedup', name: 'Speedup', sort: 'desc', unit: 'x' }],
  board: { rank_by: 'speedup', pick: false, rank_all: null },
  submit: { files: ['kernel.c'], max_size: '1MB' }
});
const perfLab = makeLab({ id: 'perf', name: 'Perf', problems: [kernel] });

/** HistoryView is a tab of the problem layout, which passes the lab and problem down. */
async function mountHistory(query = '') {
  const el = document.createElement('div');
  document.body.appendChild(el);
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/:pathMatch(.*)*', component: { render: () => null } }]
  });
  await router.push(`/labs/perf/p1/history${query}`);
  await router.isReady();
  const app = createApp(defineComponent({ render: () => h(HistoryView, { lab: perfLab, problem: kernel }) }));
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
      if (url.endsWith('/api/labs/perf/problems/p1/history')) {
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
      if (url.endsWith('/api/labs/perf/problems/p1/submissions/11111111-1111-7111-8111-111111111111')) {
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

  it('marks late submissions and keeps their best apart from the on-time best', async () => {
    const item = (id: string, value: number, late?: boolean) => ({
      id, late, status: 'done', verdict: 'scored', created_at: '2026-03-31T10:00:00Z', scores: [{ metric_id: 'speedup', value }]
    });
    vi.stubGlobal('fetch', vi.fn(async () => jsonResponse({ submissions: [item('c', 4, true), item('b', 2.5), item('a', 2)] })));

    const view = await mountHistory();

    expect(document.body.textContent?.replace(/\s+/g, ' ')).toMatch(/· 最佳 2\.5\d*x.*· 补交最佳 4(\.0+)?x/);
    const rows = Array.from(document.querySelectorAll('[data-testid="history-item"]'));
    expect(rows.map((row) => row.querySelector('[data-testid="late-tag"]') !== null)).toEqual([true, false, false]);
    expect(rows.map((row) => row.querySelector('.history-item__best') !== null)).toEqual([true, true, false]);
    view.unmount();
  });

  it('polls until pending submissions finish', async () => {
    vi.useFakeTimers();
    let historyCalls = 0;
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith('/api/labs/perf/problems/p1/history')) {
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

    await vi.advanceTimersByTimeAsync(2000);
    await flushPromises();
    expect(historyCalls).toBe(2);

    // The submission has finished, so no further polling is scheduled.
    await vi.advanceTimersByTimeAsync(10000);
    expect(historyCalls).toBe(2);

    view.unmount();
  });

  it('shows a running submission\'s progress and marks the tab when it finishes', async () => {
    vi.useFakeTimers();
    document.title = 'LabKit';
    let historyCalls = 0;
    const running = {
      id: '44444444-4444-7444-8444-444444444444',
      status: 'running',
      created_at: '2026-12-01T10:00:00Z',
      progress: {
        state: 'running',
        attempt: 2,
        max_attempts: 3,
        elapsed_seconds: 14,
        typical_seconds: 28,
        steps: [
          { id: 'build', title: '编译', state: 'done' },
          { id: 'check', title: '正确性检查', total: 12, done: 12, state: 'done' },
          { id: 'timing', title: '性能测试', total: 15, done: 7, note: '倾斜', state: 'running' }
        ]
      }
    };
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith('/api/labs/perf/problems/p1/history')) {
        historyCalls++;
        const item = historyCalls === 1 ? running : { ...running, status: 'done', verdict: 'scored', progress: undefined };
        return jsonResponse({ submissions: [item], quota: { daily: 5, used: 1, left: 4, reset_hint: '' } });
      }
      return jsonResponse({ error: { message: 'not found' } }, 404);
    });
    vi.stubGlobal('fetch', fetchMock);

    const view = await mountHistory();
    await flushPromises();
    const card = document.querySelector('[data-testid="submission-progress"]');
    expect(card?.textContent).toContain('重新评测（第 2 次） · 已用时 14 秒，通常需要约 28 秒');
    expect([...document.querySelectorAll('[data-testid="progress-step"]')].map((el) => el.textContent?.trim())).toEqual([
      '✓ 编译',
      '✓ 正确性检查 12/12',
      '● 性能测试 7/15 · 倾斜'
    ]);
    expect(document.querySelector('[role="progressbar"]')?.getAttribute('aria-valuenow')).toBe('82');
    expect(document.title).toBe('评测中 · p1');

    await vi.advanceTimersByTimeAsync(2000);
    await flushPromises();
    expect(document.querySelector('[data-testid="submission-progress"]')).toBeNull();
    expect(document.title).toBe('评测完成 · p1');

    view.unmount();
    expect(document.title).toBe('LabKit');
  });

  it('refetches an expanded detail once its submission finishes', async () => {
    vi.useFakeTimers();
    const id = '44444444-4444-7444-8444-444444444444';
    let finished = false;
    let detailCalls = 0;
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith('/api/labs/perf/problems/p1/history')) {
        return jsonResponse({
          submissions: [{ id, status: finished ? 'done' : 'queued', verdict: finished ? 'scored' : undefined, created_at: '2026-12-01T10:00:00Z' }]
        });
      }
      if (url.endsWith(`/api/labs/perf/problems/p1/submissions/${id}`)) {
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

    const view = await mountHistory('?submitted=new-1');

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
