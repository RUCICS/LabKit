/**
 * Where a pending submission stands, as the API reports it, and the wording
 * the pages use for it. Estimates are absent, not zero, when the platform
 * has too little history to make them.
 */

export type ProgressStep = {
  id: string;
  title: string;
  total?: number;
  done?: number;
  note?: string;
  state: 'pending' | 'running' | 'done';
};

export type SubmissionProgress = {
  state: 'queued' | 'running';
  attempt: number;
  max_attempts: number;
  ahead?: number;
  wait_seconds?: number;
  elapsed_seconds?: number;
  typical_seconds?: number;
  steps?: ProgressStep[];
  exclusive?: '' | 'waiting' | 'held';
  exclusive_ahead?: number;
};

export type QueueSummary = {
  queued: number;
  running: number;
  wait_seconds?: number;
};

/** A rough duration: seconds below a minute, whole minutes (rounded up) above. */
export function formatEstimate(seconds: number): string {
  if (seconds < 60) return `${Math.max(1, Math.round(seconds))} 秒`;
  return `${Math.ceil(seconds / 60)} 分钟`;
}

/** An exact elapsed time: "14 秒", "1 分 20 秒". */
export function formatElapsed(seconds: number): string {
  const whole = Math.max(0, Math.floor(seconds));
  if (whole < 60) return `${whole} 秒`;
  const rest = whole % 60;
  return rest === 0 ? `${whole / 60} 分` : `${Math.floor(whole / 60)} 分 ${rest} 秒`;
}

/**
 * The card's first line. The status badge beside it already says queued or
 * running, so the line adds only what the badge does not: a re-evaluation,
 * and how long a running one has taken.
 */
export function progressHeadline(p: SubmissionProgress): string {
  const parts: string[] = [];
  if (p.attempt > 1) parts.push(`重新评测（第 ${p.attempt} 次）`);
  if (p.state === 'running' && p.elapsed_seconds !== undefined) {
    let elapsed = `已用时 ${formatElapsed(p.elapsed_seconds)}`;
    if (p.typical_seconds !== undefined) elapsed += `，通常需要约 ${formatEstimate(p.typical_seconds)}`;
    parts.push(elapsed);
  }
  return parts.join(' · ');
}

export function retryNote(p: SubmissionProgress): string {
  return p.attempt > 1 ? '上次评测因系统故障中断，已自动重新评测，不计入提交次数。' : '';
}

export function queueLine(p: SubmissionProgress): string {
  if (p.state !== 'queued' || p.ahead === undefined) return '';
  if (p.ahead === 0) return '即将开始';
  let line = `前方 ${p.ahead} 个提交`;
  if (p.wait_seconds !== undefined) line += `，预计 ${formatEstimate(p.wait_seconds)}后开始`;
  return line;
}

export function stepLabel(step: ProgressStep, p: SubmissionProgress): string {
  let label = step.title;
  if (step.state === 'running' && p.exclusive === 'waiting') {
    return p.exclusive_ahead ? `${label}：排队中，前方 ${p.exclusive_ahead} 个` : `${label}：排队中`;
  }
  if (step.total) label += ` ${step.done ?? 0}/${step.total}`;
  if (step.state === 'running' && step.note) label += ` · ${step.note}`;
  return label;
}

/**
 * How far along the evaluation is, from 0 to 1, or null when nothing
 * supports a figure. Steps count equally; a counted step fills in as it
 * goes. Without steps, the elapsed share of the typical duration stands in,
 * held short of full since the evaluation has not finished.
 */
export function progressFraction(p: SubmissionProgress): number | null {
  if (p.state !== 'running') return null;
  if (p.steps?.length) {
    const share = p.steps.map((step) => {
      if (step.state === 'done') return 1;
      if (step.state === 'running' && step.total) return (step.done ?? 0) / step.total;
      return 0;
    });
    return share.reduce((sum, value) => sum + value, 0) / share.length;
  }
  if (p.elapsed_seconds !== undefined && p.typical_seconds) {
    return Math.min(p.elapsed_seconds / p.typical_seconds, 0.95);
  }
  return null;
}

/** The queue banner shown before submitting, or '' when nothing waits. */
export function queueBanner(q: QueueSummary): string {
  if (q.queued === 0) return '';
  let line = `评测队列：${q.queued + q.running} 个提交`;
  if (q.wait_seconds !== undefined) line += `，预计等待 ${formatEstimate(q.wait_seconds)}`;
  return line;
}
