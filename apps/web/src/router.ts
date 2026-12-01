import { createRouter, createWebHistory } from 'vue-router';
import AdminLabsView from './views/AdminLabsView.vue';
import AdminLoginView from './views/AdminLoginView.vue';
import AdminQueueView from './views/AdminQueueView.vue';
import AuthConfirmView from './views/AuthConfirmView.vue';
import DeviceAuthView from './views/DeviceAuthView.vue';
import GradeView from './views/GradeView.vue';
import GradesIndexView from './views/GradesIndexView.vue';
import HistoryView from './views/HistoryView.vue';
import LabLayout from './views/LabLayout.vue';
import LabListView from './views/LabListView.vue';
import LoginView from './views/LoginView.vue';
import ProfileView from './views/ProfileView.vue';
import SubmitView from './views/SubmitView.vue';
import LeaderboardView from './views/LeaderboardView.vue';
import { readAdminToken, sessionToken } from './lib/admin';

export function createAppRouter(history = createWebHistory()) {
  return createRouter({
    history,
    routes: [
      {
        path: '/',
        name: 'home',
        component: LabListView
      },
      {
        // Board, history and grade share one header (title, schedule, tabs)
        // that stays mounted while the tab content changes underneath it.
        path: '/labs/:labID',
        component: LabLayout,
        props: (route) => ({
          labId: String(route.params.labID)
        }),
        children: [
          { path: '', redirect: (to) => `/labs/${encodeURIComponent(String(to.params.labID))}/board` },
          { path: 'board', name: 'leaderboard', component: LeaderboardView },
          { path: 'history', name: 'history', component: HistoryView },
          { path: 'grade', name: 'lab-grade', component: GradeView }
        ]
      },
      {
        path: '/labs/:labID/submit',
        name: 'submit',
        component: SubmitView,
        props: (route) => ({
          labId: String(route.params.labID)
        })
      },
      {
        path: '/auth/device',
        name: 'auth-device',
        component: DeviceAuthView
      },
      {
        path: '/auth/confirm',
        name: 'auth-confirm',
        component: AuthConfirmView
      },
      {
        path: '/login',
        name: 'login',
        component: LoginView
      },
      {
        path: '/grade',
        name: 'grade',
        component: GradesIndexView
      },
      {
        path: '/profile',
        name: 'profile',
        component: ProfileView
      },
      {
        path: '/devices',
        redirect: '/profile'
      },
      {
        path: '/admin',
        redirect: (to) => ({
          path: '/admin/labs',
          query: to.query
        })
      },
      {
        path: '/admin/login',
        name: 'admin-login',
        component: AdminLoginView
      },
      {
        path: '/admin/labs',
        name: 'admin-labs',
        component: AdminLabsView
      },
      {
        path: '/admin/labs/:labID/queue',
        name: 'admin-queue',
        component: AdminQueueView,
        props: (route) => ({
          labId: String(route.params.labID)
        })
      }
    ]
  });
}

export const router = createAppRouter();

router.beforeEach((to) => {
  if (!to.path.startsWith('/admin')) return;
  if (to.name === 'admin-login') return;

  // ?token=xxx shortcut: store as session-only (don't persist URL-delivered tokens) and strip from URL
  if (typeof to.query.token === 'string' && to.query.token.trim() !== '') {
    sessionToken(to.query.token.trim());
    const { token: _removed, ...rest } = to.query;
    return { ...to, query: rest, replace: true };
  }

  if (!readAdminToken()) {
    return { name: 'admin-login' };
  }
});

export { createMemoryHistory } from 'vue-router';
