import { afterEach, describe, expect, it } from 'vitest';
import { createApp, h, nextTick } from 'vue';
import ProblemIntroView from './ProblemIntroView.vue';
import type { Problem } from '../lib/labs';
import { makeLab, makeProblem } from '../test/fixtures';

async function mountIntro(problem: Problem) {
  const lab = makeLab({ id: 'perflab', problems: [problem] });
  const el = document.createElement('div');
  document.body.appendChild(el);
  const app = createApp({ render: () => h(ProblemIntroView, { lab, problem }) });
  app.mount(el);
  await nextTick();
  return {
    unmount() {
      app.unmount();
      el.remove();
    }
  };
}

afterEach(() => {
  document.body.innerHTML = '';
});

describe('ProblemIntroView', () => {
  it('renders the problem description as Markdown beside the submission rules', async () => {
    const view = await mountIntro(
      makeProblem({
        id: 'p1',
        description: '## 任务\n\n在 `kernel.c` 里写出更快的 **fast_edge()**。\n\n- 只能修改 kernel.c\n- 不能用多线程\n\n```\n$ labkit submit p1\n```\n\n详见 https://example.com/perf',
        submit: { files: ['kernel.c'], max_size: '256KB' },
        eval: { timeout: 120 },
        quota: { daily: 10, free: [] },
        metrics: [{ id: 'speedup', name: 'Speedup', sort: 'desc', unit: 'x' }],
        schedule: { open: '2026-11-20T00:00:00Z', close: '2026-12-14T15:59:00Z' },
        schedule_override: { close: '2026-12-14T15:59:00Z' }
      })
    );

    const article = document.querySelector('[data-testid="problem-description"]')!;
    expect(article.querySelector('h2')?.textContent).toBe('任务');
    expect(article.querySelector('p code')?.textContent).toBe('kernel.c');
    expect(article.querySelector('strong')?.textContent).toBe('fast_edge()');
    expect(article.querySelectorAll('li')).toHaveLength(2);
    expect(article.querySelector('pre code')?.textContent).toBe('$ labkit submit p1\n');
    expect(article.querySelector('a')?.getAttribute('href')).toBe('https://example.com/perf');

    const text = document.body.textContent ?? '';
    expect(text).toContain('256KB');
    expect(text).toContain('120s');
    expect(text).toContain('越大越好 · x');
    expect(text).toContain('labkit submit p1');
    expect(text).toContain('labkit board p1');
    expect(document.querySelector('[data-testid="schedule-note"]')?.textContent).toContain('截止时间为本题单独设置，早于实验整体截止');

    view.unmount();
  });

  it('shows raw HTML in a description as text instead of rendering it', async () => {
    const view = await mountIntro(
      makeProblem({
        description: 'hello <img src=x onerror="alert(1)"> <script>alert(2)</script>\n\n<div class="x">block</div>\n\n[link](javascript:alert(3))'
      })
    );

    const article = document.querySelector('[data-testid="problem-description"]')!;
    expect(article.querySelector('img')).toBeNull();
    expect(article.querySelector('script')).toBeNull();
    expect(article.querySelector('div')).toBeNull();
    expect(article.textContent).toContain('<img src=x onerror="alert(1)">');
    expect(article.textContent).toContain('<script>alert(2)</script>');
    expect(article.querySelector('a')).toBeNull();

    view.unmount();
  });
});
