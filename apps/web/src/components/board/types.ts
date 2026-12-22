export type LeaderboardMetricSort = 'asc' | 'desc';

export interface QuotaSummary {
  daily: number;
  used: number;
  left: number;
  reset_hint: string;
  bonus?: BonusSummary | null;
}

export interface BonusSummary {
  remaining: number;
}

export interface LeaderboardMetric {
  id: string;
  name: string;
  sort: LeaderboardMetricSort;
  /** "pass": a 0/1 mark; the board orders those who passed by when. */
  kind?: 'pass';
  selected?: boolean;
}

export interface LeaderboardScore {
  metric_id: string;
  value: number;
}

export interface LeaderboardRow {
  rank: number;
  nickname: string;
  track?: string;
  current_user?: boolean;
  scores: LeaderboardScore[];
  updated_at: string;
}

export interface LeaderboardBoard {
  lab_id: string;
  problem_id: string;
  selected_metric: string;
  rank_all: boolean;
  metrics: LeaderboardMetric[];
  rows: LeaderboardRow[];
  quota?: QuotaSummary;
  /** The viewer's best late result; it holds no place among `rows`. */
  late_scores?: LeaderboardScore[];
}
