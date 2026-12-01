import type { Lab, Problem } from '../lib/labs';
import type { LabManifest } from '../lib/manifest';

/** A fetch Response stand-in carrying a JSON payload. */
export function json(payload: unknown, status = 200) {
  return {
    ok: status >= 200 && status < 300,
    status,
    json: async () => payload,
    text: async () => JSON.stringify(payload)
  } as Response;
}

/** A problem as the API returns it, open until far in the future. */
export function makeProblem(overrides: Partial<Problem> = {}): Problem {
  return {
    id: 'p1',
    name: 'Sorting',
    description: '',
    materials: [],
    submit: { files: ['sort.c'], max_size: '1MB' },
    eval: { timeout: 120 },
    quota: { daily: 3, free: [] },
    metrics: [
      { id: 'runtime_ms', name: 'Runtime', sort: 'asc', unit: 'ms' },
      { id: 'latency_ms', name: 'Latency', sort: 'asc', unit: 'ms' }
    ],
    board: { rank_by: 'runtime_ms', pick: false, rank_all: null },
    schedule: { open: '2026-01-01T00:00:00Z', close: '2099-06-01T00:00:00Z' },
    schedule_override: {},
    phase: 'open',
    ...overrides
  };
}

/** A visible lab with the given problems (one open problem by default). */
export function makeLab(overrides: Partial<Lab> = {}): Lab {
  return {
    id: 'algo',
    name: 'Algo Lab',
    description: '',
    materials: [],
    schedule: { visible: '2026-01-01T00:00:00Z', open: '2026-01-01T00:00:00Z', close: '2099-06-01T00:00:00Z' },
    phase: 'open',
    visible: true,
    problems: [makeProblem()],
    manifest_updated_at: '2026-01-01T00:00:00Z',
    ...overrides
  };
}

/** A two-problem lab manifest as `GET /api/admin/labs/{lab}` returns it. */
export function makeManifest(): LabManifest {
  return {
    lab: { id: 'perflab', name: 'Perf Lab', description: '## 实验简介\n材料包见 "README"。\n' },
    schedule: { visible: '2026-12-01T00:00:00+08:00', open: '2026-12-02T00:00:00+08:00', close: '2026-12-21T23:59:00+08:00' },
    problems: [
      {
        id: 'p1',
        name: 'Edge Detection',
        description: '本题要求……',
        submit: { files: ['kernel.c'], max_size: '256KB' },
        eval: { image: 'labkit-perf-p1:2026', timeout: 120 },
        quota: { daily: 10, free: ['build_failed'] },
        metrics: [{ id: 'speedup', name: 'Speedup', sort: 'desc', unit: 'x' }],
        board: { rank_by: 'speedup', pick: false, rank_all: null },
        schedule: { close: '2026-12-14T23:59:00+08:00' }
      },
      {
        id: 'p2',
        name: 'Range Query',
        description: '',
        submit: { files: ['query.c'], max_size: '1MB' },
        eval: { image: 'labkit-perf-p2:2026', timeout: 300 },
        quota: { daily: 5, free: [] },
        metrics: [
          { id: 'speedup', name: 'Speedup', sort: 'desc', unit: 'x' },
          { id: 'misses', name: 'Misses', sort: 'asc', unit: '' }
        ],
        board: { rank_by: 'speedup', pick: true, rank_all: true },
        schedule: {}
      }
    ]
  };
}
