import type { LabManifest, LeaderboardMetricSort, QuotaSummary } from '../components/board/types';

export type LabPhase = 'upcoming' | 'open' | 'closed';

export interface LabMetric {
  id: string;
  name: string;
  sort: LeaderboardMetricSort;
  unit: string;
}

export interface LabSchedule {
  open: number;
  close: number;
}

/**
 * The API serialises the manifest with Go field names (`Metrics[].ID`,
 * `Schedule.Close`, ...). Every view reads the manifest through these
 * accessors so that casing is handled in exactly one place.
 */
export function getLabMetrics(manifest: LabManifest | undefined): LabMetric[] {
  return (manifest?.Metrics ?? []).map((metric) => ({
    id: metric.ID,
    name: metric.Name,
    sort: metric.Sort,
    unit: metric.Unit ?? ''
  }));
}

export function getLabSubmit(manifest: LabManifest | undefined) {
  return {
    files: manifest?.Submit?.Files ?? [],
    maxSize: manifest?.Submit?.MaxSize ?? ''
  };
}

export function getLabDailyQuota(manifest: LabManifest | undefined) {
  return manifest?.Quota?.Daily ?? 0;
}

export function getLabSchedule(manifest: LabManifest | undefined): LabSchedule {
  return {
    open: Date.parse(manifest?.Schedule?.Open ?? ''),
    close: Date.parse(manifest?.Schedule?.Close ?? '')
  };
}

export function getLabPhase(schedule: LabSchedule, now = Date.now()): LabPhase {
  if (!Number.isNaN(schedule.open) && now < schedule.open) {
    return 'upcoming';
  }
  if (!Number.isNaN(schedule.close) && now > schedule.close) {
    return 'closed';
  }
  return 'open';
}

export function labPhaseLabel(phase: LabPhase) {
  switch (phase) {
    case 'upcoming':
      return '未开始';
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
    case 'upcoming':
      return 'accent';
    default:
      return 'muted';
  }
}

const DAY_MS = 24 * 60 * 60 * 1000;

/** One line describing where a lab is in its schedule, e.g. "12月14日 23:59 截止 · 剩 13 天". */
export function describeSchedule(schedule: LabSchedule, now = Date.now()) {
  const phase = getLabPhase(schedule, now);
  if (phase === 'upcoming') {
    return `${formatDate(schedule.open)} 开放`;
  }
  if (phase === 'closed') {
    return `${formatDate(schedule.close)} 已截止`;
  }
  if (Number.isNaN(schedule.close)) {
    return '';
  }
  return `${formatDateTime(schedule.close)} 截止 · ${formatRemaining(schedule.close - now)}`;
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
