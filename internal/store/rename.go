package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
)

// ErrBusy refuses to rename a job a build of which, or of a child of
// which, is queued or running: the message names them.
var ErrBusy = errors.New("a build of the job is queued or running")

// Rename is a job's new name, written with the JobChanges that carry it:
// every row kept under the old name, and under the names of the repos and
// children of an owner or multibranch job, moves to the new one. Taken
// reports whether a name is a job that serves now, which refuses a move to
// it; KeepStores are the metric stores a job file names, which keep their
// names; Secrets follow the job, sealed again under their new names; Files
// moves what the data directory keeps by job name and returns how to move
// it back should the transaction not commit. Moved is every name moved,
// old to new, once written.
type Rename struct {
	Old, New   string
	Taken      func(name string) bool
	KeepStores map[string]bool
	Secrets    []MovedSecret
	Files      func(moved map[string]string) (undo func(), err error)
	At         time.Time
	Moved      map[string]string
}

// MovedSecret is a secret that follows a renamed job: From is renamed To,
// with Sealed as its value. One that is not there, or whose new name is
// already set, stays as it is.
type MovedSecret struct {
	From, To string
	Sealed   []byte
}

// RenamedTo is the job the name was renamed to, or "" when it was not.
func (s *Store) RenamedTo(ctx context.Context, name string) (string, error) {
	var to string
	err := s.db.QueryRowContext(ctx, `SELECT new FROM job_renames WHERE old = ?`, name).Scan(&to)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return to, err
}

// RenamedFrom are the names the job was renamed from, in order.
func (s *Store) RenamedFrom(ctx context.Context, name string) ([]string, error) {
	return collect(ctx, s.db, scanOne[string], `SELECT old FROM job_renames WHERE new = ? ORDER BY old`, name)
}

func renameJob(ctx context.Context, tx *sql.Tx, r *Rename) error {
	moved, err := renamedNames(ctx, tx, r.Old, r.New)
	if err != nil {
		return err
	}
	for _, check := range []func(context.Context, *sql.Tx, map[string]string, *Rename) error{refuseBusy, refuseTaken} {
		if err := check(ctx, tx, moved, r); err != nil {
			return err
		}
	}
	for _, from := range slices.Sorted(maps.Keys(moved)) {
		if err := moveRows(ctx, tx, from, moved[from], r); err != nil {
			return err
		}
	}
	for _, step := range []func(context.Context, *sql.Tx, map[string]string, *Rename) error{moveFolder, moveScopes, moveSecrets, keepRenames} {
		if err := step(ctx, tx, moved, r); err != nil {
			return err
		}
	}
	r.Moved = moved
	return nil
}

func renamedNames(ctx context.Context, tx *sql.Tx, old, name string) (map[string]string, error) {
	moved := map[string]string{old: name}
	keys, err := collect(ctx, tx, scanOne[string], `SELECT key FROM owner_repos WHERE owner = ?`, old)
	if err != nil {
		return nil, err
	}
	for _, k := range keys {
		moved[old+"."+k] = name + "." + k
	}
	kids, err := collect(ctx, tx, func(row scanner) (Child, error) {
		var c Child
		return c, row.Scan(&c.Parent, &c.Key)
	}, `SELECT parent, key FROM children`)
	if err != nil {
		return nil, err
	}
	for _, c := range kids {
		if to, ok := moved[c.Parent]; ok {
			moved[c.Job()] = to + "." + c.Key
		}
	}
	return moved, nil
}

func inList(names []string) (string, []any) {
	args := make([]any, len(names))
	for i, n := range names {
		args[i] = n
	}
	return "(" + strings.TrimSuffix(strings.Repeat("?, ", len(names)), ", ") + ")", args
}

func refuseBusy(ctx context.Context, tx *sql.Tx, moved map[string]string, _ *Rename) error {
	list, args := inList(slices.Sorted(maps.Keys(moved)))
	busy, err := collect(ctx, tx, func(row scanner) (string, error) {
		var job, status string
		var number int
		err := row.Scan(&job, &number, &status)
		return fmt.Sprintf("%s #%d is %s", job, number, status), err
	}, `SELECT job, number, status FROM builds WHERE status IN ('queued', 'running') AND job IN `+list+` ORDER BY job, number`, args...)
	if err != nil || len(busy) == 0 {
		return err
	}
	return fmt.Errorf("%w: %s; let it end or cancel it first", ErrBusy, strings.Join(busy, ", "))
}

