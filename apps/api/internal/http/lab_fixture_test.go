package httpapi

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"labkit.local/packages/go/db/sqlc"
	"labkit.local/packages/go/manifest"

	"github.com/jackc/pgx/v5/pgtype"
)

// The fixture lab "perflab" holds problems "p1" and "p2", so a handler that
// confuses the lab id with the problem id fails visibly.
const (
	perflabID = "perflab"

	// openSchedule keeps the lab visible and open for any realistic clock.
	openSchedule = `
[schedule]
visible = 2000-01-01T00:00:00Z
open    = 2000-01-02T00:00:00Z
close   = 2099-12-31T00:00:00Z
`
	// hiddenSchedule keeps the lab invisible to students for any realistic clock.
	hiddenSchedule = `
[schedule]
visible = 2099-01-01T00:00:00Z
open    = 2099-01-02T00:00:00Z
close   = 2099-12-31T00:00:00Z
`
)

const perflabHeaderTOML = `
[lab]
id = "perflab"
name = "Perf Lab"
description = "## 简介"
`

const perflabP1TOML = `
[[problem]]
id = "p1"
name = "Edge Detection"

[problem.submit]
files = ["kernel.c"]
max_size = "256KB"

[problem.eval]
image = "labkit-perf-p1:2026"
timeout = 120

[problem.quota]
daily = 3
free = ["build_failed"]

[[problem.metric]]
id = "throughput"
name = "Throughput"
sort = "desc"

[[problem.metric]]
id = "latency"
name = "Latency"
sort = "asc"

[problem.board]
rank_by = "throughput"
pick = %t
`

const perflabP2TOML = `
[[problem]]
id = "p2"
name = "Range Query"

[problem.submit]
files = ["query.c"]

[problem.eval]
image = "labkit-perf-p2:2026"

[problem.quota]
daily = 5

[[problem.metric]]
id = "speedup"
sort = "desc"
`

// perflabTOML returns the fixture manifest with both problems. pick controls
// whether p1 lets students choose a track.
func perflabTOML(pick bool, schedule string) string {
	return perflabHeaderTOML + schedule + fmt.Sprintf(perflabP1TOML, pick) + perflabP2TOML
}

// perflabOnlyP1TOML is the fixture manifest without p2.
func perflabOnlyP1TOML(schedule string) string {
	return perflabHeaderTOML + schedule + fmt.Sprintf(perflabP1TOML, false)
}

// perflabNonStructuralTOML changes only fields an update may change: names,
// evaluator, quota and the track switch.
func perflabNonStructuralTOML(schedule string) string {
	return strings.NewReplacer(
		`name = "Perf Lab"`, `name = "Perf Lab Renamed"`,
		`image = "labkit-perf-p1:2026"`, `image = "labkit-perf-p1:2027"`,
		`timeout = 120`, `timeout = 240`,
		`daily = 3`, `daily = 10`,
		`name = "Throughput"`, `name = "Throughput v2"`,
	).Replace(perflabTOML(true, schedule))
}

// perflabStructuralTOML changes p1's size limit, which stored submissions
// depend on.
func perflabStructuralTOML(schedule string) string {
	return strings.Replace(perflabTOML(false, schedule), `max_size = "256KB"`, `max_size = "512KB"`, 1)
}

// storedLab parses a manifest and returns the rows the labs service would
// have stored for it.
func storedLab(t *testing.T, doc string) (sqlc.Labs, []sqlc.Problems) {
	t.Helper()
	parsed, err := manifest.ParseLab([]byte(doc))
	if err != nil {
		t.Fatalf("ParseLab() error = %v", err)
	}
	header, err := json.Marshal(parsed.Header())
	if err != nil {
		t.Fatalf("marshal header: %v", err)
	}
	updatedAt := pgtype.Timestamptz{Time: time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC), Valid: true}
	lab := sqlc.Labs{ID: parsed.Lab.ID, Name: parsed.Lab.Name, Manifest: header, ManifestUpdatedAt: updatedAt}
	problems := make([]sqlc.Problems, len(parsed.Problems))
	for i := range parsed.Problems {
		raw, err := json.Marshal(parsed.Problems[i])
		if err != nil {
			t.Fatalf("marshal problem %q: %v", parsed.Problems[i].ID, err)
		}
		problems[i] = sqlc.Problems{
			LabID:             parsed.Lab.ID,
			ID:                parsed.Problems[i].ID,
			Name:              parsed.Problems[i].Name,
			Manifest:          raw,
			Position:          int32(i),
			ManifestUpdatedAt: updatedAt,
		}
	}
	return lab, problems
}
