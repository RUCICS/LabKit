import { afterEach, describe, expect, it, vi } from 'vitest';
import { createApp, nextTick } from 'vue';
import { createMemoryHistory, createRouter } from 'vue-router';
import AdminLabsView from './AdminLabsView.vue';
import { adminTokenStorageKey } from '../lib/admin';
import { json, makeLab, makeManifest, makeProblem } from '../test/fixtures';

async function flush() {
  await Promise.resolve();
  await Promise.resolve();
  await nextTick();
}

const labsPayload = {
  labs: [
    makeLab({
      id: 'perflab',
      name: 'Perf Lab',
      problems: [
        makeProblem({ id: 'p1', name: 'Edge Detection', quota: { daily: 10, free: [] }, schedule_override: { close: '2026-12-14T23:59:00+08:00' } }),
        makeProblem({ id: 'p2', name: 'Range Query', quota: { daily: 5, free: [] }, phase: 'upcoming', schedule_override: {} })
      ]
    }),
    makeLab({ id: 'malloclab', name: 'Malloc Lab', phase: 'upcoming', visible: false, problems: [makeProblem({ id: 'malloc', name: 'Allocator', phase: 'upcoming' })] })
  ]
};

afterEach(() => {
  document.body.innerHTML = '';
  vi.unstubAllGlobals();
  window.sessionStorage.clear();
  window.localStorage.clear();
});

async function mountLabsView() {
  window.sessionStorage.setItem(adminTokenStorageKey, 'secret');
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/admin/labs', name: 'admin-labs', component: { render: () => null } },
      { path: '/admin/labs/:labID/problems/:problemID/queue', name: 'admin-queue', component: { render: () => null } }
    ]
  });
  await router.push('/admin/labs');
  await router.isReady();
  const el = document.createElement('div');
  document.body.appendChild(el);
  const app = createApp(AdminLabsView);
  app.use(router);
  app.mount(el);
  await flush();
  await flush();
  return {
    unmount() {
      app.unmount();
      el.remove();
    }
  };
}

function button(label: string, root: ParentNode = document) {
  return Array.from(root.querySelectorAll('button')).find((b) => b.textContent?.trim() === label);
}

describe('AdminLabsView', () => {
  it('lists every lab from the admin endpoint with its problems as sub-rows', async () => {
    const fetchMock = vi.fn(async () => json(labsPayload));
    vi.stubGlobal('fetch', fetchMock);

    const view = await mountLabsView();

    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe('/api/admin/labs');
    expect(new Headers(init.headers).get('Authorization')).toBe('Bearer secret');

    const perf = document.querySelector('[data-testid="admin-lab-perflab"]')!;
    const rows = Array.from(perf.querySelectorAll('tr'));
    expect(rows).toHaveLength(3);
    expect(rows[0].textContent).toContain('Perf Lab');
    expect(rows[0].textContent).toContain('perflab · 2 道题');
    // Lab rows carry configuration and grades; problem rows carry the rest.
    expect(button('编辑配置', rows[0])).toBeDefined();
    expect(button('总评', rows[0])).toBeDefined();
    expect(button('导出排名', rows[0])).toBeUndefined();
    expect(rows[1].textContent).toContain('p1');
    expect(rows[1].textContent).toContain('截止改为 12月14日');
    expect(rows[1].textContent).toContain('10');
    expect(rows[1].querySelector('a')?.getAttribute('href')).toBe('/admin/labs/perflab/problems/p1/queue');
    expect(button('导出排名', rows[1])).toBeDefined();
    expect(rows[1].querySelector('[data-testid="lab-actions-trigger-perflab-p1"]')).not.toBeNull();
    expect(rows[2].textContent).toContain('沿用实验');
    expect(rows[2].textContent).toContain('未开始');

    // Hidden labs are listed for admins, and marked.
    expect(document.querySelector('[data-testid="admin-lab-malloclab"]')?.textContent).toContain('未公开');

    view.unmount();
  });

  it('opens the quota dialog for the problem whose menu was used', async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) =>
      String(input) === '/api/admin/labs' ? json(labsPayload) : json({ problem_participants: 4, dry_run: true })
    );
    vi.stubGlobal('fetch', fetchMock);

    const view = await mountLabsView();
    (document.querySelector('[data-testid="lab-actions-trigger-perflab-p2"]') as HTMLButtonElement).click();
    await flush();
    (document.querySelector('[data-testid="lab-actions-perflab-p2-grant-bonus"]') as HTMLButtonElement).click();
    await flush();
    await flush();

    const dialog = document.querySelector('[data-testid="quota-action-dialog"]');
    expect(dialog?.textContent).toContain('Range Query');
    expect(dialog?.textContent).toContain('perflab/p2');
    expect(fetchMock).toHaveBeenCalledWith('/api/admin/labs/perflab/problems/p2/quota/bonus', expect.any(Object));

    view.unmount();
  });

  it('opens the import drawer', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => json(labsPayload)));

    const view = await mountLabsView();
    button('导入实验')!.click();
    await flush();

    const drawer = document.querySelector('[data-testid="lab-edit-drawer"]');
    expect(drawer).not.toBeNull();
    expect(button('导入', drawer!)).toBeDefined();
    expect((drawer!.querySelector('[data-testid="lab-id"]') as HTMLInputElement).disabled).toBe(false);

    view.unmount();
  });

  it('opens the edit drawer on the lab manifest', async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url === '/api/admin/labs') return json(labsPayload);
      if (url === '/api/admin/labs/perflab') {
        return json({ id: 'perflab', name: 'Perf Lab', manifest: makeManifest(), manifest_updated_at: '2026-12-01T00:00:00Z' });
      }
      throw new Error(`unexpected fetch ${url}`);
    });
    vi.stubGlobal('fetch', fetchMock);

    const view = await mountLabsView();
    button('编辑配置', document.querySelector('[data-testid="admin-lab-perflab"]')!)!.click();
    await flush();
    await flush();

    const drawer = document.querySelector('[data-testid="lab-edit-drawer"]')!;
    expect(drawer.querySelectorAll('[data-testid="problem-group"]')).toHaveLength(2);
    expect((drawer.querySelector('[data-testid="lab-id"]') as HTMLInputElement).disabled).toBe(true);

    view.unmount();
  });
});