func refuseTaken(ctx context.Context, tx *sql.Tx, moved map[string]string, r *Rename) error {
	for _, from := range slices.Sorted(maps.Keys(moved)) {
		to := moved[from]
		if r.Taken != nil && r.Taken(to) {
			return fmt.Errorf("%w: %s is a job", ErrNameTaken, to)
		}
		var what string
		err := tx.QueryRowContext(ctx, `SELECT what FROM (
			SELECT 'builds' AS what FROM builds WHERE job = ?1
			UNION ALL SELECT 'a build counter' FROM job_counters WHERE job = ?1
			UNION ALL SELECT 'versions' FROM job_versions WHERE job = ?1
			UNION ALL SELECT 'metrics' FROM metric_values WHERE store = ?1
			UNION ALL SELECT 'repos' FROM owner_repos WHERE owner = ?1
			UNION ALL SELECT 'children' FROM children WHERE parent = ?1) LIMIT 1`, to).Scan(&what)
		switch {
		case err == nil:
			return fmt.Errorf("%w: %s of a job called %s are kept; remove them first", ErrNameTaken, what, to)
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
	}
	return nil
}

var renamedColumns = []string{
	`UPDATE builds SET job = ?2 WHERE job = ?1`,
	`UPDATE builds SET parent = ?2 WHERE parent = ?1`,
	`UPDATE stages SET reused_job = ?2 WHERE reused_job = ?1`,
	`UPDATE job_activity SET job = ?2 WHERE job = ?1`,
	`UPDATE job_counters SET job = ?2 WHERE job = ?1`,
	`UPDATE job_versions SET job = ?2 WHERE job = ?1`,
	`UPDATE webhook_deliveries SET job = ?2 WHERE job = ?1`,
	`UPDATE OR REPLACE pending_afters SET job = ?2 WHERE job = ?1`,
	`UPDATE OR REPLACE pending_crons SET job = ?2 WHERE job = ?1`,
	`UPDATE pending_deliveries SET name = ?2 WHERE name = ?1 AND route = 'job'`,
	`UPDATE metric_values SET job = ?2 WHERE job = ?1`,
	`UPDATE metric_guards SET from_job = ?2 WHERE from_job = ?1`,
	`UPDATE OR REPLACE permissions SET job = ?2 WHERE job = ?1`,
	`UPDATE children SET parent = ?2 WHERE parent = ?1`,
	`UPDATE multibranch SET parent = ?2 WHERE parent = ?1`,
	`INSERT INTO job_activity (job, at, line) VALUES (?2, ?3, 'renamed from ' || ?1)`,
}

var renamedStores = []string{
	`UPDATE metric_history SET store = ?2 WHERE store = ?1`,
	`UPDATE metric_values SET store = ?2 WHERE store = ?1`,
}

func moveRows(ctx context.Context, tx *sql.Tx, from, to string, r *Rename) error {
	stmts := renamedColumns
	if !r.KeepStores[from] {
		stmts = slices.Concat(stmts, renamedStores)
	}
	for _, q := range stmts {
		if err := execNumbered(ctx, tx, q, from, to, ts(r.At)); err != nil {
			return fmt.Errorf("moving %s to %s: %w", from, to, err)
		}
	}
	return nil
}

var numberedParam = regexp.MustCompile(`\?(\d)`)

func execNumbered(ctx context.Context, tx *sql.Tx, q string, args ...any) error {
	n := 0
	for _, m := range numberedParam.FindAllStringSubmatch(q, -1) {
		n = max(n, int(m[1][0]-'0'))
	}
	_, err := tx.ExecContext(ctx, q, args[:n]...)
	return err
}

func moveFolder(ctx context.Context, tx *sql.Tx, _ map[string]string, r *Rename) error {
	_, err := tx.ExecContext(ctx, `UPDATE owner_repos SET owner = ? WHERE owner = ?`, r.New, r.Old)
	return err
}

func moveScopes(ctx context.Context, tx *sql.Tx, moved map[string]string, _ *Rename) error {
	type row struct{ name, scopes string }
	rows, err := collect(ctx, tx, func(s scanner) (row, error) {
		var x row
		return x, s.Scan(&x.name, &x.scopes)
	}, `SELECT name, scopes FROM secrets WHERE scopes LIKE '%job:%'`)
	if err != nil {
		return err
	}
	for _, x := range rows {
		lines := strings.Split(x.scopes, "\n")
		for i, l := range lines {
			if job, ok := strings.CutPrefix(l, "job:"); ok && moved[job] != "" {
				lines[i] = "job:" + moved[job]
			}
		}
		if now := strings.Join(lines, "\n"); now != x.scopes {
			if _, err := tx.ExecContext(ctx, `UPDATE secrets SET scopes = ? WHERE name = ?`, now, x.name); err != nil {
				return err
			}
		}
	}
	return nil
}

func moveSecrets(ctx context.Context, tx *sql.Tx, _ map[string]string, r *Rename) error {
	for _, m := range r.Secrets {
		if _, err := tx.ExecContext(ctx, `UPDATE secrets SET name = ?, value = ?, updated_at = ? WHERE name = ?
			AND NOT EXISTS (SELECT 1 FROM secrets WHERE name = ?)`, m.To, m.Sealed, ts(r.At), m.From, m.To); err != nil {
			return err
		}
	}
	return nil
}

func keepRenames(ctx context.Context, tx *sql.Tx, moved map[string]string, r *Rename) error {
	for _, from := range slices.Sorted(maps.Keys(moved)) {
		to := moved[from]
		for _, q := range []string{
			`DELETE FROM job_renames WHERE old = ?2`,
			`UPDATE job_renames SET new = ?2 WHERE new = ?1`,
			`INSERT INTO job_renames (old, new, at) VALUES (?1, ?2, ?3) ON CONFLICT (old) DO UPDATE SET new = excluded.new, at = excluded.at`,
		} {
			if err := execNumbered(ctx, tx, q, from, to, ts(r.At)); err != nil {
				return err
			}
		}
	}
	return nil
}
