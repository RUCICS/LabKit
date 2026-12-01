import { describe, expect, it } from 'vitest';
import { createApp, defineComponent, h, nextTick, type Component } from 'vue';
import { createMemoryHistory, createRouter } from 'vue-router';
import LabOverviewView from './LabOverviewView.vue';
import ProblemIntroView from './ProblemIntroView.vue';
import { makeLab, makeProblem } from '../test/fixtures';

async function mount(component: Component, props: Record<string, unknown>) {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/:pathMatch(.*)*', component: { render: () => null } }] });
  await router.push('/');
  await router.isReady();
  const el = document.createElement('div');
  document.body.appendChild(el);
  const app = createApp(defineComponent({ render: () => h(component, props) }));
  app.use(router);
  app.mount(el);
  await nextTick();
  return { el, unmount: () => (app.unmount(), el.remove()) };
}

function links(root: HTMLElement, testid: string) {
  return [...root.querySelectorAll(`[data-testid="${testid}"] a`)].map((a) => [a.textContent?.trim(), a.getAttribute('href')]);
}

describe('materials', () => {
  const lab = makeLab({
    id: 'perflab',
    materials: ['perflab.zip'],
    problems: [makeProblem({ id: 'w1', materials: ['w1.zip'] }), makeProblem({ id: 'w2' })]
  });

  it('offers the lab-wide download on the overview', async () => {
    const { el, unmount } = await mount(LabOverviewView, { lab });
    expect(links(el, 'lab-materials')).toEqual([['perflab.zip', '/api/labs/perflab/materials/perflab.zip']]);
    unmount();
  });

  it('lists the problem files before the lab-wide ones on a problem page', async () => {
    const { el, unmount } = await mount(ProblemIntroView, { lab, problem: lab.problems[0] });
    expect(links(el, 'problem-materials')).toEqual([
      ['w1.zip', '/api/labs/perflab/materials/w1.zip'],
      ['perflab.zip', '/api/labs/perflab/materials/perflab.zip']
    ]);
    expect(el.querySelector('[data-testid="cli-install-link"]')?.getAttribute('href')).toBe('/cli');
    unmount();
  });

  it('shows no materials section when there is nothing to download', async () => {
    const bare = makeLab({ problems: [makeProblem()] });
    const intro = await mount(ProblemIntroView, { lab: bare, problem: bare.problems[0] });
    expect(intro.el.querySelector('[data-testid="problem-materials"]')).toBeNull();
    intro.unmount();
    const overview = await mount(LabOverviewView, { lab: bare });
    expect(overview.el.querySelector('[data-testid="lab-materials"]')).toBeNull();
    overview.unmount();
  });
});
