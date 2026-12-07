package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// OIDCProvider is an OpenID Connect provider people may sign in through.
// Secret is its client secret, sealed; nothing shows it.
type OIDCProvider struct {
	Name, Label, Issuer, ClientID string
	Secret                        []byte
	AllowEmails, AllowDomains     []string
	AllowClaims, AdminEmails      []string
	CreateUsers                   bool
	CreatedAt, UpdatedAt          time.Time
}

const oidcProviderCols = `name, label, issuer, client_id, client_secret, allow_emails, allow_domains, allow_claims, admin_emails, create_users, created_at, updated_at`

// AddOIDCProvider adds a provider, or is ErrNameTaken when one has that
// name.
func (s *Store) AddOIDCProvider(ctx context.Context, p OIDCProvider) error {
	lists, err := providerLists(p)
	if err != nil {
		return err
	}
	now := ts(time.Now())
	return added(s.db.ExecContext(ctx, `INSERT INTO oidc_providers (`+oidcProviderCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(name) DO NOTHING`, p.Name, p.Label, p.Issuer, p.ClientID, p.Secret, lists[0], lists[1], lists[2], lists[3], p.CreateUsers, now, now))
}

// UpdateOIDCProvider replaces everything of the provider of p's name but
// its secret, or is ErrNotFound when it is gone.
func (s *Store) UpdateOIDCProvider(ctx context.Context, p OIDCProvider) error {
	lists, err := providerLists(p)
	if err != nil {
		return err
	}
	return requireChange(s.db.ExecContext(ctx, `UPDATE oidc_providers SET label = ?, issuer = ?, client_id = ?, allow_emails = ?,
		allow_domains = ?, allow_claims = ?, admin_emails = ?, create_users = ?, updated_at = ? WHERE name = ?`,
		p.Label, p.Issuer, p.ClientID, lists[0], lists[1], lists[2], lists[3], p.CreateUsers, ts(time.Now()), p.Name))
}

// SetOIDCProviderSecret replaces a provider's sealed client secret, or is
// ErrNotFound when it is gone.
func (s *Store) SetOIDCProviderSecret(ctx context.Context, name string, sealed []byte) error {
	return requireChange(s.db.ExecContext(ctx, `UPDATE oidc_providers SET client_secret = ?, updated_at = ? WHERE name = ?`,
		sealed, ts(time.Now()), name))
}

// OIDCProvider by name.
func (s *Store) OIDCProvider(ctx context.Context, name string) (*OIDCProvider, error) {
	p, err := scanOIDCProvider(s.db.QueryRowContext(ctx, `SELECT `+oidcProviderCols+` FROM oidc_providers WHERE name = ?`, name))
	return p, notFound(err)
}

// OIDCProviders by name.
func (s *Store) OIDCProviders(ctx context.Context) ([]*OIDCProvider, error) {
	return collect(ctx, s.db, scanOIDCProvider, `SELECT `+oidcProviderCols+` FROM oidc_providers ORDER BY name`)
}

// DeleteOIDCProvider removes a provider with its identities and pending
// links, or is ErrNotFound when there is none.
func (s *Store) DeleteOIDCProvider(ctx context.Context, name string) error {
	return requireChange(s.db.ExecContext(ctx, `DELETE FROM oidc_providers WHERE name = ?`, name))
}

func providerLists(p OIDCProvider) ([4]string, error) {
	var out [4]string
	for i, list := range [][]string{p.AllowEmails, p.AllowDomains, p.AllowClaims, p.AdminEmails} {
		var err error
		if out[i], err = labelsJSON(list); err != nil {
			return out, err
		}
	}
	return out, nil
}

func scanOIDCProvider(row scanner) (*OIDCProvider, error) {
	var p OIDCProvider
	var lists [4]string
	var created, updated string
	if err := row.Scan(&p.Name, &p.Label, &p.Issuer, &p.ClientID, &p.Secret, &lists[0], &lists[1], &lists[2], &lists[3],
		&p.CreateUsers, &created, &updated); err != nil {
		return nil, err
	}
	var err error
	for i, dst := range []*[]string{&p.AllowEmails, &p.AllowDomains, &p.AllowClaims, &p.AdminEmails} {
		if *dst, err = parseLabels(lists[i]); err != nil {
			return nil, err
		}
	}
	if p.CreatedAt, err = parseSetTS(created); err != nil {
		return nil, err
	}
	p.UpdatedAt, err = parseSetTS(updated)
	return &p, err
}

// Identity is a user's account at a provider: the provider's subject, and
// the email and id_token claims seen at its last sign-in.
type Identity struct {
	ID                int64
	Provider, Subject string
	UserID            int64
	Email             string
	Claims            map[string]any
	CreatedAt         time.Time
	LastLoginAt       *time.Time
}

// PendingLink is a user an admin linked ahead to whoever first signs in
// through a provider with a verified email.
type PendingLink struct {
	Provider, Email string
	UserID          int64
	CreatedAt       time.Time
}

// LinkTakenError refuses an email that is another user's at a provider:
// pending for them, or the email of their identity.
type LinkTakenError struct {
	User    string
	Pending bool
}

func (e *LinkTakenError) Error() string {
	if e.Pending {
		return "the email is pending for " + e.User
	}
	return "the email is that of an identity of " + e.User
}

const identityCols = `id, provider, subject, user_id, email, claims, created_at, last_login_at`

// AddPendingLink links the user ahead to the first sign-in through the
// provider with that email. An email pending for another user of the
// provider, or the email of another user's identity there, is a
// *LinkTakenError; one pending for the same user stays as it was.
func (s *Store) AddPendingLink(ctx context.Context, provider, email string, userID int64) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		for _, c := range []struct {
			pending bool
			query   string
		}{
			{true, `SELECT u.name FROM oidc_pending_links p JOIN users u ON u.id = p.user_id WHERE p.provider = ? AND p.email = ? AND p.user_id != ?`},
			{false, `SELECT u.name FROM oidc_identities i JOIN users u ON u.id = i.user_id WHERE i.provider = ? AND i.email = ? COLLATE NOCASE AND i.user_id != ? LIMIT 1`},
		} {
			var name string
			err := tx.QueryRowContext(ctx, c.query, provider, email, userID).Scan(&name)
			if err == nil {
				return &LinkTakenError{User: name, Pending: c.pending}
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO oidc_pending_links (provider, email, user_id, created_at) VALUES (?, ?, ?, ?)
			ON CONFLICT(provider, email) DO NOTHING`, provider, email, userID, ts(time.Now()))
		return err
	})
}

