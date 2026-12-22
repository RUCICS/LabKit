import { parse as parseToml, TomlDate } from 'smol-toml';
import type { LeaderboardMetricSort } from '../components/board/types';

/**
 * The editable lab manifest as `GET /api/admin/labs/{lab}` returns it
 * (packages/go/manifest/lab.go). The API accepts the same object back as
 * JSON, decoded strictly: unknown keys are rejected, so only these keys may
 * be sent.
 */
export interface ManifestMetric {
  id: string;
  name: string;
  sort: LeaderboardMetricSort;
  unit: string;
  /** "pass": a 0/1 mark ranked by who passed first; the API omits it otherwise. */
  kind?: 'pass';
}

export interface ManifestProblem {
  id: string;
  name: string;
  description: string;
  /** Downloadable files for this problem; the API omits an empty list. */
  materials?: string[];
  submit: { files: string[]; max_size: string };
  eval: { image: string; timeout: number };
  quota: { daily: number; free: string[] };
  metrics: ManifestMetric[];
  board: { rank_by: string; pick: boolean; rank_all: boolean | null };
  /** Overrides of the lab schedule; a missing key inherits it. */
  schedule: { open?: string; close?: string; late_close?: string };
}

export interface LabManifest {
  lab: { id: string; name: string; description: string; materials?: string[] };
  /** `late_close` ends the late window after `close`; missing means none. */
  schedule: { visible: string; open: string; close: string; late_close?: string };
  problems: ManifestProblem[];
}

/** `GET /api/admin/labs/{lab}`. */
export interface AdminLabManifest {
  id: string;
  name: string;
  manifest: LabManifest;
  manifest_updated_at: string;
}

export function blankProblem(): ManifestProblem {
  return {
    id: '',
    name: '',
    description: '',
    submit: { files: [], max_size: '1MB' },
    eval: { image: '', timeout: 300 },
    quota: { daily: 10, free: [] },
    metrics: [],
    board: { rank_by: '', pick: false, rank_all: null },
    schedule: {}
  };
}

export function blankManifest(): LabManifest {
  return {
    lab: { id: '', name: '', description: '' },
    schedule: { visible: '', open: '', close: '' },
    problems: [blankProblem()]
  };
}

/**
 * The JSON body for `POST`/`PUT /api/admin/labs[/{lab}]`. Go cannot decode
 * an empty string as a time, so unset times are left out: an unset
 * `visible` defaults to `open`, an unset problem open/close inherits the lab.
 */
export function manifestToJSON(manifest: LabManifest): string {
  const { visible, open, close, late_close } = manifest.schedule;
  return JSON.stringify({
    lab: manifest.lab,
    schedule: { ...(visible ? { visible } : {}), open, close, ...(late_close ? { late_close } : {}) },
    problems: manifest.problems.map((problem) => ({
      ...problem,
      schedule: {
        ...(problem.schedule.open ? { open: problem.schedule.open } : {}),
        ...(problem.schedule.close ? { close: problem.schedule.close } : {}),
        ...(problem.schedule.late_close ? { late_close: problem.schedule.late_close } : {})
      }
    }))
  });
}

// ── TOML ──
// The file shape is the one authors write by hand (design doc §3):
// [lab], [schedule], then one [[problem]] per problem with its
// [problem.submit], [problem.eval], [problem.quota], [[problem.metric]],
// [problem.board] and optional [problem.schedule] sub-tables.

const RFC3339 = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})$/;

function tomlString(value: string) {
  if (!value.includes('\n')) {
    // A JSON string literal is a valid TOML basic string.
    return JSON.stringify(value);
  }
  // Multi-line basic string; every quote is escaped so no run of three can
  // close it early. The newline after the opening delimiter is not part of
  // the value.
  const escaped = value.replace(/[\\"\u0000-\u0008\u000b-\u001f\u007f]/g, (char) => {
    switch (char) {
      case '\\':
        return '\\\\';
      case '"':
        return '\\"';
      case '\r':
        return '\\r';
      default:
        return `\\u${char.charCodeAt(0).toString(16).padStart(4, '0')}`;
    }
  });
  return `"""\n${escaped}"""`;
}

function tomlTime(value: string, key: string) {
  if (!RFC3339.test(value)) {
    throw new Error(`${key} 不是带时区的时间：${JSON.stringify(value)}`);
  }
  return value;
}

function tomlList(values: string[]) {
  return `[${values.map(tomlString).join(', ')}]`;
}

