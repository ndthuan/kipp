package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

var migrations = []string{`
CREATE TABLE users (
  id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE, hash TEXT NOT NULL,
  admin INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL, last_login_at TEXT,
  device_epoch INTEGER NOT NULL DEFAULT 0);
CREATE TABLE permissions (
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  job TEXT NOT NULL, perm TEXT NOT NULL CHECK (perm IN ('view','build','cancel')),
  PRIMARY KEY (user_id, job, perm));
CREATE TABLE tokens (
  id INTEGER PRIMARY KEY, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  hash TEXT NOT NULL UNIQUE, label TEXT NOT NULL, created_at TEXT NOT NULL, last_used_at TEXT,
  expires_at TEXT);
CREATE TABLE sessions (
  hash TEXT PRIMARY KEY, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  csrf TEXT NOT NULL, expires_at TEXT NOT NULL, sudo_until TEXT);
CREATE INDEX sessions_user ON sessions(user_id);
CREATE TABLE secrets (
  name TEXT PRIMARY KEY, value BLOB NOT NULL, updated_at TEXT NOT NULL,
  kind TEXT NOT NULL DEFAULT 'text', username TEXT NOT NULL DEFAULT '',
  scopes TEXT NOT NULL DEFAULT 'global');
CREATE TABLE builds (
  id INTEGER PRIMARY KEY, job TEXT NOT NULL, number INTEGER NOT NULL, status TEXT NOT NULL,
  trigger TEXT NOT NULL, trigger_detail TEXT NOT NULL DEFAULT '', params TEXT NOT NULL DEFAULT '{}',
  started_by TEXT NOT NULL DEFAULT '', queued_at TEXT NOT NULL, started_at TEXT, finished_at TEXT,
  config_hash TEXT NOT NULL DEFAULT '', upstream_status TEXT NOT NULL DEFAULT '',
  trigger_branch TEXT NOT NULL DEFAULT '', trigger_default_branch TEXT NOT NULL DEFAULT '',
  parent TEXT NOT NULL DEFAULT '', built_commit TEXT NOT NULL DEFAULT '', pr INTEGER NOT NULL DEFAULT 0,
  base_branch TEXT NOT NULL DEFAULT '', base_commit TEXT NOT NULL DEFAULT '',
  pushed_commit TEXT NOT NULL DEFAULT '', kept_by TEXT NOT NULL DEFAULT '', kept_at TEXT,
  trigger_tag TEXT NOT NULL DEFAULT '', built_tree TEXT NOT NULL DEFAULT '', fingerprint TEXT NOT NULL DEFAULT '', fingerprint_sum TEXT NOT NULL DEFAULT '', rerun_of INTEGER NOT NULL DEFAULT 0, rerun_as INTEGER NOT NULL DEFAULT 0, upstream_commit TEXT NOT NULL DEFAULT '', upstream_tag TEXT NOT NULL DEFAULT '',
  UNIQUE (job, number));
CREATE INDEX builds_job_id ON builds(job, id);
CREATE INDEX builds_status ON builds(status);
CREATE INDEX builds_finished_at ON builds(finished_at);
CREATE INDEX builds_built_tree ON builds(built_tree) WHERE built_tree != '';
CREATE TABLE stages (
  build_id INTEGER NOT NULL REFERENCES builds(id) ON DELETE CASCADE, seq INTEGER NOT NULL,
  name TEXT NOT NULL, needs TEXT NOT NULL DEFAULT '[]', status TEXT NOT NULL, exit_code INTEGER,
  started_at TEXT, finished_at TEXT, pgid INTEGER NOT NULL DEFAULT 0, born TEXT NOT NULL DEFAULT '',
  ran_on TEXT NOT NULL DEFAULT '', tries INTEGER NOT NULL DEFAULT 1, runner_class TEXT NOT NULL DEFAULT '', tree TEXT NOT NULL DEFAULT '', reused_job TEXT NOT NULL DEFAULT '', reused_number INTEGER NOT NULL DEFAULT 0, reused_stage TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (build_id, name));
CREATE INDEX stages_tree ON stages(tree) WHERE tree != '';
CREATE TABLE tests (
  id INTEGER PRIMARY KEY, build_id INTEGER NOT NULL REFERENCES builds(id) ON DELETE CASCADE,
  stage TEXT NOT NULL, suite TEXT NOT NULL, name TEXT NOT NULL, status TEXT NOT NULL,
  duration_ms INTEGER NOT NULL DEFAULT 0, message TEXT NOT NULL DEFAULT '');
CREATE INDEX tests_build ON tests(build_id);
CREATE TABLE job_activity (id INTEGER PRIMARY KEY, job TEXT NOT NULL, at TEXT NOT NULL, line TEXT NOT NULL);
CREATE INDEX job_activity_job ON job_activity(job, id);
CREATE TABLE job_counters (job TEXT PRIMARY KEY, last_number INTEGER NOT NULL);
CREATE TABLE audit (
  id INTEGER PRIMARY KEY, at TEXT NOT NULL, actor TEXT NOT NULL, action TEXT NOT NULL,
  target TEXT NOT NULL DEFAULT '', detail TEXT NOT NULL DEFAULT '');
CREATE TABLE webhook_deliveries (id TEXT PRIMARY KEY, job TEXT NOT NULL, at TEXT NOT NULL);
CREATE INDEX webhook_deliveries_at ON webhook_deliveries(at);
CREATE TABLE engines (
  name TEXT PRIMARY KEY, kind TEXT NOT NULL, url TEXT NOT NULL, labels TEXT NOT NULL DEFAULT '[]',
  max INTEGER NOT NULL DEFAULT 1, enabled INTEGER NOT NULL DEFAULT 1,
  tls_ca TEXT NOT NULL DEFAULT '', tls_cert TEXT NOT NULL DEFAULT '', tls_key TEXT NOT NULL DEFAULT '',
  ssh_key TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE runners (
  name TEXT PRIMARY KEY, labels TEXT NOT NULL DEFAULT '[]', executors INTEGER NOT NULL DEFAULT 1,
  enabled INTEGER NOT NULL DEFAULT 1, token_hash TEXT NOT NULL UNIQUE, created_at TEXT NOT NULL,
  last_seen_at TEXT, os TEXT NOT NULL DEFAULT '', arch TEXT NOT NULL DEFAULT '', version TEXT NOT NULL DEFAULT '', weight INTEGER NOT NULL DEFAULT 0);
CREATE TABLE metric_history (
  build_id INTEGER NOT NULL REFERENCES builds(id) ON DELETE CASCADE, store TEXT NOT NULL,
  stage TEXT NOT NULL, metric TEXT NOT NULL, item TEXT NOT NULL, value REAL NOT NULL,
  unit TEXT NOT NULL DEFAULT '');
CREATE INDEX metric_history_build ON metric_history(build_id);
CREATE INDEX metric_history_item ON metric_history(store, metric, item, build_id);
CREATE TABLE metric_values (
  store TEXT NOT NULL, metric TEXT NOT NULL, item TEXT NOT NULL, value REAL NOT NULL,
  unit TEXT NOT NULL DEFAULT '', build_id INTEGER NOT NULL DEFAULT 0, job TEXT NOT NULL DEFAULT '',
  number INTEGER NOT NULL DEFAULT 0, at TEXT NOT NULL,
  PRIMARY KEY (store, metric, item));
CREATE TABLE metric_guards (
  build_id INTEGER NOT NULL REFERENCES builds(id) ON DELETE CASCADE, stage TEXT NOT NULL,
  metric TEXT NOT NULL, item TEXT NOT NULL, remembered REAL, reported REAL,
  tolerance REAL NOT NULL, verdict TEXT NOT NULL, outcome TEXT NOT NULL,
  from_job TEXT NOT NULL DEFAULT '', from_number INTEGER NOT NULL DEFAULT 0);
CREATE INDEX metric_guards_build ON metric_guards(build_id);
CREATE TABLE children (
  parent TEXT NOT NULL, key TEXT NOT NULL, kind TEXT NOT NULL, branch TEXT NOT NULL DEFAULT '',
  pr INTEGER NOT NULL DEFAULT 0, title TEXT NOT NULL DEFAULT '', head_sha TEXT NOT NULL DEFAULT '',
  base_branch TEXT NOT NULL DEFAULT '', from_fork INTEGER NOT NULL DEFAULT 0, state TEXT NOT NULL,
  gone_at TEXT, last_seen_at TEXT NOT NULL, author TEXT NOT NULL DEFAULT '', url TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (parent, key));
CREATE TABLE multibranch (
  parent TEXT PRIMARY KEY, default_branch TEXT NOT NULL DEFAULT '', updated_at TEXT NOT NULL);
CREATE TABLE artifacts (
  build_id INTEGER NOT NULL REFERENCES builds(id) ON DELETE CASCADE, stage TEXT NOT NULL,
  path TEXT NOT NULL, size INTEGER NOT NULL, sha256 TEXT NOT NULL,
  PRIMARY KEY (build_id, stage, path));
CREATE TABLE cache_entries (
  id INTEGER PRIMARY KEY, scope TEXT NOT NULL, namespace TEXT NOT NULL, key TEXT NOT NULL,
  size INTEGER NOT NULL, saved_at TEXT NOT NULL, saved_by_build INTEGER NOT NULL DEFAULT 0,
  last_restored_at TEXT,
  UNIQUE (scope, namespace, key));
CREATE TABLE owner_repos (
  owner TEXT NOT NULL, key TEXT NOT NULL, repo TEXT NOT NULL, state TEXT NOT NULL,
  gone_at TEXT, last_seen_at TEXT NOT NULL,
  hook TEXT NOT NULL DEFAULT '', hook_note TEXT NOT NULL DEFAULT '', hook_fp TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (owner, key));
CREATE TABLE oauth_clients (
  id TEXT PRIMARY KEY, name TEXT NOT NULL, cimd INTEGER NOT NULL DEFAULT 0,
  redirect_uris TEXT NOT NULL, created_at TEXT NOT NULL, used_at TEXT NOT NULL);
CREATE TABLE oauth_grants (
  id INTEGER PRIMARY KEY, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  client_id TEXT NOT NULL, client_name TEXT NOT NULL, resource TEXT NOT NULL, scopes TEXT NOT NULL,
  created_at TEXT NOT NULL, last_used_at TEXT, expires_at TEXT NOT NULL);
CREATE INDEX oauth_grants_user ON oauth_grants(user_id);
CREATE TABLE oauth_tokens (
  hash TEXT PRIMARY KEY, grant_id INTEGER NOT NULL REFERENCES oauth_grants(id) ON DELETE CASCADE,
  kind TEXT NOT NULL CHECK (kind IN ('access','refresh')), expires_at TEXT NOT NULL, used_at TEXT);
CREATE INDEX oauth_tokens_grant ON oauth_tokens(grant_id);
CREATE TABLE pending_deliveries (
  seq INTEGER PRIMARY KEY AUTOINCREMENT, route TEXT NOT NULL, name TEXT NOT NULL,
  event TEXT NOT NULL, delivery TEXT NOT NULL, body BLOB NOT NULL, received_at TEXT NOT NULL);
CREATE TABLE pending_reruns (build_id INTEGER PRIMARY KEY REFERENCES builds(id) ON DELETE CASCADE);
CREATE TABLE job_versions (
  id INTEGER PRIMARY KEY, job TEXT NOT NULL, text TEXT NOT NULL, deleted INTEGER NOT NULL DEFAULT 0,
  hash TEXT NOT NULL, author TEXT NOT NULL,
  how TEXT NOT NULL CHECK (how IN ('api','web','mcp','import','seed','files','revert','resolve')),
  created_at TEXT NOT NULL);
CREATE INDEX job_versions_job ON job_versions(job, id);
CREATE TABLE job_edits (
  job TEXT PRIMARY KEY, version_id INTEGER NOT NULL REFERENCES job_versions(id), base TEXT);
CREATE TABLE job_files (job TEXT PRIMARY KEY, hash TEXT NOT NULL);
CREATE TABLE marks (name TEXT PRIMARY KEY, at TEXT NOT NULL);
CREATE TABLE builtin_runner (id INTEGER PRIMARY KEY CHECK (id = 1), executors INTEGER NOT NULL);
CREATE TABLE pending_afters (
  build_id INTEGER NOT NULL REFERENCES builds(id) ON DELETE CASCADE, job TEXT NOT NULL,
  PRIMARY KEY (build_id, job));
CREATE TABLE pending_crons (job TEXT PRIMARY KEY);
`, `
CREATE TABLE runners_new (
  id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL UNIQUE, labels TEXT NOT NULL DEFAULT '[]',
  executors INTEGER NOT NULL DEFAULT 1, enabled INTEGER NOT NULL DEFAULT 1, token_hash TEXT NOT NULL UNIQUE,
  created_at TEXT NOT NULL, last_seen_at TEXT, os TEXT NOT NULL DEFAULT '', arch TEXT NOT NULL DEFAULT '',
  version TEXT NOT NULL DEFAULT '', weight INTEGER NOT NULL DEFAULT 0);
INSERT INTO runners_new (name, labels, executors, enabled, token_hash, created_at, last_seen_at, os, arch, version, weight)
  SELECT name, labels, executors, enabled, token_hash, created_at, last_seen_at, os, arch, version, weight FROM runners ORDER BY created_at, name;
DROP TABLE runners;
ALTER TABLE runners_new RENAME TO runners;
`, `
CREATE TABLE oidc_providers (
  name TEXT PRIMARY KEY, label TEXT NOT NULL, issuer TEXT NOT NULL, client_id TEXT NOT NULL,
  client_secret BLOB NOT NULL, allow_emails TEXT NOT NULL DEFAULT '[]', allow_domains TEXT NOT NULL DEFAULT '[]',
  allow_claims TEXT NOT NULL DEFAULT '[]', admin_emails TEXT NOT NULL DEFAULT '[]',
  create_users INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE oidc_identities (
  id INTEGER PRIMARY KEY, provider TEXT NOT NULL REFERENCES oidc_providers(name) ON DELETE CASCADE,
  subject TEXT NOT NULL, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  email TEXT NOT NULL DEFAULT '', claims TEXT NOT NULL DEFAULT '{}', created_at TEXT NOT NULL,
  last_login_at TEXT,
  UNIQUE (provider, subject));
CREATE INDEX oidc_identities_user ON oidc_identities(user_id);
CREATE TABLE oidc_pending_links (
  provider TEXT NOT NULL REFERENCES oidc_providers(name) ON DELETE CASCADE,
  email TEXT NOT NULL COLLATE NOCASE, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  created_at TEXT NOT NULL,
  PRIMARY KEY (provider, email));
CREATE INDEX oidc_pending_links_user ON oidc_pending_links(user_id);
`, `
CREATE TABLE job_versions_new (
  id INTEGER PRIMARY KEY, job TEXT NOT NULL, text TEXT NOT NULL, deleted INTEGER NOT NULL DEFAULT 0,
  hash TEXT NOT NULL, author TEXT NOT NULL,
  how TEXT NOT NULL CHECK (how IN ('api','web','mcp','import','seed','files','revert','resolve','rename')),
  created_at TEXT NOT NULL);
INSERT INTO job_versions_new (id, job, text, deleted, hash, author, how, created_at)
  SELECT id, job, text, deleted, hash, author, how, created_at FROM job_versions;
DROP TABLE job_versions;
ALTER TABLE job_versions_new RENAME TO job_versions;
CREATE INDEX job_versions_job ON job_versions(job, id);
CREATE TABLE job_renames (old TEXT PRIMARY KEY, new TEXT NOT NULL, at TEXT NOT NULL);
CREATE INDEX job_renames_new ON job_renames(new);
`}