// PendingLink by provider and email, the email compared without case.
func (s *Store) PendingLink(ctx context.Context, provider, email string) (*PendingLink, error) {
	p, err := scanPendingLink(s.db.QueryRowContext(ctx, `SELECT provider, email, user_id, created_at FROM oidc_pending_links
		WHERE provider = ? AND email = ?`, provider, email))
	return p, notFound(err)
}

// UsePendingLink turns the pending link of provider and email into the
// identity of subject, whose email it is, in one transaction, its sign-in
// at at. A link that
// is gone, used already among them, is ErrNotFound.
func (s *Store) UsePendingLink(ctx context.Context, provider, email, subject string, claims map[string]any, at time.Time) (*Identity, error) {
	raw, err := claimsJSON(claims)
	if err != nil {
		return nil, err
	}
	var id *Identity
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		var userID int64
		err := tx.QueryRowContext(ctx, `DELETE FROM oidc_pending_links WHERE provider = ? AND email = ? RETURNING user_id`, provider, email).Scan(&userID)
		if err != nil {
			return notFound(err)
		}
		row := tx.QueryRowContext(ctx, `INSERT INTO oidc_identities (provider, subject, user_id, email, claims, created_at, last_login_at)
			VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING `+identityCols, provider, subject, userID, email, raw, ts(at), ts(at))
		id, err = scanIdentity(row)
		return err
	})
	return id, err
}

// Identity by provider and subject.
func (s *Store) Identity(ctx context.Context, provider, subject string) (*Identity, error) {
	id, err := scanIdentity(s.db.QueryRowContext(ctx, `SELECT `+identityCols+` FROM oidc_identities WHERE provider = ? AND subject = ?`, provider, subject))
	return id, notFound(err)
}

// UserIdentities are the user's identities, by provider and email.
func (s *Store) UserIdentities(ctx context.Context, userID int64) ([]*Identity, error) {
	return collect(ctx, s.db, scanIdentity, `SELECT `+identityCols+` FROM oidc_identities WHERE user_id = ? ORDER BY provider, email, id`, userID)
}

// UserPendingLinks are the user's pending links, by provider and email.
func (s *Store) UserPendingLinks(ctx context.Context, userID int64) ([]*PendingLink, error) {
	return collect(ctx, s.db, scanPendingLink, `SELECT provider, email, user_id, created_at FROM oidc_pending_links WHERE user_id = ? ORDER BY provider, email`, userID)
}

// Unlink removes the user's identities and pending links of the provider
// and, when it removed any, ends every session of the user, all in one
// transaction. It returns how many of each it removed.
func (s *Store) Unlink(ctx context.Context, userID int64, provider string) (identities, links int, err error) {
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		for query, n := range map[string]*int{
			`DELETE FROM oidc_identities WHERE user_id = ? AND provider = ?`:    &identities,
			`DELETE FROM oidc_pending_links WHERE user_id = ? AND provider = ?`: &links,
		} {
			res, err := tx.ExecContext(ctx, query, userID, provider)
			if err != nil {
				return err
			}
			removed, err := res.RowsAffected()
			if err != nil {
				return err
			}
			*n = int(removed)
		}
		if identities+links == 0 {
			return nil
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID)
		return err
	})
	return identities, links, err
}

func claimsJSON(claims map[string]any) (string, error) {
	if claims == nil {
		return "{}", nil
	}
	b, err := json.Marshal(claims)
	return string(b), err
}

