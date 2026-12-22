import { afterEach, describe, expect, it, vi } from 'vitest';
import { createApp, nextTick } from 'vue';
import LabEditDrawer from './LabEditDrawer.vue';
import { adminTokenStorageKey } from '../../lib/admin';
import { manifestToToml } from '../../lib/manifest';
import { json, makeManifest } from '../../test/fixtures';

async function flush() {
  for (let i = 0; i < 4; i++) {
    await Promise.resolve();
  }
  await nextTick();
  await nextTick();
}

/** A fresh payload per request: the drawer edits the object it was given. */
function adminLab() {
  return { id: 'perflab', name: 'Perf Lab', manifest: makeManifest(), manifest_updated_at: '2026-12-01T00:00:00Z' };
}

type Call = { url: string; init?: RequestInit };

/** Serves the lab manifest and records every request; writes answer with `saveResponse`. */
function stubAPI(saveResponse: () => Response = () => json({ id: 'perflab' })) {
  const calls: Call[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      calls.push({ url, init });
      if (!init?.method && url === '/api/admin/labs/perflab') return json(adminLab());
      if (init?.method === 'PUT' || init?.method === 'POST') return saveResponse();
      throw new Error(`unexpected fetch ${init?.method ?? 'GET'} ${url}`);
    })
  );
  return calls;
}

function mountDrawer(labId: string | null) {
  window.sessionStorage.setItem(adminTokenStorageKey, 'test-token');
  const el = document.createElement('div');
  document.body.appendChild(el);
  const onSaved = vi.fn();
  const app = createApp(LabEditDrawer, { labId, open: true, onClose: vi.fn(), onSaved });
  app.mount(el);
  return {
    onSaved,
    unmount() {
      app.unmount();
      el.remove();
    }
  };
}

function drawer() {
  return document.querySelector('[data-testid="lab-edit-drawer"]') as HTMLElement;
}

function button(label: string) {
  return Array.from(drawer().querySelectorAll('button')).find((b) => b.textContent?.trim() === label) as HTMLButtonElement;
}

function groups() {
  return Array.from(drawer().querySelectorAll<HTMLElement>('[data-testid="problem-group"]'));
}

function setInput(input: HTMLInputElement | HTMLTextAreaElement, value: string) {
  input.value = value;
  input.dispatchEvent(new Event('input'));
}

async function save() {
  (drawer().querySelector('[data-testid="save-lab"]') as HTMLButtonElement).click();
  await flush();
}

function writes(calls: Call[]) {
  return calls.filter((call) => call.init?.method === 'PUT' || call.init?.method === 'POST');
}

afterEach(() => {
  document.body.innerHTML = '';
  vi.unstubAllGlobals();
  window.sessionStorage.clear();
});

