package runner

import (
	"context"
	"strings"
	"testing"
)

func TestLateSubmissionsMigrationKeepsExistingWorkOnTime(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	env := openTestEnv(t)
	r := migrateToVersion(t, ctx, env, 14)
	seedVersion14(t, ctx, env)
	migrateOnce(t, r, 16)
	if _, err := env.pool.Exec(ctx, `UPDATE submissions SET created_at = '2026-12-01T00:00:00Z'`); err != nil {
		t.Fatalf("backdate submission error = %v", err)
	}
	if err := r.Up(ctx); err != nil {
		t.Fatalf("Up() error = %v", err)
	}

	var onTime bool
	if err := env.pool.QueryRow(ctx, `
		SELECT NOT s.late AND NOT lb.late AND s.submitted_at = s.created_at
		FROM submissions s JOIN leaderboard lb ON lb.submission_id = s.id`).Scan(&onTime); err != nil {
		t.Fatalf("read migrated submission error = %v", err)
	}
	if !onTime {
		t.Fatal("existing submission is not on time with its original submission time")
	}

	// An older release rejects manifest keys it does not know.
	if _, err := env.pool.Exec(ctx, `
		UPDATE labs SET manifest = jsonb_set(manifest, '{schedule,late_close}', '"2027-01-01T00:00:00Z"')`); err != nil {
		t.Fatalf("set late_close error = %v", err)
	}
	migrateOnce(t, r, 16)
	var remaining int
	if err := env.pool.QueryRow(ctx, `SELECT count(*) FROM labs WHERE manifest->'schedule' ? 'late_close'`).Scan(&remaining); err != nil {
		t.Fatalf("read rolled back labs error = %v", err)
	}
	if remaining != 0 {
		t.Fatalf("labs with late_close after rollback = %d, want 0", remaining)
	}
}

func TestLateSubmissionsMigrationDownRefusesLateWork(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	env := openTestEnv(t)
	r := migrateToVersion(t, ctx, env, 14)
	seedVersion14(t, ctx, env)
	if err := r.Up(ctx); err != nil {
		t.Fatalf("Up() error = %v", err)
	}
	if _, err := env.pool.Exec(ctx, `UPDATE submissions SET late = TRUE`); err != nil {
		t.Fatalf("mark submission late error = %v", err)
	}

	m, err := r.newMigrator()
	if err != nil {
		t.Fatalf("newMigrator() error = %v", err)
	}
	err = m.Migrate(16)
	closeMigrator(m)
	if err == nil || !strings.Contains(err.Error(), "cannot roll back: late submissions exist") {
		t.Fatalf("Migrate(16) error = %v, want refusal for late submissions", err)
	}
}
