import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createApp, nextTick } from 'vue';
import { createAppRouter, createMemoryHistory } from '../router';
import LabListView from './LabListView.vue';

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
  it('renders public labs from the wrapped API payload', async () => {
    // The API serialises the manifest with Go field names.
    const payload = {
      labs: [
        {
          id: 'sorting',
          name: 'Sorting Lab',
          manifest: {
            Submit: { Files: ['main.c'] },
            Metrics: [
              { ID: 'runtime_ms', Name: 'Runtime', Sort: 'desc', Unit: 'ms' },
              { ID: 'latency_ms', Name: 'Latency', Sort: 'asc', Unit: 'ms' }
            ],
            Board: { RankBy: 'runtime_ms', Pick: false },
            Schedule: { Open: '2026-03-01T00:00:00Z', Close: '2099-06-01T08:00:00+08:00' }
          }
        },
        {
          id: 'graph',
          name: 'Graph Lab',
          manifest: {
            Submit: { Files: ['graph.c'] },
            Metrics: [{ ID: 'score', Name: 'Score', Sort: 'desc' }],
            Schedule: { Open: '2025-03-01T00:00:00Z', Close: '2025-06-01T00:00:00Z' }
          }
        }
      ]
    };
    const fetchSpy = vi.fn(async () => ({ ok: true, status: 200, json: async () => payload }) as Response);
    vi.stubGlobal('fetch', fetchSpy);

    const view = await mountLabList();

    expect(fetchSpy).toHaveBeenCalledTimes(1);
    const text = document.body.textContent ?? '';
    expect(text).toContain('Sorting Lab');
    expect(text).toContain('Graph Lab');
    // Metric names come from the PascalCase manifest.
    expect(text).toContain('Runtime / Latency');
    expect(text).toContain('6月1日');
    // Open and closed labs are listed in separate groups, open first.
    expect(text).toContain('进行中 / 即将开放');
    expect(text.indexOf('Sorting Lab')).toBeLessThan(text.indexOf('已结束'));
    expect(text.indexOf('已结束')).toBeLessThan(text.indexOf('Graph Lab'));
    const links = Array.from(document.querySelectorAll('a'));
    expect(links.map((link) => link.getAttribute('href'))).toContain('/labs/sorting/board');
    expect(links.map((link) => link.getAttribute('href'))).toContain('/labs/graph/board');

    view.unmount();
  });
});
