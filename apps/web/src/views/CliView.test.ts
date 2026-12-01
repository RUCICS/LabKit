import { describe, expect, it } from 'vitest';
import { createApp, defineComponent, h, nextTick, type Component } from 'vue';
import { createMemoryHistory, createRouter } from 'vue-router';
import CliView from './CliView.vue';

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

describe('CliView', () => {
  it('gives install commands that download from this server', async () => {
    const { el, unmount } = await mount(CliView, {});
    const origin = window.location.origin;
    expect(el.querySelector('[data-testid="cli-unix-install"]')?.textContent).toBe(`curl -fsSL ${origin}/api/cli/install.sh | sh`);
    expect(el.querySelector('[data-testid="cli-windows-install"]')?.textContent).toBe(`irm ${origin}/api/cli/install.ps1 | iex`);
    expect(el.querySelector('[data-testid="cli-auth"]')?.textContent).toBe(`labkit --server-url ${origin} auth`);
    unmount();
  });
});
