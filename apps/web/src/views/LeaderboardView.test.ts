import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createApp, defineComponent, h, nextTick } from 'vue';
import { createMemoryHistory, createRouter } from 'vue-router';
import LeaderboardView from './LeaderboardView.vue';
import type { LeaderboardBoard } from '../components/board/types';
import type { Problem } from '../lib/labs';
import { json, makeLab, makeProblem } from '../test/fixtures';
import { refreshSession } from '../lib/session';

async function flushPromises() {
  for (let i = 0; i < 4; i++) {
    await Promise.resolve();
  }
  await nextTick();
}

const metrics = [
  { id: 'runtime_ms', name: 'Runtime', sort: 'asc' as const },
  { id: 'latency_ms', name: 'Latency', sort: 'asc' as const }
];

function board(selected: 'runtime_ms' | 'latency_ms', overrides: Partial<LeaderboardBoard> = {}): LeaderboardBoard {
  const ada = { nickname: 'Ada', scores: [{ metric_id: 'runtime_ms', value: 80.5 }, { metric_id: 'latency_ms', value: 30 }], updated_at: '2026-03-31T09:00:00Z' };
  const bob = { nickname: 'Bob', scores: [{ metric_id: 'runtime_ms', value: 88.25 }, { metric_id: 'latency_ms', value: 12 }], updated_at: '2026-03-31T10:00:00Z' };
  const ordered = selected === 'runtime_ms' ? [ada, bob] : [bob, ada];
  return {
    lab_id: 'algo',
    problem_id: 'p1',
    selected_metric: selected,
    rank_all: true,
    metrics: metrics.map((metric) => ({ ...metric, selected: metric.id === selected })),
    rows: ordered.map((row, index) => ({ ...row, rank: index + 1 })),
    ...overrides
  };
}

async function signIn(signedIn: boolean) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => (signedIn ? json({ user_id: 2, student_id: '2026002', nickname: 'Bob' }) : json({}, 401)))
  );
  await refreshSession();
}

async function mountBoard(problem: Problem = makeProblem(), url = '/labs/algo/p1/board') {
  window.history.replaceState({}, '', url);
  const el = document.createElement('div');
  document.body.appendChild(el);
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/:pathMatch(.*)*', component: { render: () => null } }]
  });
  await router.push(url);
  await router.isReady();
  const lab = makeLab({ problems: [problem] });
  const app = createApp(defineComponent({ render: () => h(LeaderboardView, { lab, problem }) }));
  app.use(router);
  app.mount(el);
  await flushPromises();
  await flushPromises();
  return {
    unmount() {
      app.unmount();
      el.remove();
    }
  };
}

function rowTexts() {
  return Array.from(document.querySelectorAll('[data-testid="leaderboard-row"]')).map((row) => row.textContent ?? '');
}