describe('LabEditDrawer', () => {
  it('shows each problem as a collapsible group with its schedule override', async () => {
    stubAPI();
    const view = mountDrawer('perflab');
    await flush();

    expect(drawer().textContent).toContain('Perf Lab');
    expect(groups()).toHaveLength(2);
    const [p1, p2] = groups();
    expect(p1.textContent).toContain('Edge Detection');
    expect(p1.querySelector('.group__tag')?.textContent).toBe('截止单独设置');
    expect(p2.querySelector('.group__tag')).toBeNull();
    const head = p1.querySelector('.group__head') as HTMLButtonElement;
    expect(head.getAttribute('aria-expanded')).toBe('false');
    head.click();
    await nextTick();
    expect(head.getAttribute('aria-expanded')).toBe('true');
    expect((p1.querySelector('[data-testid="problem-daily"]') as HTMLInputElement).value).toBe('10');

    view.unmount();
  });

  it('saves the whole lab manifest with PUT, keeping unedited times as written', async () => {
    const calls = stubAPI();
    const view = mountDrawer('perflab');
    await flush();

    setInput(groups()[1].querySelector('[data-testid="problem-name"]') as HTMLInputElement, 'Range Query II');
    await save();

    const [put] = writes(calls);
    expect(put.url).toBe('/api/admin/labs/perflab');
    expect(put.init?.method).toBe('PUT');
    const headers = new Headers(put.init?.headers);
    expect(headers.get('Authorization')).toBe('Bearer test-token');
    expect(headers.get('Content-Type')).toBe('application/json');
    const expected = makeManifest();
    expected.problems[1].name = 'Range Query II';
    expect(JSON.parse(String(put.init?.body))).toEqual(expected);
    expect(view.onSaved).toHaveBeenCalledWith('perflab');

    view.unmount();
  });

  it('adds and removes problems before saving', async () => {
    const calls = stubAPI();
    const view = mountDrawer('perflab');
    await flush();

    (drawer().querySelector('[data-testid="remove-problem"]') as HTMLButtonElement).click();
    (drawer().querySelector('[data-testid="add-problem"]') as HTMLButtonElement).click();
    await nextTick();
    expect(groups()).toHaveLength(2);
    const added = groups()[1];
    expect(added.querySelector('.group__head')?.getAttribute('aria-expanded')).toBe('true');
    setInput(added.querySelector('[data-testid="problem-id"]') as HTMLInputElement, 'p3');
    await save();

    const body = JSON.parse(String(writes(calls)[0].init?.body));
    expect(body.problems.map((problem: { id: string }) => problem.id)).toEqual(['p2', 'p3']);

    view.unmount();
  });

  it('switching a problem back to the lab schedule drops its override', async () => {
    const calls = stubAPI();
    const view = mountDrawer('perflab');
    await flush();

    const p1 = groups()[0];
    const inherit = Array.from(p1.querySelectorAll<HTMLButtonElement>('[role="tab"]')).find((tab) => tab.textContent?.trim() === '沿用实验')!;
    inherit.click();
    await nextTick();
    expect(p1.querySelector('.group__tag')).toBeNull();
    await save();

    expect(JSON.parse(String(writes(calls)[0].init?.body)).problems[0].schedule).toEqual({});

    view.unmount();
  });

  it('sets a late window and removes it again when the field is cleared', async () => {
    const calls = stubAPI();
    const view = mountDrawer('perflab');
    await flush();

    const change = async (value: string) => {
      const input = drawer().querySelector('[data-testid="lab-late-close"]') as HTMLInputElement;
      input.value = value;
      input.dispatchEvent(new Event('change'));
      await nextTick();
      await save();
      return JSON.parse(String(writes(calls).at(-1)!.init!.body)).schedule;
    };

    expect((await change('2026-12-28T23:59')).late_close).toBe(new Date('2026-12-28T23:59').toISOString());
    expect(await change('')).not.toHaveProperty('late_close');

    view.unmount();
  });

  it('edits the whole file as TOML and saves the text as written', async () => {
    const calls = stubAPI();
    const view = mountDrawer('perflab');
    await flush();

    button('TOML').click();
    await nextTick();
    const editor = drawer().querySelector('[data-testid="toml-editor"]') as HTMLTextAreaElement;
    expect(editor.value).toBe(manifestToToml(makeManifest()));
    const edited = editor.value.replace('name = "Edge Detection"', 'name = "Edge Detection v2"');
    setInput(editor, edited);
    await save();

    const [put] = writes(calls);
    expect(put.url).toBe('/api/admin/labs/perflab');
    expect(put.init?.body).toBe(edited);
    expect(new Headers(put.init?.headers).get('Content-Type')).toBe('text/plain');

    view.unmount();
  });

  it('carries TOML edits back into the form', async () => {
    stubAPI();
    const view = mountDrawer('perflab');
    await flush();

    button('TOML').click();
    await nextTick();
    const editor = drawer().querySelector('[data-testid="toml-editor"]') as HTMLTextAreaElement;
    setInput(editor, editor.value.replace('daily = 10', 'daily = 12'));
    button('表单').click();
    await nextTick();

    expect(groups()).toHaveLength(2);
    expect((groups()[0].querySelector('[data-testid="problem-daily"]') as HTMLInputElement).value).toBe('12');

    view.unmount();
  });

  it('stays in TOML mode and says why when the text cannot become the form', async () => {
    stubAPI();
    const view = mountDrawer('perflab');
    await flush();

    button('TOML').click();
    await nextTick();
    const editor = drawer().querySelector('[data-testid="toml-editor"]') as HTMLTextAreaElement;
    setInput(editor, editor.value.replace('[problem.board]', '[problem.board]\ncolour = "red"'));
    button('表单').click();
    await nextTick();

    expect(drawer().querySelector('[data-testid="toml-editor"]')).not.toBeNull();
    expect(drawer().querySelector('[data-testid="toml-error"]')?.textContent).toContain('problem[0].board.colour');

    view.unmount();
  });

  it('imports a new lab with POST', async () => {
    const calls = stubAPI(() => json({ id: 'newlab' }, 201));
    const view = mountDrawer(null);
    await flush();

    expect(groups()).toHaveLength(1);
    setInput(drawer().querySelector('[data-testid="lab-id"]') as HTMLInputElement, 'newlab');
    setInput(drawer().querySelector('[data-testid="lab-name"]') as HTMLInputElement, 'New Lab');
    await save();

    const [post] = writes(calls);
    expect(post.url).toBe('/api/admin/labs');
    expect(post.init?.method).toBe('POST');
    expect(JSON.parse(String(post.init?.body)).lab).toEqual({ id: 'newlab', name: 'New Lab', description: '' });
    expect(view.onSaved).toHaveBeenCalledWith('newlab');

    view.unmount();
  });

  it('explains a rejected update', async () => {
    stubAPI(() => json({ error: { code: 'problem_has_submissions', message: 'problem has submissions: "p1"' } }, 409));
    const view = mountDrawer('perflab');
    await flush();

    (drawer().querySelector('[data-testid="remove-problem"]') as HTMLButtonElement).click();
    await save();

    expect(drawer().querySelector('[data-testid="save-error"]')?.textContent).toBe('已有提交的题目不能删除：problem has submissions: "p1"');
    expect(view.onSaved).not.toHaveBeenCalled();

    view.unmount();
  });
});
