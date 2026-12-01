import { computed, createApp, defineComponent, h, Transition, type VNode } from 'vue';
import { RouterLink, RouterView, type RouteLocationNormalizedLoaded } from 'vue-router';
import { readAdminToken } from './lib/admin';
import { isAuthenticated, login, refreshSession, sessionLoaded, sessionUser } from './lib/session';
import { createAppPinia } from './stores';
import { router } from './router';
import './styles/main.css';

/** Routes that render a standalone centred card instead of the navigation shell. */
const BARE_ROUTES = new Set(['auth-device', 'auth-confirm', 'login', 'admin-login']);

/**
 * The lab tabs, and the problem tabs of one lab, each share a layout whose
 * header must stay mounted while the tab or problem changes, so each group
 * shares one transition key.
 */
function pageKey(route: RouteLocationNormalizedLoaded) {
  switch (route.matched[0]?.path) {
    case '/labs/:labID':
      return `lab:${String(route.params.labID)}`;
    case '/labs/:labID/:problemID':
      return `problem:${String(route.params.labID)}`;
    default:
      return route.path;
  }
}

const App = defineComponent({
  name: 'LabKitApp',
  setup() {
    const route = router.currentRoute;
    const isBare = computed(() => BARE_ROUTES.has(String(route.value.name ?? '')));
    // Re-read on every navigation: the admin token is set by the /admin route guard.
    const showAdmin = computed(() => {
      void route.value.fullPath;
      return readAdminToken() !== '';
    });
    const userLabel = computed(() => sessionUser.value?.nickname?.trim() || sessionUser.value?.student_id || '');
    const userInitial = computed(() => Array.from(userLabel.value)[0]?.toUpperCase() ?? '?');

    void refreshSession();

    /** Marks a link active when the current path belongs to its section. */
    function navLink(to: string, label: string, section: (path: string) => boolean) {
      return h(
        RouterLink,
        { to, class: ['topnav__link', { 'is-active': section(route.value.path) }], activeClass: '', exactActiveClass: '' },
        { default: () => label }
      );
    }

    function renderNav() {
      return h('header', { class: 'topnav' }, [
        h('div', { class: 'topnav__inner' }, [
          h(
            RouterLink,
            { to: '/', class: 'topnav__brand', 'aria-label': 'LabKit 首页' },
            {
              default: () => [
                h('span', { class: 'topnav__logo', 'aria-hidden': 'true' }, 'L'),
                h('span', null, 'LabKit')
              ]
            }
          ),
          h('nav', { class: 'topnav__links', 'aria-label': '主导航' }, [
            navLink('/', '实验', (path) => path === '/' || path.startsWith('/labs/')),
            isAuthenticated.value ? navLink('/grade', '成绩', (path) => path === '/grade') : null,
            showAdmin.value ? navLink('/admin/labs', '管理', (path) => path.startsWith('/admin')) : null
          ]),
          h('div', { class: 'topnav__right' }, [
            isAuthenticated.value
              ? h(
                  RouterLink,
                  { to: '/profile', class: 'topnav__user', title: '个人设置' },
                  {
                    default: () => [
                      h('span', { class: 'topnav__avatar', 'aria-hidden': 'true' }, userInitial.value),
                      h('span', { class: 'topnav__user-name' }, userLabel.value)
                    ]
                  }
                )
              : sessionLoaded.value
                ? h(
                    'button',
                    {
                      type: 'button',
                      class: 'button button--sm',
                      'data-testid': 'sign-in',
                      onClick: () => login()
                    },
                    '登录'
                  )
                : null
          ])
        ])
      ]);
    }

    return () =>
      h('div', { class: 'app-shell', 'data-testid': 'app-shell' }, [
        isBare.value ? null : renderNav(),
        h('main', { class: ['app-main', isBare.value ? 'app-main--bare' : ''] }, [
          h(RouterView, null, {
            default: ({ Component, route: current }: { Component: VNode | undefined; route: RouteLocationNormalizedLoaded }) =>
              h(Transition, { name: 'page', mode: 'out-in' }, () =>
                Component ? h(Component, { key: pageKey(current) }) : null
              )
          })
        ])
      ]);
  }
});

createApp(App).use(createAppPinia()).use(router).mount('#app');
