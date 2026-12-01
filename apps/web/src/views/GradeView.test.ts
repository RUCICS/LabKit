import { afterEach, describe, expect, it, vi } from 'vitest';
import { createApp, defineComponent, h, nextTick } from 'vue';
import { createMemoryHistory, createRouter } from 'vue-router';
import GradeView from './GradeView.vue';
import { makeLab } from '../test/fixtures';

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

async function mountGradeView(url = '/labs/sorting/grade') {
  const el = document.createElement('div');
  document.body.appendChild(el);
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/labs/:labID/grade', component: { render: () => null } },
      { path: '/login', component: { render: () => null } }
    ]
  });
  // GradeView is a tab of the lab layout, which passes the lab id down.
  const labId = url.match(/^\/labs\/([^/]+)\//)?.[1] ?? '';
  const app = createApp(defineComponent({ render: () => h('div', [h(GradeView, { labId, lab: makeLab({ id: labId }) })]) }));
  app.use(router);
  await router.push(url);
  await router.isReady();
  app.mount(el);
  await flush();
  return {
    router,
    unmount() {
      app.unmount();
      el.remove();
    }
  };
}

afterEach(() => {
  document.body.innerHTML = '';
  vi.restoreAllMocks();
});

describe('GradeView', () => {
  it('renders the headline total and free-form breakdown for a published grade', async () => {
    const fetchMock = vi.fn(async () =>
      jsonResponse({
        lab_id: 'colab-2026-p2',
        student_id: '2026001',
        total: '86.5',
        items: [
          { label: '赛道', value: 'throughput' },
          { label: '性能分(85%)', value: '85' },
          { label: '打榜分(15%)', value: '14' }
        ],
        remark: '复核无误',
        updated_at: '2026-06-20T10:00:00Z'
      })
    );
    vi.stubGlobal('fetch', fetchMock);

    const view = await mountGradeView('/labs/colab-2026-p2/grade');

    expect(fetchMock).toHaveBeenCalledWith(
      '/api/labs/colab-2026-p2/grade',
      expect.objectContaining({ credentials: 'include' })
    );
    expect(document.body.textContent).toContain('86.5');
    expect(document.body.textContent).toContain('throughput');
    // Labels come straight from the CSV headers — the platform hardcodes none.
    expect(document.body.textContent).toContain('性能分(85%)');
    expect(document.body.textContent).toContain('打榜分(15%)');
    expect(document.body.textContent).toContain('复核无误');

    view.unmount();
  });

  it('uses the labID route param when present', async () => {
    const fetchMock = vi.fn(async () =>
      jsonResponse({ lab_id: 'sorting', student_id: '2026001', total: '90', items: [], updated_at: '2026-06-20T10:00:00Z' })
    );
    vi.stubGlobal('fetch', fetchMock);

    const view = await mountGradeView('/labs/sorting/grade');

    expect(fetchMock).toHaveBeenCalledWith(
      '/api/labs/sorting/grade',
      expect.objectContaining({ credentials: 'include' })
    );

    view.unmount();
  });

  it('shows the not-published state on 404', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => jsonResponse({ error: { message: '成绩尚未发布' } }, 404)));

    const view = await mountGradeView('/labs/colab-2026-p2/grade');

    expect(document.body.textContent).toContain('成绩尚未发布');

    view.unmount();
  });

  it('shows a login prompt on 401', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => jsonResponse({ error: { message: 'unauthorized' } }, 401)));

    const view = await mountGradeView('/labs/colab-2026-p2/grade');

    expect(document.body.textContent).toContain('登录后查看成绩');
    expect(document.body.textContent).toContain('登录');

    view.unmount();
  });
});
