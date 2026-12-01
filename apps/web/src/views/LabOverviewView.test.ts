import { afterEach, describe, expect, it, vi } from 'vitest';
import { createApp, defineComponent, h, nextTick } from 'vue';
import { createMemoryHistory, createRouter } from 'vue-router';
import LabOverviewView from './LabOverviewView.vue';
import type { Lab } from '../lib/labs';
import { makeLab, makeProblem } from '../test/fixtures';

async function mountOverview(lab: Lab) {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/:pathMatch(.*)*', component: { render: () => null } }] });
  await router.push(`/labs/${lab.id}`);
  await router.isReady();
  const el = document.createElement('div');
  document.body.appendChild(el);
  const app = createApp(defineComponent({ render: () => h(LabOverviewView, { lab }) }));
  app.use(router);
  app.mount(el);
  await nextTick();
  return {
    unmount() {
      app.unmount();
      el.remove();
    }
  };
}

function perfLab(overrides: Partial<Lab> = {}) {
  return makeLab({
    id: 'perflab',
    name: 'Perf Lab',
    description: '## 评分\n\n| 部分 | 占比 |\n|---|---|\n| P1 | 40% |\n',
    schedule: { visible: '2026-11-18T00:00:00Z', open: '2026-11-20T00:00:00Z', close: '2099-01-05T15:59:00Z' },
    problems: [
      makeProblem({
        id: 'p1',
        name: 'Edge Detection',
        metrics: [{ id: 'speedup', name: 'Speedup', sort: 'desc', unit: 'x' }],
        submit: { files: ['kernel.c'], max_size: '256KB' },
        quota: { daily: 10, free: [] },
        schedule: { open: '2026-11-20T00:00:00Z', close: '2098-12-14T15:59:00Z' },
        schedule_override: { close: '2098-12-14T15:59:00Z' }
      }),
      makeProblem({
        id: 'p2',
        name: 'Range Query',
        phase: 'upcoming',
        schedule: { open: '2098-12-15T00:00:00Z', close: '2099-01-05T15:59:00Z' },
        schedule_override: { open: '2098-12-15T00:00:00Z' }
      }),
      makeProblem({ id: 'p3', name: 'Matrix Multiply', quota: { daily: 5, free: [] } })
    ],
    ...overrides
  });
}

function problemRows() {
  return Array.from(document.querySelectorAll<HTMLAnchorElement>('[data-testid="overview-problem"]'));
}

afterEach(() => {
  document.body.innerHTML = '';
  vi.unstubAllGlobals();
});

describe('LabOverviewView', () => {
  it('lists the problems with the viewer standing and today’s quota on each', async () => {
    const quota = (left: number, daily: number) => ({ daily, used: daily - left, left, reset_hint: '00:00' });
    const view = await mountOverview(
      perfLab({
        viewer: {
          problems: [
            { problem_id: 'p1', rank: 5, ranked: 38, score: { metric_id: 'speedup', value: 14.36 }, quota: quota(3, 10) },
            { problem_id: 'p2', ranked: 0 },
            { problem_id: 'p3', ranked: 12, quota: quota(5, 5) }
          ]
        }
      })
    );

    const rows = problemRows();
    expect(rows.map((row) => row.getAttribute('href'))).toEqual(['/labs/perflab/p1', '/labs/perflab/p2', '/labs/perflab/p3']);
    expect(rows[0].textContent).toContain('p1');
    expect(rows[0].textContent).toContain('Speedup · 提交 kernel.c');
    expect(rows[0].textContent).toContain('进行中');
    expect(rows[0].querySelector('[data-testid="overview-rank"]')?.textContent).toContain('#5 / 38');
    expect(rows[0].querySelector('[data-testid="overview-left"]')?.textContent).toContain('3 / 10');
    // Not open yet: no rank and no quota to speak of.
    expect(rows[1].textContent).toContain('未开始');
    expect(rows[1].querySelector('[data-testid="overview-rank"]')?.textContent).toContain('—');
    expect(rows[1].querySelector('[data-testid="overview-left"]')?.textContent).toContain('—');
    // Open but the viewer has no row on the board.
    expect(rows[2].querySelector('[data-testid="overview-rank"]')?.textContent).toContain('未上榜');
    expect(rows[2].querySelector('[data-testid="overview-left"]')?.textContent).toContain('5 / 5');

    view.unmount();
  });

  it('shows no standing to a signed-out visitor', async () => {
    const view = await mountOverview(perfLab());

    for (const row of problemRows()) {
      expect(row.querySelector('[data-testid="overview-rank"] b')?.textContent).toBe('—');
      expect(row.querySelector('[data-testid="overview-left"] b')?.textContent).toBe('—');
    }

    view.unmount();
  });

  it('renders the lab description as Markdown and marks per-problem schedule overrides', async () => {
    const view = await mountOverview(perfLab());

    const description = document.querySelector('[data-testid="lab-description"]')!;
    expect(description.querySelector('h2')?.textContent).toBe('评分');
    expect(description.querySelector('table td')?.textContent).toBe('P1');
    const text = document.body.textContent ?? '';
    expect(text).toContain('单独设置了截止时间');
    expect(text).toContain('单独设置了开放时间');
    expect(text).toContain('沿用实验默认');
    expect(document.querySelector('.overview__link')?.getAttribute('href')).toBe('/labs/perflab/grade');

    view.unmount();
  });
});
