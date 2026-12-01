import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createApp, nextTick } from 'vue';
import SubmitPanel from './SubmitPanel.vue';

async function flushPromises() {
  for (let i = 0; i < 4; i++) {
    await Promise.resolve();
  }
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

// jsdom's Blob has no text(); FileReader is available.
function readText(blob: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result));
    reader.onerror = () => reject(reader.error);
    reader.readAsText(blob);
  });
}

function mountPanel(props: Record<string, unknown>) {
  const el = document.createElement('div');
  document.body.appendChild(el);
  const onSubmitted = vi.fn();
  const app = createApp(SubmitPanel, { onSubmitted, ...props });
  app.mount(el);
  return {
    onSubmitted,
    unmount() {
      app.unmount();
      el.remove();
    }
  };
}

function typeInto(testId: string, value: string) {
  const editor = document.querySelector<HTMLTextAreaElement>(`[data-testid="${testId}"]`);
  expect(editor).not.toBeNull();
  editor!.value = value;
  editor!.dispatchEvent(new Event('input'));
}

function pickFile(testId: string, file: File) {
  const input = document.querySelector<HTMLInputElement>(`[data-testid="${testId}"]`);
  expect(input).not.toBeNull();
  Object.defineProperty(input!, 'files', { value: [file], configurable: true });
  input!.dispatchEvent(new Event('change'));
}

function submitButton() {
  return document.querySelector<HTMLButtonElement>('button[type="submit"]')!;
}

beforeEach(() => {
  document.body.innerHTML = '';
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('SubmitPanel', () => {
  it('enables submit only once every required file has content', async () => {
    const view = mountPanel({ labId: 'perf', files: ['kernel.c', 'README.md'], open: true });
    await nextTick();

    expect(submitButton().disabled).toBe(true);
    typeInto('editor-kernel.c', 'int x;');
    await nextTick();
    expect(submitButton().disabled).toBe(true);
    typeInto('editor-README.md', '# notes');
    await nextTick();
    expect(submitButton().disabled).toBe(false);

    view.unmount();
  });

  it('posts manifest-named files with the web client header and reports the quota', async () => {
    const fetchMock = vi.fn(async () =>
      jsonResponse({ id: 'sub-1', status: 'queued', quota: { daily: 5, used: 1, left: 4, reset_hint: '' } }, 201)
    );
    vi.stubGlobal('fetch', fetchMock);
    const view = mountPanel({ labId: 'perf', files: ['kernel.c', 'README.md'], maxSize: '1MB', open: true });
    await nextTick();

    typeInto('editor-kernel.c', 'int main(void) { return 0; }');
    // A picked file is renamed to the manifest name on upload.
    pickFile('pick-README.md', new File(['# my notes'], 'notes-final.md', { type: 'text/markdown' }));
    await nextTick();
    expect(document.body.textContent).toContain('notes-final.md');

    document.querySelector('form')!.dispatchEvent(new Event('submit', { cancelable: true }));
    await flushPromises();

    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe('/api/labs/perf/submit');
    expect(init.method).toBe('POST');
    expect(init.credentials).toBe('include');
    expect(new Headers(init.headers).get('X-LabKit-Client')).toBe('web');
    const parts = (init.body as FormData).getAll('files') as File[];
    expect(parts.map((part) => part.name)).toEqual(['kernel.c', 'README.md']);
    expect(await readText(parts[0])).toBe('int main(void) { return 0; }');
    expect(await readText(parts[1])).toBe('# my notes');

    expect(view.onSubmitted).toHaveBeenCalledWith({ daily: 5, used: 1, left: 4, reset_hint: '' });
    expect(document.body.textContent).toContain('已提交，正在排队评测。');

    view.unmount();
  });

  it('shows the API error when the submission is refused', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => jsonResponse({ error: { message: 'Daily submission limit reached (5/5).' } }, 429))
    );
    const view = mountPanel({ labId: 'perf', files: ['kernel.c'], open: true });
    await nextTick();

    typeInto('editor-kernel.c', 'int x;');
    await nextTick();
    document.querySelector('form')!.dispatchEvent(new Event('submit', { cancelable: true }));
    await flushPromises();

    expect(document.querySelector('[role="alert"]')?.textContent).toContain('Daily submission limit reached');
    expect(view.onSubmitted).not.toHaveBeenCalled();

    view.unmount();
  });

  it('does not offer a form when the lab is not open', async () => {
    const view = mountPanel({ labId: 'perf', files: ['kernel.c'], open: false });
    await nextTick();

    expect(document.querySelector('form')).toBeNull();
    expect(document.body.textContent).toContain('该 Lab 当前不接受提交。');

    view.unmount();
  });
});
