import { describe, expect, it } from 'vitest';
import { createAppRouter, createMemoryHistory } from './router';

describe('router', () => {
  it('redirects /admin to the admin labs screen', async () => {
    const router = createAppRouter(createMemoryHistory());

    await router.push('/admin?token=secret');
    await router.isReady();

    expect(router.currentRoute.value.name).toBe('admin-labs');
    expect(router.currentRoute.value.path).toBe('/admin/labs');
    expect(router.currentRoute.value.query.token).toBe('secret');
  });

  it('routes /cli to the command-line tool page', async () => {
    const router = createAppRouter(createMemoryHistory());

    await router.push('/cli');
    await router.isReady();

    expect(router.currentRoute.value.name).toBe('cli');
  });

  it('routes /auth/device to the device auth screen', async () => {
    const router = createAppRouter(createMemoryHistory());

    await router.push('/auth/device?user_code=ABCD-EFGH');
    await router.isReady();

    expect(router.currentRoute.value.name).toBe('auth-device');
    expect(router.currentRoute.value.path).toBe('/auth/device');
    expect(router.currentRoute.value.query.user_code).toBe('ABCD-EFGH');
  });

  it('routes problem history URLs to the history screen', async () => {
    const router = createAppRouter(createMemoryHistory());

    await router.push('/labs/perflab/p1/history');
    await router.isReady();

    expect(router.currentRoute.value.name).toBe('history');
    expect(router.currentRoute.value.params).toMatchObject({ labID: 'perflab', problemID: 'p1' });
  });

  it('redirects the legacy /devices path to /profile', async () => {
    const router = createAppRouter(createMemoryHistory());

    await router.push('/devices');
    await router.isReady();

    expect(router.currentRoute.value.name).toBe('profile');
    expect(router.currentRoute.value.path).toBe('/profile');
  });

  it('routes /profile to the profile screen', async () => {
    const router = createAppRouter(createMemoryHistory());

    await router.push('/profile');
    await router.isReady();

    expect(router.currentRoute.value.name).toBe('profile');
    expect(router.currentRoute.value.path).toBe('/profile');
  });

  it('routes /login to the login screen', async () => {
    const router = createAppRouter(createMemoryHistory());

    await router.push('/login?next=/grade');
    await router.isReady();

    expect(router.currentRoute.value.name).toBe('login');
    expect(router.currentRoute.value.query.next).toBe('/grade');
  });

  it('routes /grade to the grade screen', async () => {
    const router = createAppRouter(createMemoryHistory());

    await router.push('/grade');
    await router.isReady();

    expect(router.currentRoute.value.name).toBe('grade');
    expect(router.currentRoute.value.path).toBe('/grade');
  });

  it('routes the lab grade URL to the lab grade tab, not to a problem named grade', async () => {
    const router = createAppRouter(createMemoryHistory());

    await router.push('/labs/perflab/grade');
    await router.isReady();

    expect(router.currentRoute.value.name).toBe('lab-grade');
    expect(router.currentRoute.value.params.labID).toBe('perflab');
    expect(router.currentRoute.value.params.problemID).toBeUndefined();
  });

  it('opens a lab on its overview', async () => {
    const router = createAppRouter(createMemoryHistory());

    await router.push('/labs/perflab');
    await router.isReady();

    expect(router.currentRoute.value.name).toBe('lab-overview');
    expect(router.currentRoute.value.path).toBe('/labs/perflab');
  });

  it('opens a problem on its description by default', async () => {
    const router = createAppRouter(createMemoryHistory());

    await router.push('/labs/perflab/p1');
    await router.isReady();

    expect(router.currentRoute.value.name).toBe('problem-intro');
    expect(router.currentRoute.value.path).toBe('/labs/perflab/p1');
    expect(router.currentRoute.value.params).toMatchObject({ labID: 'perflab', problemID: 'p1' });
  });

  it('routes a problem board URL to the leaderboard tab', async () => {
    const router = createAppRouter(createMemoryHistory());

    await router.push('/labs/perflab/p2/board');
    await router.isReady();

    expect(router.currentRoute.value.name).toBe('leaderboard');
    expect(router.currentRoute.value.params).toMatchObject({ labID: 'perflab', problemID: 'p2' });
  });

  it('routes the submit page outside the problem tabs', async () => {
    const router = createAppRouter(createMemoryHistory());

    await router.push('/labs/perflab/p1/submit');
    await router.isReady();

    expect(router.currentRoute.value.name).toBe('submit');
    expect(router.currentRoute.value.matched).toHaveLength(1);
    expect(router.currentRoute.value.params).toMatchObject({ labID: 'perflab', problemID: 'p1' });
  });

  it('routes the admin queue per problem', async () => {
    const router = createAppRouter(createMemoryHistory());

    await router.push('/admin/labs/perflab/problems/p1/queue');
    await router.isReady();

    expect(router.currentRoute.value.name).toBe('admin-queue');
    expect(router.currentRoute.value.params).toMatchObject({ labID: 'perflab', problemID: 'p1' });
  });
});