export function manifestToToml(manifest: LabManifest): string {
  const out: string[] = [];
  const line = (key: string, value: string) => out.push(`${key} = ${value}`);

  out.push('[lab]');
  line('id', tomlString(manifest.lab.id));
  line('name', tomlString(manifest.lab.name));
  if (manifest.lab.description) line('description', tomlString(manifest.lab.description));
  if (manifest.lab.materials?.length) line('materials', tomlList(manifest.lab.materials));

  out.push('', '[schedule]');
  const { visible, open, close, late_close } = manifest.schedule;
  if (visible) line('visible', tomlTime(visible, 'schedule.visible'));
  if (open) line('open', tomlTime(open, 'schedule.open'));
  if (close) line('close', tomlTime(close, 'schedule.close'));
  if (late_close) line('late_close', tomlTime(late_close, 'schedule.late_close'));

  manifest.problems.forEach((problem, index) => {
    const at = `problem[${index}]`;
    out.push('', '[[problem]]');
    line('id', tomlString(problem.id));
    line('name', tomlString(problem.name));
    if (problem.description) line('description', tomlString(problem.description));
    if (problem.materials?.length) line('materials', tomlList(problem.materials));

    out.push('', '[problem.submit]');
    line('files', tomlList(problem.submit.files));
    line('max_size', tomlString(problem.submit.max_size));

    out.push('', '[problem.eval]');
    line('image', tomlString(problem.eval.image));
    line('timeout', String(problem.eval.timeout));

    out.push('', '[problem.quota]');
    line('daily', String(problem.quota.daily));
    line('free', tomlList(problem.quota.free));

    for (const metric of problem.metrics) {
      out.push('', '[[problem.metric]]');
      line('id', tomlString(metric.id));
      line('name', tomlString(metric.name));
      line('sort', tomlString(metric.sort));
      if (metric.unit) line('unit', tomlString(metric.unit));
      if (metric.kind) line('kind', tomlString(metric.kind));
    }

    out.push('', '[problem.board]');
    line('rank_by', tomlString(problem.board.rank_by));
    line('pick', String(problem.board.pick));
    if (problem.board.rank_all !== null) line('rank_all', String(problem.board.rank_all));

    if (problem.schedule.open || problem.schedule.close || problem.schedule.late_close) {
      out.push('', '[problem.schedule]');
      if (problem.schedule.open) line('open', tomlTime(problem.schedule.open, `${at}.schedule.open`));
      if (problem.schedule.close) line('close', tomlTime(problem.schedule.close, `${at}.schedule.close`));
      if (problem.schedule.late_close) line('late_close', tomlTime(problem.schedule.late_close, `${at}.schedule.late_close`));
    }
  });

  return `${out.join('\n')}\n`;
}

/**
 * Reads a TOML lab manifest into the editable object. Unknown keys and
 * wrong types are errors, as they are on the server: switching to the form
 * must not silently drop what the form cannot show.
 */
export function manifestFromToml(text: string): LabManifest {
  const root = table(parseToml(text), '');
  known(root, '', ['lab', 'schedule', 'problem']);
  const lab = table(root.lab ?? {}, 'lab');
  known(lab, 'lab', ['id', 'name', 'description', 'materials']);
  const labMaterials = strings(lab.materials, 'lab.materials');
  const schedule = table(root.schedule ?? {}, 'schedule');
  known(schedule, 'schedule', ['visible', 'open', 'close', 'late_close']);
  const lateClose = time(schedule.late_close, 'schedule.late_close');
  const problems = list(root.problem ?? [], 'problem');

  return {
    lab: {
      id: str(lab.id, 'lab.id'),
      name: str(lab.name, 'lab.name'),
      description: str(lab.description, 'lab.description'),
      ...(labMaterials.length ? { materials: labMaterials } : {})
    },
    schedule: {
      visible: time(schedule.visible, 'schedule.visible'),
      open: time(schedule.open, 'schedule.open'),
      close: time(schedule.close, 'schedule.close'),
      ...(lateClose ? { late_close: lateClose } : {})
    },
    problems: problems.map((raw, index) => readProblem(raw, `problem[${index}]`))
  };
}

