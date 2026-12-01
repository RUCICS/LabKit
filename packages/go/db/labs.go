package db

import (
	"context"
	"fmt"

	"labkit.local/packages/go/db/sqlc"
	"labkit.local/packages/go/manifest"
)

// LabReader is the query surface needed to rebuild a lab manifest.
type LabReader interface {
	GetLab(context.Context, string) (sqlc.Labs, error)
	ListProblemsByLab(context.Context, string) ([]sqlc.Problems, error)
}

// LoadLab reads a lab and its problems and rebuilds the validated manifest.
// A missing lab returns the error from GetLab unchanged (pgx.ErrNoRows).
func LoadLab(ctx context.Context, r LabReader, labID string) (sqlc.Labs, *manifest.LabManifest, error) {
	row, err := r.GetLab(ctx, labID)
	if err != nil {
		return sqlc.Labs{}, nil, err
	}
	problems, err := r.ListProblemsByLab(ctx, labID)
	if err != nil {
		return sqlc.Labs{}, nil, err
	}
	m, err := AssembleLab(row, problems)
	if err != nil {
		return sqlc.Labs{}, nil, err
	}
	return row, m, nil
}

// AssembleLab rebuilds a lab manifest from stored rows. problems must be the
// lab's problems in position order.
func AssembleLab(row sqlc.Labs, problems []sqlc.Problems) (*manifest.LabManifest, error) {
	header, err := manifest.DecodeHeader(row.Manifest)
	if err != nil {
		return nil, fmt.Errorf("lab %q: %w", row.ID, err)
	}
	decoded := make([]manifest.Problem, len(problems))
	for i, p := range problems {
		if p.LabID != row.ID {
			return nil, fmt.Errorf("lab %q: problem %q belongs to lab %q", row.ID, p.ID, p.LabID)
		}
		decoded[i], err = manifest.DecodeProblem(p.Manifest)
		if err != nil {
			return nil, fmt.Errorf("lab %q problem %q: %w", row.ID, p.ID, err)
		}
	}
	m, err := manifest.AssembleLab(header, decoded)
	if err != nil {
		return nil, fmt.Errorf("stored lab %q: %w", row.ID, err)
	}
	return m, nil
}