// Upgrade is what Open did to the schema of the database it opened.
type Upgrade struct {
	From, To int
	Backup   string
}

// SchemaError is a database at a schema this kipp does not run on.
type SchemaError struct {
	Path       string
	Have, Want int
}

func (e *SchemaError) Error() string {
	if e.Have > e.Want {
		return fmt.Sprintf("%s is at schema %d and this kipp knows up to %d: a newer kipp upgraded it; run that one, or restore the copy its upgrade kept beside it (%s)",
			e.Path, e.Have, e.Want, backupName(e.Path, "<N>"))
	}
	return fmt.Sprintf("%s is at schema %d and this kipp needs %d: start this kipp's serve on it, which upgrades it", e.Path, e.Have, e.Want)
}

// Open opens or creates the file and brings its schema up to the newest,
// after copying the database as it was beside it (Upgrade says where).
// Only the process that holds the data directory calls it: a schema
// changed under a running server of an older kipp is one that server does
// not know. A database of a newer schema is refused.
func Open(path string) (*Store, error) {
	s, err := openFile(path)
	if err != nil {
		return nil, err
	}
	if err := s.upgrade(context.Background(), path); err != nil {
		return nil, errors.Join(err, s.db.Close())
	}
	return s, nil
}

// OpenCurrent opens a database that is at the newest schema, and refuses
// one at any other.
func OpenCurrent(path string) (*Store, error) {
	s, err := openFile(path)
	if err != nil {
		return nil, err
	}
	have, err := s.schemaVersion(context.Background())
	if err == nil && have != len(migrations) {
		err = &SchemaError{Path: path, Have: have, Want: len(migrations)}
	}
	if err != nil {
		return nil, errors.Join(err, s.db.Close())
	}
	s.upgraded = Upgrade{From: have, To: have}
	return s, nil
}

