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
  selected_metric: string;
  rank_all: boolean;
  metrics: LeaderboardMetric[];
  rows: LeaderboardRow[];
  quota?: QuotaSummary;
}

/** Manifest projection as the API serialises it (Go field names, no JSON tags). */
export interface LabManifest {
  Lab?: { ID?: string; Name?: string; Tags?: Record<string, string> | null };
  Submit?: { Files?: string[] | null; MaxSize?: string };
  Quota?: { Daily?: number };
  Metrics?: Array<{ ID: string; Name: string; Sort: LeaderboardMetricSort; Unit?: string }> | null;
  Board?: { RankBy?: string; Pick?: boolean };
  Schedule?: { Visible?: string; Open?: string; Close?: string };
}

export interface LeaderboardLabDetail {
  id: string;
  name: string;
  manifest?: LabManifest;
}

export type PublicLab = LeaderboardLabDetail;
