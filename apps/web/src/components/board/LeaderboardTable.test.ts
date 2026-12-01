import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createApp, nextTick } from 'vue';
import LeaderboardTable from './LeaderboardTable.vue';

async function flushPromises() {
  await Promise.resolve();
  await Promise.resolve();
  await nextTick();
}

async function mountTable(props: {
  rows: Array<{
    rank: number;
    nickname: string;
    track?: string;
    scores: Array<{ metric_id: string; value: number }>;
    updated_at: string;
  }>;
  metrics: Array<{ id: string; name: string; sort: 'asc' | 'desc' }>;
  selectedMetricId: string;
  metricUnits?: Record<string, string>;
}) {
  const el = document.createElement('div');
  document.body.appendChild(el);
  const app = createApp(LeaderboardTable, { metricUnits: {}, ...props });
  app.mount(el);
  await flushPromises();
  return {
    el,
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

describe('LeaderboardTable', () => {
  it('renders invalid timestamps safely', async () => {
    const view = await mountTable({
      rows: [
        {
          rank: 1,
          nickname: 'Bob',
          scores: [
            { metric_id: 'runtime_ms', value: 88 },
            { metric_id: 'latency_ms', value: 35 }
          ],
          updated_at: 'not-a-timestamp'
        }
      ],
      metrics: [
        { id: 'runtime_ms', name: 'Runtime', sort: 'desc' },
        { id: 'latency_ms', name: 'Latency', sort: 'asc' }
      ],
      selectedMetricId: 'runtime_ms'
    });

    expect(document.body.textContent).toContain('Bob');
    expect(document.body.textContent).toContain('—');

    view.unmount();
  });

  it('dims and un-ranks rows that did not pick the selected track', async () => {
    const view = await mountTable({
      rows: [
        {
          rank: 1,
          nickname: 'Alice',
          track: 'runtime_ms',
          scores: [
            { metric_id: 'runtime_ms', value: 92 },
            { metric_id: 'latency_ms', value: 18 }
          ],
          updated_at: '2026-03-31T09:00:00Z'
        },
        {
          // Non-participating (latency_ms track, not runtime_ms) → rank 0 from API
          rank: 0,
          nickname: 'Bob',
          track: 'latency_ms',
          scores: [
            { metric_id: 'runtime_ms', value: 89 },
            { metric_id: 'latency_ms', value: 15 }
          ],
          updated_at: '2026-03-31T10:00:00Z'
        },
        {
          // Non-participating (no track) → rank 0 from API
          rank: 0,
          nickname: 'NoTrack',
          scores: [
            { metric_id: 'runtime_ms', value: 70 },
            { metric_id: 'latency_ms', value: 20 }
          ],
          updated_at: '2026-03-31T11:00:00Z'
        },
        {
          // Carol participates in runtime_ms, so the API assigns rank 2
          rank: 2,
          nickname: 'Carol',
          track: 'runtime_ms',
          scores: [
            { metric_id: 'runtime_ms', value: 60 },
            { metric_id: 'latency_ms', value: 25 }
          ],
          updated_at: '2026-03-31T12:00:00Z'
        }
      ],
      metrics: [
        { id: 'runtime_ms', name: 'Runtime', sort: 'desc' },
        { id: 'latency_ms', name: 'Latency', sort: 'asc' }
      ],
      selectedMetricId: 'runtime_ms'
    });

    const rows = document.querySelectorAll('[data-testid="leaderboard-row"]');
    expect(rows).toHaveLength(4);

    expect(rows[0]?.textContent).toContain('1');
    expect(rows[0]?.classList.contains('board-table__row--unranked')).toBe(false);

    expect(rows[1]?.textContent).toContain('—');
    expect(rows[1]?.classList.contains('board-table__row--unranked')).toBe(true);

    expect(rows[2]?.textContent).toContain('—');
    expect(rows[2]?.classList.contains('board-table__row--unranked')).toBe(true);

    // Carol participates in runtime_ms; the API assigned her rank 2.
    expect(rows[3]?.textContent).toContain('2');
    expect(rows[3]?.classList.contains('board-table__row--unranked')).toBe(false);

    // The track column names each row's track by its metric name.
    expect(document.querySelector('thead')?.textContent).toContain('赛道');
    expect(rows[1]?.textContent).toContain('Latency');

    view.unmount();
  });

  it('omits the Track column when the board is not track-based', async () => {
    const view = await mountTable({
      rows: [
        {
          rank: 1,
          nickname: 'Ada',
          scores: [
            { metric_id: 'runtime_ms', value: 92 },
            { metric_id: 'latency_ms', value: 18 }
          ],
          updated_at: '2026-03-31T09:00:00Z'
        }
      ],
      metrics: [
        { id: 'runtime_ms', name: 'Runtime', sort: 'desc' },
        { id: 'latency_ms', name: 'Latency', sort: 'asc' }
      ],
      selectedMetricId: 'runtime_ms'
    });

    expect(document.body.textContent).not.toContain('赛道');
    expect(document.body.textContent).toContain('Ada');

    view.unmount();
  });

  it('keeps rows with the same nickname apart', async () => {
    const view = await mountTable({
      rows: [
        { rank: 1, nickname: '匿名', scores: [{ metric_id: 'speedup', value: 9.5 }], updated_at: '2026-03-31T09:00:00Z' },
        { rank: 2, nickname: '匿名', scores: [{ metric_id: 'speedup', value: 7 }], updated_at: '2026-03-31T09:00:00Z' }
      ],
      metrics: [{ id: 'speedup', name: 'Speedup', sort: 'desc' }],
      selectedMetricId: 'speedup',
      metricUnits: { speedup: 'x' }
    });

    const rows = document.querySelectorAll('[data-testid="leaderboard-row"]');
    expect(rows).toHaveLength(2);
    expect(rows[0]?.textContent).toContain('9.50x');
    // A whole number in a fractional column keeps the column's decimals.
    expect(rows[1]?.textContent).toContain('7.00x');

    view.unmount();
  });

  it('shows integer-only metrics without decimals', async () => {
    const view = await mountTable({
      rows: [
        { rank: 1, nickname: 'Ada', scores: [{ metric_id: 'misses', value: 412 }], updated_at: '2026-03-31T09:00:00Z' },
        { rank: 2, nickname: 'Bob', scores: [{ metric_id: 'misses', value: 1307 }], updated_at: '2026-03-31T09:00:00Z' }
      ],
      metrics: [{ id: 'misses', name: 'Misses', sort: 'asc' }],
      selectedMetricId: 'misses'
    });

    const rows = document.querySelectorAll('[data-testid="leaderboard-row"]');
    expect(rows[0]?.textContent).toContain('412');
    expect(rows[1]?.textContent).toContain('1,307');
    expect(rows[1]?.textContent).not.toContain('1,307.00');

    view.unmount();
  });
});