// Upgrade says what Open did to the schema.
func (s *Store) Upgrade() Upgrade { return s.upgraded }

func openFile(path string) (*Store, error) {
	db, err := sql.Open("sqlite", writerDSN(path))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return &Store{db: db, path: path}, nil
}

func writerDSN(path string) string {
	return fileURI(path) + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
}

func fileURI(path string) string {
	return "file:" + (&url.URL{Path: path}).EscapedPath()
}

func (s *Store) schemaVersion(ctx context.Context) (int, error) {
	var tables int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'schema'`).Scan(&tables); err != nil || tables == 0 {
		return 0, err
	}
	var version int
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema`).Scan(&version)
	return version, err
}

func (s *Store) upgrade(ctx context.Context, path string) error {
	have, err := s.schemaVersion(ctx)
	if err != nil {
		return err
	}
	want := len(migrations)
	s.upgraded = Upgrade{From: have, To: have}
	switch {
	case have > want:
		return &SchemaError{Path: path, Have: have, Want: want}
	case have == want:
		return nil
	case have > 0:
		if s.upgraded.Backup, err = s.backup(ctx, path, have); err != nil {
			return fmt.Errorf("copying the database before upgrading it from schema %d: %w", have, err)
		}
	}
	if err := s.migrate(ctx, have); err != nil {
		return fmt.Errorf("upgrading %s from schema %d to %d: %w", path, have, want, err)
	}
	s.upgraded.To = want
	if s.upgraded.Backup != "" {
		return removeOtherBackups(path, have)
	}
	return nil
}

