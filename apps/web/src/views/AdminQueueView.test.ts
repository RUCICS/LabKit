import { afterEach, describe, expect, it, vi } from 'vitest';
import { createApp, nextTick } from 'vue';
import { createMemoryHistory, createRouter } from 'vue-router';
import AdminQueueView from './AdminQueueView.vue';

async function flush() {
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

async function mountQueue(url = '/admin/labs/sorting/problems/p1/queue') {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/admin/login', name: 'admin-login', component: { template: '<div>login</div>' } },
      { path: '/admin/labs', name: 'admin-labs', component: { template: '<div>labs</div>' } },
      { path: '/admin/labs/:labID/problems/:problemID/queue', name: 'admin-queue', component: { render: () => null } }
    ]
  });
  await router.push(url);
  await router.isReady();
  window.history.pushState({}, '', url);

  const el = document.createElement('div');
  document.body.appendChild(el);
  const app = createApp(AdminQueueView, { labId: 'sorting', problemId: 'p1' });
  app.use(router);
  app.mount(el);
  await flush();
  return {
    unmount() {
      app.unmount();
      el.remove();
    }
  };
}

afterEach(() => {
  document.body.innerHTML = '';
  window.sessionStorage.clear();
  vi.restoreAllMocks();
});

describe('AdminQueueView actions', () => {
  it('triggers reevaluation with the stored admin token', async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL, _init?: RequestInit) => {
      if (String(input) === '/api/admin/labs/sorting/problems/p1/queue') {
        return jsonResponse({
          lab_id: 'sorting',
          jobs: [
            {
              id: 'job-1',
              submission_id: 'sub-1',
              user_id: 7,
              status: 'running',
              attempts: 1,
              available_at: '2026-03-31T10:00:00Z',
              worker_id: 'worker-1',
              last_error: '',
              started_at: '2026-03-31T10:01:00Z',
              finished_at: '',
              created_at: '2026-03-31T10:00:00Z',
              updated_at: '2026-03-31T10:02:00Z'
            },
            {
              id: 'job-2',
              submission_id: 'sub-2',
              user_id: 8,
              status: 'queued',
              attempts: 2,
              available_at: '2026-03-31T10:05:00Z',
              worker_id: '',
              last_error: 'Timeout from worker',
              started_at: '',
              finished_at: '',
              created_at: '2026-03-31T10:05:00Z',
              updated_at: '2026-03-31T10:05:00Z'
            }
          ]
        });
      }
      if (String(input) === '/api/admin/labs/sorting/problems/p1/reeval') {
        return jsonResponse({ lab_id: 'sorting', jobs_created: 2 }, 202);
      }
      throw new Error(`unexpected fetch ${String(input)}`);
    });
    vi.stubGlobal('fetch', fetchMock);
    window.sessionStorage.setItem('labkit_admin_token', 'secret');

    const view = await mountQueue();
    expect(document.body.textContent).not.toContain('队列状态、成绩导出与重评操作。');
    expect(document.body.textContent).toContain('排队中');
    expect(document.body.textContent).toContain('评测中');
    expect(document.body.textContent).toContain('最近 2 个任务');
    expect(document.body.textContent).toContain('1 个运行中');

    const errorDetails = document.querySelector('[data-testid="job-job-2-error"]') as
      | HTMLDetailsElement
      | null;
    expect(errorDetails).toBeTruthy();
    expect(errorDetails?.hasAttribute('open')).toBe(false);

    errorDetails!.open = true;
    await flush();
    expect(errorDetails?.hasAttribute('open')).toBe(true);
    expect(errorDetails?.textContent).toContain('Timeout from worker');

    const button = Array.from(document.querySelectorAll('button')).find((candidate) =>
      candidate.textContent?.includes('全部重新评测')
    ) as HTMLButtonElement | undefined;

    expect(button).toBeDefined();

    button!.click();
    await flush();

    const [, init] = fetchMock.mock.calls.find(([input]) => String(input) === '/api/admin/labs/sorting/problems/p1/reeval') ?? [];
    expect(fetchMock).toHaveBeenCalledWith('/api/admin/labs/sorting/problems/p1/reeval', expect.any(Object));
    expect((init as RequestInit | undefined)?.method).toBe('POST');
    expect(new Headers((init as RequestInit | undefined)?.headers).get('Authorization')).toBe(
      'Bearer secret'
    );
    expect(document.body.textContent).toContain('已加入 2 个重新评测任务');

    view.unmount();
  });

  it('exports the problem ranking with the stored admin token', async () => {
    const createObjectURL = vi.fn(() => 'blob:grades');
    const revokeObjectURL = vi.fn();
    vi.stubGlobal(
      'URL',
      class URLStub extends URL {
        static createObjectURL = createObjectURL;
        static revokeObjectURL = revokeObjectURL;
      }
    );

    const clickSpy = vi.fn();
    const originalCreateElement = document.createElement.bind(document);
    vi.spyOn(document, 'createElement').mockImplementation(((tagName: string) => {
      const el = originalCreateElement(tagName) as HTMLElement;
      if (tagName === 'a') {
        Object.defineProperty(el, 'click', { value: clickSpy });
      }
      return el;
    }) as typeof document.createElement);

    const fetchMock = vi.fn(async (input: RequestInfo | URL, _init?: RequestInit) => {
      if (String(input) === '/api/admin/labs/sorting/problems/p1/queue') {
        return jsonResponse({ lab_id: 'sorting', jobs: [] });
      }
      if (String(input) === '/api/admin/labs/sorting/problems/p1/ranking.csv') {
        return {
          ok: true,
          status: 200,
          headers: new Headers({
            'Content-Disposition': 'attachment; filename="sorting-p1-ranking.csv"'
          }),
          blob: async () => new Blob(['id,rank\n2026001,1\n'], { type: 'text/csv' }),
          text: async () => 'id,rank\n2026001,1\n'
        } as Response;
      }
      throw new Error(`unexpected fetch ${String(input)}`);
    });
    vi.stubGlobal('fetch', fetchMock);
    window.sessionStorage.setItem('labkit_admin_token', 'secret');

    const view = await mountQueue();
    expect(document.body.textContent).not.toContain('队列状态、成绩导出与重评操作。');
    const button = Array.from(document.querySelectorAll('button')).find((candidate) =>
      candidate.textContent?.includes('导出排名')
    ) as HTMLButtonElement | undefined;

    expect(button).toBeDefined();

    button!.click();
    await flush();

    const [, init] = fetchMock.mock.calls.find(([input]) => String(input) === '/api/admin/labs/sorting/problems/p1/ranking.csv') ?? [];
    expect(fetchMock).toHaveBeenCalledWith('/api/admin/labs/sorting/problems/p1/ranking.csv', expect.any(Object));
    expect(new Headers((init as RequestInit | undefined)?.headers).get('Authorization')).toBe(
      'Bearer secret'
    );
    expect(createObjectURL).toHaveBeenCalledTimes(1);
    expect(clickSpy).toHaveBeenCalledTimes(1);
    expect(revokeObjectURL).toHaveBeenCalledWith('blob:grades');

    view.unmount();
  });
});
