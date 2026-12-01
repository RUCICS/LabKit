package manifest

// SubmitSection describes expected submission files.
type SubmitSection struct {
	Files   []string `toml:"files" json:"files"`
	MaxSize string   `toml:"max_size" json:"max_size"`
}

// EvalSection describes evaluator runtime configuration.
type EvalSection struct {
	Image   string `toml:"image" json:"image"`
	Timeout int    `toml:"timeout" json:"timeout"`
}

// QuotaSection describes daily quota rules.
type QuotaSection struct {
	Daily int      `toml:"daily" json:"daily"`
	Free  []string `toml:"free" json:"free"`
}

// MetricSection describes one ranking metric.
type MetricSection struct {
	ID   string     `toml:"id" json:"id"`
	Name string     `toml:"name" json:"name"`
	Sort MetricSort `toml:"sort" json:"sort"`
	Unit string     `toml:"unit" json:"unit"`
	// Kind "pass" makes the metric a 0/1 pass mark: ranked by who reached
	// 1 first instead of by value. Empty is an ordinary score.
	Kind MetricKind `toml:"kind" json:"kind,omitempty"`
}

// MetricKind says how a metric's values are read.
type MetricKind string

const (
	MetricKindScore MetricKind = ""
	MetricKindPass  MetricKind = "pass"
)

// MetricSort determines whether higher or lower values rank first.
type MetricSort string

const (
	MetricSortAsc  MetricSort = "asc"
	MetricSortDesc MetricSort = "desc"
)

// BoardSection configures ranking behavior.
type BoardSection struct {
	RankBy  string `toml:"rank_by" json:"rank_by"`
	Pick    bool   `toml:"pick" json:"pick"`
	RankAll *bool  `toml:"rank_all" json:"rank_all"`
}

// IsRankAll reports whether all users should receive a rank number.
// When not explicitly set and pick is enabled, defaults to true.
func (b BoardSection) IsRankAll() bool {
	return b.RankAll == nil || *b.RankAll
}
