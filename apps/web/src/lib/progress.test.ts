import { describe, expect, it } from 'vitest';
import {
  formatElapsed,
  formatEstimate,
  progressFraction,
  progressHeadline,
  queueBanner,
  queueLine,
  retryNote,
  stepLabel,
  type SubmissionProgress
} from './progress';

const steps: SubmissionProgress['steps'] = [
  { id: 'build', title: '编译', state: 'done' },
  { id: 'check', title: '正确性检查', total: 12, done: 12, state: 'done' },
  { id: 'timing', title: '性能测试', total: 15, done: 7, note: '倾斜', state: 'running' }
];

describe('submission progress wording', () => {
  it('formats estimates roughly and elapsed time exactly', () => {
    expect(formatEstimate(40)).toBe('40 秒');
    expect(formatEstimate(0.2)).toBe('1 秒');
    expect(formatEstimate(61)).toBe('2 分钟');
    expect(formatEstimate(180)).toBe('3 分钟');
    expect(formatElapsed(14.7)).toBe('14 秒');
    expect(formatElapsed(80)).toBe('1 分 20 秒');
    expect(formatElapsed(120)).toBe('2 分');
  });

  it('describes a queued submission and how far back it is', () => {
    const p: SubmissionProgress = { state: 'queued', attempt: 1, max_attempts: 3, ahead: 7, wait_seconds: 170 };
    expect(progressHeadline(p)).toBe('');
    expect(queueLine(p)).toBe('前方 7 个提交，预计 3 分钟后开始');
    expect(queueLine({ ...p, wait_seconds: undefined })).toBe('前方 7 个提交');
    expect(queueLine({ ...p, ahead: 0, wait_seconds: 0 })).toBe('即将开始');
    expect(retryNote(p)).toBe('');
    expect(progressFraction(p)).toBeNull();
  });

  it('says when a submission is being evaluated again after a system error', () => {
    const p: SubmissionProgress = { state: 'queued', attempt: 2, max_attempts: 3, ahead: 0 };
    expect(progressHeadline(p)).toBe('重新评测（第 2 次）');
    expect(retryNote(p)).toBe('上次评测因系统故障中断，已自动重新评测，不计入提交次数。');
    expect(progressHeadline({ ...p, state: 'running', elapsed_seconds: 5 })).toBe('重新评测（第 2 次） · 已用时 5 秒');
  });

  it('describes a running evaluation and its steps', () => {
    const p: SubmissionProgress = { state: 'running', attempt: 1, max_attempts: 3, elapsed_seconds: 14, typical_seconds: 28, steps };
    expect(progressHeadline(p)).toBe('已用时 14 秒，通常需要约 28 秒');
    expect(progressHeadline({ ...p, typical_seconds: undefined })).toBe('已用时 14 秒');
    expect(steps!.map((step) => stepLabel(step, p))).toEqual(['编译', '正确性检查 12/12', '性能测试 7/15 · 倾斜']);
    expect(stepLabel(steps![2], { ...p, exclusive: 'waiting', exclusive_ahead: 0 })).toBe('性能测试：排队中');
    expect(stepLabel(steps![2], { ...p, exclusive: 'waiting', exclusive_ahead: 1 })).toBe('性能测试：排队中，前方 1 个');
    // Two steps done and the third 7/15 of the way: (1 + 1 + 7/15) / 3.
    expect(progressFraction(p)).toBeCloseTo((2 + 7 / 15) / 3);
  });

  it('falls back to the typical duration for the bar, and to nothing', () => {
    const p: SubmissionProgress = { state: 'running', attempt: 1, max_attempts: 3, elapsed_seconds: 14, typical_seconds: 28 };
    expect(progressFraction(p)).toBeCloseTo(0.5);
    expect(progressFraction({ ...p, elapsed_seconds: 60 })).toBe(0.95);
    expect(progressFraction({ ...p, typical_seconds: undefined })).toBeNull();
  });

  it('shows the queue banner only while submissions wait', () => {
    expect(queueBanner({ queued: 0, running: 1, wait_seconds: 0 })).toBe('');
    expect(queueBanner({ queued: 11, running: 1, wait_seconds: 340 })).toBe('评测队列：12 个提交，预计等待 6 分钟');
    expect(queueBanner({ queued: 2, running: 1 })).toBe('评测队列：3 个提交');
  });
});
