import type { LeaderboardMetricSort, QuotaSummary } from '../components/board/types';

/** Where a lab or problem stands in its schedule; the API computes it. */
export type LabPhase = 'upcoming' | 'open' | 'late' | 'closed';

export interface LabMetric {
  id: string;
  name: string;
  sort: LeaderboardMetricSort;
  unit: string;
  /** "pass": a 0/1 mark, ranked by who passed first. */
  kind?: 'pass';
}

/** A problem as `GET /api/labs[/{lab}]` returns it (evaluator image removed). */
export interface Problem {
  id: string;
  name: string;
  description: string;
  /** Files students can download for this problem. */
  materials: string[];
  submit: { files: string[]; max_size: string };
  eval: { timeout: number };
  quota: { daily: number; free: string[] };
  metrics: LabMetric[];
  board: { rank_by: string; pick: boolean; rank_all: boolean | null };
  /** The effective window: the problem's overrides on top of the lab schedule. */
  schedule: {
    open: string;
    close: string;
    /** Until when late submissions are accepted; missing when they are not. */
    late_close?: string;
  };
  /** Only what the problem sets itself; a missing key inherits the lab. */
  schedule_override: { open?: string; close?: string; late_close?: string };
  phase: LabPhase;
}

/** The viewer's standing on one problem's default board. */
export interface Standing {
  problem_id: string;
  /** Omitted while the viewer has no rank on the default board. */
  rank?: number;
  ranked: number;
  score?: { metric_id: string; value: number };
  /** The viewer's best late result, which holds no place on the board. */
  late_score?: { metric_id: string; value: number };
  quota?: QuotaSummary;
}

export interface Lab {
  id: string;
  name: string;
  description: string;
  /** Files students can download for the whole lab. */
  materials: string[];
  schedule: { visible: string; open: string; close: string; late_close?: string };
  phase: LabPhase;
  visible: boolean;
  problems: Problem[];
  manifest_updated_at: string;
  /** Present on `GET /api/labs/{lab}` when the request carries a browser session. */
  viewer?: { problems: Standing[] };
}

export interface TimeWindow {
  open: number;
  close: number;
  /** End of the late window after `close`, or null when there is none. */
  lateClose: number | null;
}

export function problemWindow(problem: Problem): TimeWindow {
  const { open, close, late_close: lateClose } = problem.schedule;
  return { open: Date.parse(open), close: Date.parse(close), lateClose: lateClose ? Date.parse(lateClose) : null };
}

/** The end of a window in phase "late", which the API always sends with it. */
export function lateEnd(window: TimeWindow) {
  if (window.lateClose === null) throw new Error('phase is late but the schedule has no late_close');
  return window.lateClose;
}

/** Late submissions are accepted too; they are only recorded differently. */
export function acceptsSubmissions(problem: Problem) {
  return problem.phase === 'open' || problem.phase === 'late';
}

/**
 * The span a lab actually runs: from the earliest problem opening to the
 * latest problem closing. Problem overrides can reach past the lab default.
 * `lateClose` is when the last late window ends.
 */
export function labSpan(lab: Lab): TimeWindow {
  const windows = lab.problems.map(problemWindow);
  const lateCloses = windows.map((window) => window.lateClose).filter((value) => value !== null);
  return {
    open: Math.min(...windows.map((window) => window.open)),
    close: Math.max(...windows.map((window) => window.close)),
    lateClose: lateCloses.length ? Math.max(...lateCloses) : null
  };
}

/** The metric the board ranks a problem by. */
export function rankingMetric(problem: Problem) {
  return problem.metrics.find((metric) => metric.id === problem.board.rank_by) ?? null;
}

export function materialURL(labId: string, name: string) {
  return `/api/labs/${encodeURIComponent(labId)}/materials/${encodeURIComponent(name)}`;
}

export function labPath(labId: string) {
  return `/labs/${encodeURIComponent(labId)}`;
}

export function problemPath(labId: string, problemId: string) {
  return `${labPath(labId)}/${encodeURIComponent(problemId)}`;
}

/** Base of the per-problem student API. */
export function problemAPI(labId: string, problemId: string) {
  return `/api/labs/${encodeURIComponent(labId)}/problems/${encodeURIComponent(problemId)}`;
}

