package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Runner is a standing runner: registered by an admin with its labels and a
// token, run by whoever runs its machine. Only the token's hash is kept.
// ID is its own for good; Name is what people call it, and may change.
type Runner struct {
	ID                int64
	Name              string
	Labels            []string
	Executors         int
	Weight            int
	Enabled           bool
	TokenHash         string
	CreatedAt         time.Time
	LastSeenAt        *time.Time
	OS, Arch, Version string
}

const runnerCols = `id, name, labels, executors, weight, enabled, token_hash, created_at, last_seen_at, os, arch, version`

// PutRunner adds the runner, or replaces the one of that name and keeps
// when it was added and what was seen of it.
func (s *Store) PutRunner(ctx context.Context, a Runner) error {
	labels, err := labelsJSON(a.Labels)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO runners (name, labels, executors, weight, enabled, token_hash, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(name) DO UPDATE SET labels = excluded.labels, executors = excluded.executors, weight = excluded.weight, enabled = excluded.enabled,
		token_hash = excluded.token_hash`,
		a.Name, labels, a.Executors, a.Weight, a.Enabled, a.TokenHash, ts(time.Now()))
	return err
}

// AddRunner adds a runner, or is ErrNameTaken when one has that name.
func (s *Store) AddRunner(ctx context.Context, a Runner) error {
	labels, err := labelsJSON(a.Labels)
	if err != nil {
		return err
	}
	return added(s.db.ExecContext(ctx, `INSERT INTO runners (name, labels, executors, weight, enabled, token_hash, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(name) DO NOTHING`, a.Name, labels, a.Executors, a.Weight, a.Enabled, a.TokenHash, ts(time.Now())))
}

func added(res sql.Result, err error) error {
	if errors.Is(requireChange(res, err), ErrNotFound) {
		return ErrNameTaken
	}
	return err
}

// UpdateRunner gives the runner whose id is a's the name, labels,
// executors, weight and enabled of a, and leaves its token alone. A name
// another runner has is ErrNameTaken, and a runner that is gone ErrNotFound.
func (s *Store) UpdateRunner(ctx context.Context, a Runner) error {
	labels, err := labelsJSON(a.Labels)
	if err != nil {
		return err
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM runners WHERE name = ? AND id <> ?`, a.Name, a.ID).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrNameTaken
		}
		return requireChange(tx.ExecContext(ctx, `UPDATE runners SET name = ?, labels = ?, executors = ?, weight = ?, enabled = ? WHERE id = ?`,
			a.Name, labels, a.Executors, a.Weight, a.Enabled, a.ID))
	})
}

// SetRunnerToken gives the runner called name another token, by its hash.
func (s *Store) SetRunnerToken(ctx context.Context, name, hash string) error {
	return requireChange(s.db.ExecContext(ctx, `UPDATE runners SET token_hash = ? WHERE name = ?`, hash, name))
}

// Runner by name.
func (s *Store) Runner(ctx context.Context, name string) (*Runner, error) {
	a, err := scanRunner(s.db.QueryRowContext(ctx, `SELECT `+runnerCols+` FROM runners WHERE name = ?`, name))
	return a, notFound(err)
}

// RunnerByTokenHash is the runner whose token hashes to hash.
func (s *Store) RunnerByTokenHash(ctx context.Context, hash string) (*Runner, error) {
	a, err := scanRunner(s.db.QueryRowContext(ctx, `SELECT `+runnerCols+` FROM runners WHERE token_hash = ?`, hash))
	return a, notFound(err)
}

// Runners by name.
func (s *Store) Runners(ctx context.Context) ([]*Runner, error) {
	return collect(ctx, s.db, scanRunner, `SELECT `+runnerCols+` FROM runners ORDER BY name`)
}

// DeleteRunner removes one.
func (s *Store) DeleteRunner(ctx context.Context, name string) error {
	return requireChange(s.db.ExecContext(ctx, `DELETE FROM runners WHERE name = ?`, name))
}

// ErrNameTaken is a name another one already has.
var ErrNameTaken = errors.New("the name is taken")

// SetRunnerSeenID is SetRunnerSeen of the runner whose id is id, whatever
// it is called now.
func (s *Store) SetRunnerSeenID(ctx context.Context, id int64, at time.Time, os, arch, version string) error {
	return requireChange(s.db.ExecContext(ctx, `UPDATE runners SET last_seen_at = ?, os = ?, arch = ?, version = ? WHERE id = ?`,
		ts(at), os, arch, version, id))
}

// SetRunnerSeen records that the runner connected at at, and what it said
// of itself.
func (s *Store) SetRunnerSeen(ctx context.Context, name string, at time.Time, os, arch, version string) error {
	return requireChange(s.db.ExecContext(ctx, `UPDATE runners SET last_seen_at = ?, os = ?, arch = ?, version = ? WHERE name = ?`,
		ts(at), os, arch, version, name))
}

func scanRunner(row scanner) (*Runner, error) {
	var a Runner
	var labels, created string
	var seen sql.NullString
	if err := row.Scan(&a.ID, &a.Name, &labels, &a.Executors, &a.Weight, &a.Enabled, &a.TokenHash, &created, &seen, &a.OS, &a.Arch, &a.Version); err != nil {
		return nil, err
	}
	var err error
	if a.Labels, err = parseLabels(labels); err != nil {
		return nil, err
	}
	if a.CreatedAt, err = parseSetTS(created); err != nil {
		return nil, err
	}
	a.LastSeenAt, err = parseTS(seen)
	return &a, err
}

// BuiltInExecutors is the built-in runner's limit as an admin last set it;
// ok is false while none has, and the server's --executors applies. It is
// a table of its own, not a row of runners, so no runner's name is taken
// and no token is asked of it.
func (s *Store) BuiltInExecutors(ctx context.Context) (n int, ok bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT executors FROM builtin_runner WHERE id = 1`).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return n, err == nil, err
}

// SetBuiltInExecutors keeps the built-in runner's limit.
func (s *Store) SetBuiltInExecutors(ctx context.Context, n int) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO builtin_runner (id, executors) VALUES (1, ?)
		ON CONFLICT(id) DO UPDATE SET executors = excluded.executors`, n)
	return err
}