function readProblem(raw: unknown, at: string): ManifestProblem {
  const problem = table(raw, at);
  known(problem, at, ['id', 'name', 'description', 'materials', 'submit', 'eval', 'quota', 'metric', 'board', 'schedule']);
  const materials = strings(problem.materials, `${at}.materials`);
  const submit = table(problem.submit ?? {}, `${at}.submit`);
  known(submit, `${at}.submit`, ['files', 'max_size']);
  const evaluation = table(problem.eval ?? {}, `${at}.eval`);
  known(evaluation, `${at}.eval`, ['image', 'timeout']);
  const quota = table(problem.quota ?? {}, `${at}.quota`);
  known(quota, `${at}.quota`, ['daily', 'free']);
  const board = table(problem.board ?? {}, `${at}.board`);
  known(board, `${at}.board`, ['rank_by', 'pick', 'rank_all']);
  const schedule = table(problem.schedule ?? {}, `${at}.schedule`);
  known(schedule, `${at}.schedule`, ['open', 'close', 'late_close']);
  const open = time(schedule.open, `${at}.schedule.open`);
  const close = time(schedule.close, `${at}.schedule.close`);
  const lateClose = time(schedule.late_close, `${at}.schedule.late_close`);

  return {
    id: str(problem.id, `${at}.id`),
    name: str(problem.name, `${at}.name`),
    description: str(problem.description, `${at}.description`),
    ...(materials.length ? { materials } : {}),
    submit: {
      files: strings(submit.files, `${at}.submit.files`),
      max_size: str(submit.max_size, `${at}.submit.max_size`)
    },
    eval: {
      image: str(evaluation.image, `${at}.eval.image`),
      timeout: int(evaluation.timeout, `${at}.eval.timeout`)
    },
    quota: {
      daily: int(quota.daily, `${at}.quota.daily`),
      free: strings(quota.free, `${at}.quota.free`)
    },
    metrics: list(problem.metric ?? [], `${at}.metric`).map((rawMetric, index) => {
      const metricAt = `${at}.metric[${index}]`;
      const metric = table(rawMetric, metricAt);
      known(metric, metricAt, ['id', 'name', 'sort', 'unit', 'kind']);
      const kind = str(metric.kind, `${metricAt}.kind`);
      if (kind !== '' && kind !== 'pass') {
        throw new Error(`${metricAt}.kind 只能不写或写 "pass"`);
      }
      // A pass mark ranks passed first; the server fills in the same default.
      const sort = str(metric.sort, `${metricAt}.sort`) || (kind === 'pass' ? 'desc' : '');
      if (sort !== 'asc' && sort !== 'desc') {
        throw new Error(`${metricAt}.sort 只能是 "asc" 或 "desc"`);
      }
      return {
        id: str(metric.id, `${metricAt}.id`),
        name: str(metric.name, `${metricAt}.name`),
        sort,
        unit: str(metric.unit, `${metricAt}.unit`),
        ...(kind === 'pass' ? { kind } : {})
      };
    }),
    board: {
      rank_by: str(board.rank_by, `${at}.board.rank_by`),
      pick: bool(board.pick, `${at}.board.pick`) ?? false,
      rank_all: bool(board.rank_all, `${at}.board.rank_all`)
    },
    schedule: { ...(open ? { open } : {}), ...(close ? { close } : {}), ...(lateClose ? { late_close: lateClose } : {}) }
  };
}

function table(value: unknown, at: string): Record<string, unknown> {
  if (typeof value !== 'object' || value === null || Array.isArray(value) || value instanceof Date) {
    throw new Error(`${at || '文件'} 应是一个表`);
  }
  return value as Record<string, unknown>;
}

function list(value: unknown, at: string): unknown[] {
  if (!Array.isArray(value)) throw new Error(`${at} 应写成 [[${at.replace(/\[\d+\]/g, '')}]] 表数组`);
  return value;
}

function known(value: Record<string, unknown>, at: string, keys: string[]) {
  const unknown = Object.keys(value).filter((key) => !keys.includes(key));
  if (unknown.length > 0) {
    throw new Error(`不认识的键：${unknown.map((key) => (at ? `${at}.${key}` : key)).join(', ')}`);
  }
}

function str(value: unknown, at: string): string {
  if (value === undefined) return '';
  if (typeof value !== 'string') throw new Error(`${at} 应是字符串`);
  return value;
}

function strings(value: unknown, at: string): string[] {
  if (value === undefined) return [];
  if (!Array.isArray(value) || value.some((item) => typeof item !== 'string')) {
    throw new Error(`${at} 应是字符串数组`);
  }
  return value as string[];
}

function int(value: unknown, at: string): number {
  if (value === undefined) return 0;
  // smol-toml returns integers as numbers unless they exceed 2^53.
  if (typeof value !== 'number' || !Number.isInteger(value)) throw new Error(`${at} 应是整数`);
  return value;
}

function bool(value: unknown, at: string): boolean | null {
  if (value === undefined) return null;
  if (typeof value !== 'boolean') throw new Error(`${at} 应是 true 或 false`);
  return value;
}

/** Offset date-times only: a local time would be read in the server's zone. */
function time(value: unknown, at: string): string {
  if (value === undefined) return '';
  if (!(value instanceof TomlDate) || !value.isDateTime()) {
    throw new Error(`${at} 应是时间，例如 2026-12-02T00:00:00+08:00`);
  }
  // Whole seconds read back as written, without a ".000" fraction.
  const iso = value.toISOString().replace(/\.000(?=Z|[+-])/, '');
  if (!RFC3339.test(iso)) {
    throw new Error(`${at} 需要写明时区，例如 2026-12-02T00:00:00+08:00`);
  }
  return iso;
}