func scanIdentity(row scanner) (*Identity, error) {
	var id Identity
	var claims, created string
	var last sql.NullString
	if err := row.Scan(&id.ID, &id.Provider, &id.Subject, &id.UserID, &id.Email, &claims, &created, &last); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(claims), &id.Claims); err != nil {
		return nil, err
	}
	var err error
	if id.CreatedAt, err = parseSetTS(created); err != nil {
		return nil, err
	}
	id.LastLoginAt, err = parseTS(last)
	return &id, err
}

func scanPendingLink(row scanner) (*PendingLink, error) {
	var p PendingLink
	var created string
	if err := row.Scan(&p.Provider, &p.Email, &p.UserID, &created); err != nil {
		return nil, err
	}
	var err error
	p.CreatedAt, err = parseSetTS(created)
	return &p, err
}

// RecordIdentitySignIn keeps the email and claims a sign-in of the
// identity carried, and when it was; ErrNotFound when it is gone.
func (s *Store) RecordIdentitySignIn(ctx context.Context, id int64, email string, claims map[string]any, at time.Time) error {
	raw, err := claimsJSON(claims)
	if err != nil {
		return err
	}
	return requireChange(s.db.ExecContext(ctx, `UPDATE oidc_identities SET email = ?, claims = ?, last_login_at = ? WHERE id = ?`, email, raw, ts(at), id))
}

// CreateUserWithIdentity signs in the identity of provider and subject, and
// makes its user when there is none: a user with no password, no admin and
// no grants, under the first name of nameAt(1), nameAt(2) and on that no
// user has, with the identity, in one transaction. made is that user, nil
// when the identity was there already, made by a sign-in at the same time.
func (s *Store) CreateUserWithIdentity(ctx context.Context, nameAt func(n int) string, provider, subject, email string, claims map[string]any, at time.Time) (id *Identity, made *User, err error) {
	raw, err := claimsJSON(claims)
	if err != nil {
		return nil, nil, err
	}
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		id, err = scanIdentity(tx.QueryRowContext(ctx, `SELECT `+identityCols+` FROM oidc_identities WHERE provider = ? AND subject = ?`, provider, subject))
		if err == nil || !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if made, err = createFreeName(ctx, tx, nameAt, at); err != nil {
			return err
		}
		id, err = scanIdentity(tx.QueryRowContext(ctx, `INSERT INTO oidc_identities (provider, subject, user_id, email, claims, created_at, last_login_at)
			VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING `+identityCols, provider, subject, made.ID, email, raw, ts(at), ts(at)))
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return id, made, nil
}

func createFreeName(ctx context.Context, tx *sql.Tx, nameAt func(n int) string, at time.Time) (*User, error) {
	for n := 1; ; n++ {
		name := nameAt(n)
		res, err := tx.ExecContext(ctx, `INSERT INTO users (name, hash, admin, created_at) VALUES (?, '', 0, ?) ON CONFLICT(name) DO NOTHING`, name, ts(at))
		if err != nil {
			return nil, err
		}
		added, err := res.RowsAffected()
		if err != nil {
			return nil, err
		}
		if added == 0 {
			continue
		}
		id, err := res.LastInsertId()
		return &User{ID: id, Name: name}, err
	}
}

// ProviderIdentities are the identities of a provider, by user and subject.
func (s *Store) ProviderIdentities(ctx context.Context, provider string) ([]*Identity, error) {
	return collect(ctx, s.db, scanIdentity, `SELECT `+identityCols+` FROM oidc_identities WHERE provider = ? ORDER BY user_id, subject`, provider)
}

// LinkedUsers is how many users each provider has an identity or a
// pending link of, by provider name; a provider with none is left out.
func (s *Store) LinkedUsers(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT provider, COUNT(DISTINCT user_id) FROM (
		SELECT provider, user_id FROM oidc_identities UNION SELECT provider, user_id FROM oidc_pending_links
	) GROUP BY provider`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]int{}
	for rows.Next() {
		var provider string
		var n int
		if err := rows.Scan(&provider, &n); err != nil {
			return nil, err
		}
		out[provider] = n
	}
	return out, rows.Err()
}

// EndAccess ends every session of the user and, with revoke, their tokens
// and the grants of the apps they let in, in one transaction. It says how
// many tokens and grants it revoked.
func (s *Store) EndAccess(ctx context.Context, userID int64, revoke bool) (tokens, apps int, err error) {
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID); err != nil || !revoke {
			return err
		}
		for query, n := range map[string]*int{
			`DELETE FROM tokens WHERE user_id = ?`:       &tokens,
			`DELETE FROM oauth_grants WHERE user_id = ?`: &apps,
		} {
			res, err := tx.ExecContext(ctx, query, userID)
			if err != nil {
				return err
			}
			removed, err := res.RowsAffected()
			if err != nil {
				return err
			}
			*n = int(removed)
		}
		return nil
	})
	return tokens, apps, err
}