beforeEach(async () => {
  document.body.innerHTML = '';
  await signIn(false);
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('LeaderboardView', () => {
  it('renders rows with metric units from the manifest', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => json(board('runtime_ms'))));

    const view = await mountBoard();

    const text = document.body.textContent ?? '';
    expect(text).toContain('2 人上榜');
    expect(text).toContain('按 Runtime 从低到高');
    expect(rowTexts()[0]).toContain('Ada');
    expect(rowTexts()[0]).toContain('80.50ms');
    expect(rowTexts()[1]).toContain('88.25ms');

    view.unmount();
  });

  it('switches metrics through the segmented control and keeps the choice in the URL', async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      return json(board(url.includes('by=latency_ms') ? 'latency_ms' : 'runtime_ms'));
    });
    vi.stubGlobal('fetch', fetchMock);

    const view = await mountBoard();
    const latencyTab = Array.from(document.querySelectorAll<HTMLButtonElement>('[role="tab"]')).find(
      (tab) => tab.textContent?.trim() === 'Latency'
    );
    latencyTab!.click();
    await flushPromises();
    await flushPromises();

    expect(fetchMock).toHaveBeenCalledWith('/api/labs/algo/problems/p1/board?by=latency_ms', expect.any(Object));
    expect(latencyTab!.getAttribute('aria-selected')).toBe('true');
    expect(rowTexts()[0]).toContain('Bob');
    expect(window.location.search).toBe('?by=latency_ms');

    view.unmount();
  });

  it('ignores a metric response that resolves after a newer one', async () => {
    let resolveSlow: ((response: Response) => void) | null = null;
    const fetchMock = vi.fn((input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes('by=latency_ms')) {
        return new Promise<Response>((resolve) => {
          resolveSlow = resolve;
        });
      }
      return Promise.resolve(json(board('runtime_ms')));
    });
    vi.stubGlobal('fetch', fetchMock);

    const view = await mountBoard();
    const tabs = Array.from(document.querySelectorAll<HTMLButtonElement>('[role="tab"]'));
    tabs.find((tab) => tab.textContent?.trim() === 'Latency')!.click();
    await flushPromises();
    tabs.find((tab) => tab.textContent?.trim() === 'Runtime')!.click();
    await flushPromises();
    resolveSlow!(json(board('latency_ms')));
    await flushPromises();

    expect(rowTexts()[0]).toContain('Ada');
    expect(document.body.textContent).toContain('按 Runtime');

    view.unmount();
  });

  it('shows an empty state when nobody is on the board yet', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => json(board('runtime_ms', { rows: [] }))));

    const view = await mountBoard();

    expect(document.querySelector('[data-testid="board-empty-state"]')).not.toBeNull();

    view.unmount();
  });

  it('shows the hidden state before the board is public', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => json({ error: { code: 'lab_hidden', message: 'Leaderboard is hidden' } }, 404))
    );

    const view = await mountBoard();

    expect(document.querySelector('[data-testid="board-hidden-state"]')).not.toBeNull();

    view.unmount();
  });

  it('does not present an unknown problem as hidden', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => json({ error: { code: 'problem_not_found', message: 'Problem not found' } }, 404)));

    const view = await mountBoard();

    expect(document.querySelector('[data-testid="board-hidden-state"]')).toBeNull();
    expect(document.querySelector('[role="alert"]')?.textContent).toContain('Problem not found');

    view.unmount();
  });

  it('offers no metric switch for a single-metric problem', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => json(board('runtime_ms', { metrics: [{ ...metrics[0], selected: true }] })))
    );

    const view = await mountBoard();

    expect(document.querySelector('[role="tablist"][aria-label="排序指标"]')).toBeNull();

    view.unmount();
  });

  it('asks a signed-out visitor to sign in for their standing', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => json(board('runtime_ms'))));

    const view = await mountBoard();

    expect(document.querySelector('[data-testid="my-standing"]')?.textContent).toContain('登录后查看你的排名');

    view.unmount();
  });

  it('shows the viewer rank, gap to the row above, latest submission and quota', async () => {
    await signIn(true);
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith('/history')) {
        return json({ submissions: [{ id: 's1', status: 'done', verdict: 'scored', created_at: '2026-03-31T10:00:00Z' }] });
      }
      const payload = board('runtime_ms', {
        quota: { daily: 3, used: 1, left: 2, reset_hint: '00:00 Asia/Shanghai', bonus: { remaining: 1 } }
      });
      payload.rows[1].current_user = true;
      return json(payload);
    });
    vi.stubGlobal('fetch', fetchMock);

    const view = await mountBoard();

    const panel = document.querySelector('[data-testid="my-standing"]')?.textContent ?? '';
    expect(panel).toContain('我的排名');
    expect(panel).toContain('/ 2');
    expect(panel).toContain('我的 Runtime');
    expect(panel).toContain('88.25ms');
    // Bob trails Ada by 88.25 - 80.5 on Runtime.
    expect(panel).toContain('距第 1 名');
    expect(panel).toContain('7.75ms');
    expect(panel).toContain('已出分');
    expect(panel).toContain('2 / 3');
    expect(panel).toContain('另有 1 次额外次数');
    expect(document.querySelector('.board-table__row--current')?.textContent).toContain('Bob');
    expect(fetchMock).toHaveBeenCalledWith('/api/labs/algo/problems/p1/board', expect.any(Object));
    expect(fetchMock).toHaveBeenCalledWith('/api/labs/algo/problems/p1/history', expect.any(Object));
    expect(document.querySelector('[data-testid="my-standing"] a')?.getAttribute('href')).toBe('/labs/algo/p1/history');

    view.unmount();
  });

  it('shows a late result beside the rank the on-time result holds', async () => {
    await signIn(true);
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL) => {
        if (String(input).endsWith('/history')) return json({ submissions: [] });
        const payload = board('runtime_ms', { late_scores: [{ metric_id: 'runtime_ms', value: 70 }] });
        payload.rows[1].current_user = true;
        return json(payload);
      })
    );

    const view = await mountBoard();

    const panel = document.querySelector('[data-testid="my-standing"]')?.textContent ?? '';
    expect(panel).toContain('88.25ms');
    expect(panel).toContain('距第 1 名');
    expect(document.querySelector('[data-testid="late-score"]')?.textContent).toMatch(/补交成绩\s*70/);
    view.unmount();
  });

  it('shows the leader their margin over second place', async () => {
    await signIn(true);
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL) => {
        if (String(input).endsWith('/history')) return json({ submissions: [] });
        const payload = board('runtime_ms');
        payload.rows[0].current_user = true;
        return json(payload);
      })
    );

    const view = await mountBoard();

    const panel = document.querySelector('[data-testid="my-standing"]')?.textContent ?? '';
    expect(panel).toContain('领先第 2 名');
    expect(panel).toContain('7.75ms');

    view.unmount();
  });

  it('leaves the daily quota out once the problem has closed', async () => {
    await signIn(true);
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL) =>
        String(input).endsWith('/history')
          ? json({ submissions: [] })
          : json(board('runtime_ms', { quota: { daily: 3, used: 0, left: 3, reset_hint: '00:00 Asia/Shanghai' } }))
      )
    );

    const view = await mountBoard(makeProblem({ phase: 'closed', schedule: { open: '2026-01-01T00:00:00Z', close: '2026-02-01T00:00:00Z' } }));

    expect(document.querySelector('[data-testid="my-standing"]')?.textContent).not.toContain('今日剩余');

    view.unmount();
  });
});
