import { afterEach, describe, expect, it, vi } from 'vitest';
import { createApp, defineComponent, h, nextTick } from 'vue';
import { RouterView } from 'vue-router';
import { createAppRouter, createMemoryHistory } from '../router';
import { json, makeLab, makeProblem } from '../test/fixtures';

async function flush() {
  for (let i = 0; i < 6; i++) {
    await Promise.resolve();
  }
  await nextTick();
  await nextTick();
}

const perfLab = makeLab({
  id: 'perflab',
  name: 'Perf Lab',
  problems: [
    makeProblem({ id: 'p1', name: 'Edge Detection', description: '## 任务' }),
    makeProblem({ id: 'p2', name: 'Range Query', phase: 'upcoming', schedule: { open: '2098-12-15T00:00:00Z', close: '2099-01-05T00:00:00Z' } })
  ]
});

async function mountAt(path: string) {
  const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
    const url = String(input);
    if (url === '/api/labs/perflab') return json(perfLab);
    if (url === '/api/profile') return json({}, 401);
    throw new Error(`unexpected fetch ${url}`);
  });
  vi.stubGlobal('fetch', fetchMock);
  const router = createAppRouter(createMemoryHistory());
  await router.push(path);
  await router.isReady();
  const el = document.createElement('div');
  document.body.appendChild(el);
  const app = createApp(defineComponent({ render: () => h(RouterView) }));
  app.use(router);
  app.mount(el);
  await flush();
  return {
    router,
    fetchMock,
    unmount() {
      app.unmount();
      el.remove();
    }
  };
}

function header() {
  return document.querySelector('[data-testid="lab-header"]') as HTMLElement;
}

afterEach(() => {
  document.body.innerHTML = '';
  vi.unstubAllGlobals();
});

describe('problem pages', () => {
  it('open on the description tab with the problem header', async () => {
    const view = await mountAt('/labs/perflab/p1');

    expect(header().querySelector('h1')?.textContent).toContain('p1');
    expect(header().querySelector('h1')?.textContent).toContain('Edge Detection');
    const tabs = Array.from(header().querySelectorAll('.tabs__item')).map((tab) => [tab.textContent?.trim(), tab.getAttribute('aria-current')]);
    expect(tabs).toEqual([
      ['题目说明', 'page'],
      ['排行榜', null],
      ['提交记录', null]
    ]);
    expect(header().querySelector('[data-testid="submit-link"]')?.getAttribute('href')).toBe('/labs/perflab/p1/submit');
    expect(document.querySelector('[data-testid="problem-description"] h2')?.textContent).toBe('任务');

    view.unmount();
  });

  it('switch to another problem of the lab from the breadcrumb', async () => {
    const view = await mountAt('/labs/perflab/p1');

    const chip = document.querySelector('[data-testid="problem-switcher"]') as HTMLButtonElement;
    expect(chip.textContent).toContain('p1');
    chip.click();
    await nextTick();
    const menu = document.querySelector('[data-testid="problem-switcher-menu"]')!;
    const items = Array.from(menu.querySelectorAll('a'));
    expect(items.map((item) => item.getAttribute('href'))).toEqual(['/labs/perflab/p1', '/labs/perflab/p2', '/labs/perflab']);
    expect(items[0].getAttribute('aria-current')).toBe('page');
    expect(items[1].textContent).toContain('Range Query');
    expect(items[1].textContent).toContain('开放');
    expect(items[2].textContent).toContain('实验概览');

    items[1].click();
    await vi.waitFor(() => expect(view.router.currentRoute.value.path).toBe('/labs/perflab/p2'));
    await flush();

    expect(chip.getAttribute('aria-expanded')).toBe('false');
    expect(header().querySelector('h1')?.textContent).toContain('Range Query');
    // Not open yet: no submit button.
    expect(header().querySelector('[data-testid="submit-link"]')).toBeNull();
    // The layout stayed mounted; the lab was fetched once.
    expect(view.fetchMock.mock.calls.filter(([url]) => String(url) === '/api/labs/perflab')).toHaveLength(1);

    view.unmount();
  });

  it('closes the switcher on Escape', async () => {
    const view = await mountAt('/labs/perflab/p1');

    const chip = document.querySelector('[data-testid="problem-switcher"]') as HTMLButtonElement;
    chip.click();
    await nextTick();
    expect(chip.getAttribute('aria-expanded')).toBe('true');
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
    await nextTick();

    expect(chip.getAttribute('aria-expanded')).toBe('false');

    view.unmount();
  });

  it('say so when the lab has no such problem', async () => {
    const view = await mountAt('/labs/perflab/p9');

    expect(document.querySelector('[data-testid="problem-not-found"]')?.textContent).toContain('p9');

    view.unmount();
  });

  it('leave the lab grade page to the lab layout', async () => {
    const view = await mountAt('/labs/perflab/grade');

    const tabs = Array.from(header().querySelectorAll('.tabs__item')).map((tab) => tab.textContent?.trim());
    expect(tabs).toEqual(['概览', '成绩']);
    expect(document.querySelector('[data-testid="problem-switcher"]')).toBeNull();

    view.unmount();
  });
});