/** The metric a problem ranks by, which history and standings summarise. */
export function rankMetric(problem: Problem): LabMetric | null {
  return problem.metrics.find((metric) => metric.id === problem.board.rank_by) ?? problem.metrics[0] ?? null;
}

export function labPhaseLabel(phase: LabPhase) {
  switch (phase) {
    case 'upcoming':
      return '未开始';
    case 'late':
      return '补交中';
    case 'closed':
      return '已结束';
    default:
      return '进行中';
  }
}

export function labPhaseTone(phase: LabPhase) {
  switch (phase) {
    case 'open':
      return 'success';
    case 'late':
      return 'warning';
    case 'upcoming':
      return 'accent';
    default:
      return 'muted';
  }
}

const DAY_MS = 24 * 60 * 60 * 1000;

/** One line describing where a window stands, e.g. "12月14日 23:59 截止 · 剩 13 天". */
export function describeSchedule(phase: LabPhase, window: TimeWindow, now = Date.now()) {
  if (phase === 'upcoming') {
    return `${formatDate(window.open)} 开放`;
  }
  if (phase === 'late') {
    const end = lateEnd(window);
    return `${formatDate(window.close)} 已截止 · 补交至 ${formatDateTime(end)} · ${formatRemaining(end - now)}`;
  }
  if (phase === 'closed') {
    return `${formatDate(window.close)} 已截止`;
  }
  return `${formatDateTime(window.close)} 截止 · ${formatRemaining(window.close - now)}`;
}

export function formatRemaining(ms: number) {
  if (ms <= 0) return '已截止';
  const days = Math.floor(ms / DAY_MS);
  if (days >= 1) return `剩 ${days} 天`;
  const hours = Math.floor(ms / (60 * 60 * 1000));
  if (hours >= 1) return `剩 ${hours} 小时`;
  return `剩 ${Math.max(1, Math.floor(ms / 60000))} 分钟`;
}

function pad(value: number) {
  return String(value).padStart(2, '0');
}

/** "12月14日" */
export function formatDate(ms: number) {
  if (Number.isNaN(ms)) return '—';
  const date = new Date(ms);
  return `${date.getMonth() + 1}月${date.getDate()}日`;
}

/** "12月14日 23:59" */
export function formatDateTime(ms: number) {
  if (Number.isNaN(ms)) return '—';
  const date = new Date(ms);
  return `${formatDate(ms)} ${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

/** Compact timestamp for tables: "今天 14:02", "昨天 09:10", "11-26 23:25", "2025-11-26". */
export function formatShortTime(value: string | number | undefined, now = Date.now()) {
  const ms = typeof value === 'number' ? value : Date.parse(value ?? '');
  if (Number.isNaN(ms)) return '—';
  const date = new Date(ms);
  const today = new Date(now);
  const clock = `${pad(date.getHours())}:${pad(date.getMinutes())}`;
  const startOfToday = new Date(today.getFullYear(), today.getMonth(), today.getDate()).getTime();
  if (ms >= startOfToday && ms < startOfToday + DAY_MS) return `今天 ${clock}`;
  if (ms >= startOfToday - DAY_MS && ms < startOfToday) return `昨天 ${clock}`;
  if (date.getFullYear() !== today.getFullYear()) {
    return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
  }
  return `${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${clock}`;
}

export function formatScore(value: number | undefined, decimals = 2) {
  if (typeof value !== 'number') return '—';
  return new Intl.NumberFormat('en-US', { minimumFractionDigits: decimals, maximumFractionDigits: decimals }).format(value);
}

/**
 * Decimals for one metric, decided over all of its values so a column lines
 * up: integer metrics (miss counts, ...) get none, everything else two.
 */
export function metricDecimals(values: Array<number | undefined>) {
  const present = values.filter((value): value is number => typeof value === 'number');
  return present.length > 0 && present.every(Number.isInteger) ? 0 : 2;
}

export function formatQuotaSummary(quota?: QuotaSummary | null) {
  if (!quota) {
    return '';
  }
  return `今日剩余 ${quota.left} / ${quota.daily} 次`;
}
