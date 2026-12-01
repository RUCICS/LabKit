package labs

import (
	"context"

	dbpkg "labkit.local/packages/go/db"

	"github.com/jackc/pgx/v5/pgxpool"
)

type repo struct {
	*dbpkg.Store
	pool *pgxpool.Pool
}

// NewRepository returns the Postgres-backed repository.
func NewRepository(pool *pgxpool.Pool) Repository {
	return &repo{Store: dbpkg.New(pool), pool: pool}
}

func (r *repo) WithTx(ctx context.Context, fn func(TxRepository) error) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	return dbpkg.WithTx(ctx, tx, func(store *dbpkg.Store) error {
		return fn(store)
	})
}