func (s *Store) migrate(ctx context.Context, from int) (err error) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, conn.Close()) }()
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return err
	}
	defer func() {
		_, ferr := conn.ExecContext(context.WithoutCancel(ctx), `PRAGMA foreign_keys = ON`)
		err = errors.Join(err, ferr)
	}()
	return inTx(ctx, conn, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema (version INTEGER NOT NULL)`); err != nil {
			return err
		}
		for i := from; i < len(migrations); i++ {
			if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
				return fmt.Errorf("migration %d: %w", i+1, err)
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO schema (version) VALUES (?)`, i+1); err != nil {
				return err
			}
		}
		return checkForeignKeys(ctx, tx)
	})
}

func checkForeignKeys(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	if rows.Next() {
		var table, parent string
		var rowid sql.NullInt64
		var fk int
		if err := rows.Scan(&table, &rowid, &parent, &fk); err != nil {
			return err
		}
		return fmt.Errorf("a row of %s points at a row of %s that is not there", table, parent)
	}
	return rows.Err()
}

func backupName(path, version string) string {
	ext := filepath.Ext(path)
	return strings.TrimSuffix(path, ext) + ".schema-" + version + ext
}

func (s *Store) backup(ctx context.Context, path string, version int) (string, error) {
	dst := backupName(path, strconv.Itoa(version))
	root, err := os.OpenRoot(filepath.Dir(dst))
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	name := filepath.Base(dst)
	if err := root.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	if _, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, dst); err != nil {
		return "", errors.Join(err, root.Remove(name))
	}
	return dst, nil
}

func removeOtherBackups(path string, keep int) error {
	ext := filepath.Ext(path)
	prefix := filepath.Base(strings.TrimSuffix(path, ext)) + ".schema-"
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		v, ok := strings.CutPrefix(e.Name(), prefix)
		if !ok || !e.Type().IsRegular() {
			continue
		}
		v, ok = strings.CutSuffix(v, ext)
		if n, err := strconv.Atoi(v); !ok || err != nil || n == keep {
			continue
		}
		errs = append(errs, root.Remove(e.Name()))
	}
	return errors.Join(errs...)
}
