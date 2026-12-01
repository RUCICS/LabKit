import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createApp, nextTick } from 'vue';
import { createAppRouter, createMemoryHistory } from '../router';
import LabListView from './LabListView.vue';
import { json, makeLab, makeProblem } from '../test/fixtures';

async function flushPromises() {
  await Promise.resolve();
  await Promise.resolve();
  await nextTick();
}

async function mountLabList() {
  const el = document.createElement('div');
  document.body.appendChild(el);
  const router = createAppRouter(createMemoryHistory());
  await router.push('/');
  await router.isReady();
  const app = createApp(LabListView).use(router);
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

describe('LabListView', () => {
  it('lists labs with their problems, grouped by the phase the API reports', async () => {
    const payload = {
      labs: [
        makeLab({
          id: 'perflab',
          name: 'Perf Lab',
          problems: [
            makeProblem({ id: 'p1', name: 'Edge Detection', schedule: { open: '2026-01-01T00:00:00Z', close: '2099-06-01T08:00:00+08:00' } }),
            makeProblem({ id: 'p2', name: 'Range Query', schedule: { open: '2026-01-01T00:00:00Z', close: '2099-07-01T08:00:00+08:00' } })
          ]
        }),
        makeLab({
          id: 'graph',
          name: 'Graph Lab',
          phase: 'closed',
          problems: [
            makeProblem({ id: 'graph', name: 'Shortest Paths', phase: 'closed', schedule: { open: '2025-03-01T00:00:00Z', close: '2025-06-01T00:00:00Z' } })
          ]
        })
      ]
    };
    const fetchSpy = vi.fn(async () => json(payload));
    vi.stubGlobal('fetch', fetchSpy);

    const view = await mountLabList();

    expect(fetchSpy).toHaveBeenCalledWith('/api/labs');
    const text = document.body.textContent ?? '';
    expect(text).toContain('p1Edge Detection');
    expect(text).toContain('p2Range Query');
    // A lab with one problem labels it by id.
    expect(text).toContain('graphShortest Paths');
    // The next deadline among open problems, and which problem it is.
    expect(text).toContain('最近截止 6月1日');
    expect(text).toContain('p1 · 剩');
    expect(text).toContain('6月1日 已截止');
    // Open and closed labs are listed in separate groups, open first.
    expect(text).toContain('进行中 / 即将开放');
    expect(text.indexOf('Perf Lab')).toBeLessThan(text.indexOf('已结束'));
    expect(text.indexOf('已结束')).toBeLessThan(text.indexOf('Graph Lab'));
    const links = Array.from(document.querySelectorAll('a')).map((link) => link.getAttribute('href'));
    expect(links).toContain('/labs/perflab');
    expect(links).toContain('/labs/graph');

    view.unmount();
  });
});
