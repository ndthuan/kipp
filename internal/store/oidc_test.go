package store

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func someProvider(name string) OIDCProvider {
	return OIDCProvider{
		Name: name, Label: "Some ID", Issuer: "https://id.example", ClientID: "kipp-client",
		Secret: []byte("sealed bytes"), AllowEmails: []string{"ann@id.example"}, AllowDomains: []string{"team.example"},
		AllowClaims: []string{"hd=team.example"}, AdminEmails: []string{"ann@id.example"}, CreateUsers: true,
	}
}

func TestAnOIDCProviderRoundTripsAndKeepsItsSecretApart(t *testing.T) {
	s := open(t)
	p := someProvider("some-id")
	must(t, s.AddOIDCProvider(ctx, p))
	if err := s.AddOIDCProvider(ctx, p); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("a second add: %v", err)
	}
	got, err := s.OIDCProvider(ctx, "some-id")
	must(t, err)
	if got.Label != p.Label || got.Issuer != p.Issuer || got.ClientID != p.ClientID || string(got.Secret) != "sealed bytes" ||
		!slices.Equal(got.AllowEmails, p.AllowEmails) || !slices.Equal(got.AllowDomains, p.AllowDomains) ||
		!slices.Equal(got.AllowClaims, p.AllowClaims) || !slices.Equal(got.AdminEmails, p.AdminEmails) || !got.CreateUsers ||
		got.CreatedAt.IsZero() || got.UpdatedAt.IsZero() {
		t.Fatalf("got %+v", got)
	}

	got.Label, got.AllowDomains, got.CreateUsers, got.Secret = "Other", nil, false, []byte("ignored")
	must(t, s.UpdateOIDCProvider(ctx, *got))
	again, err := s.OIDCProvider(ctx, "some-id")
	must(t, err)
	if again.Label != "Other" || len(again.AllowDomains) != 0 || again.CreateUsers || string(again.Secret) != "sealed bytes" {
		t.Fatalf("after update: %+v", again)
	}
	must(t, s.SetOIDCProviderSecret(ctx, "some-id", []byte("new sealed")))
	again, err = s.OIDCProvider(ctx, "some-id")
	must(t, err)
	if string(again.Secret) != "new sealed" {
		t.Fatalf("secret: %q", again.Secret)
	}

	must(t, s.AddOIDCProvider(ctx, someProvider("another")))
	all, err := s.OIDCProviders(ctx)
	must(t, err)
	if len(all) != 2 || all[0].Name != "another" || all[1].Name != "some-id" {
		t.Fatalf("providers by name: %+v", all)
	}

	must(t, s.DeleteOIDCProvider(ctx, "some-id"))
	for what, err := range map[string]error{
		"read":   func() error { _, err := s.OIDCProvider(ctx, "some-id"); return err }(),
		"update": s.UpdateOIDCProvider(ctx, *got),
		"secret": s.SetOIDCProviderSecret(ctx, "some-id", nil),
		"delete": s.DeleteOIDCProvider(ctx, "some-id"),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s of a removed provider: %v", what, err)
		}
	}
}

func countRows(t *testing.T, s *Store, table string) int {
	t.Helper()
	var n int
	must(t, s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&n))
	return n
}

func TestIdentitiesAndPendingLinksGoWithTheirUserOrProvider(t *testing.T) {
	s := open(t)
	must(t, s.AddOIDCProvider(ctx, someProvider("one")))
	must(t, s.AddOIDCProvider(ctx, someProvider("two")))
	_, err := s.CreateUser(ctx, "keeper", "h", true)
	must(t, err)
	ann, err := s.CreateUser(ctx, "ann", "h", false)
	must(t, err)
	bob, err := s.CreateUser(ctx, "bob", "h", false)
	must(t, err)
	now := ts(time.Now())
	for _, row := range []struct {
		provider, sub string
		user          int64
	}{{"one", "s-ann", ann.ID}, {"two", "s-ann", ann.ID}, {"one", "s-bob", bob.ID}} {
		_, err := s.db.ExecContext(ctx, `INSERT INTO oidc_identities (provider, subject, user_id, email, claims, created_at) VALUES (?, ?, ?, '', '{}', ?)`,
			row.provider, row.sub, row.user, now)
		must(t, err)
		_, err = s.db.ExecContext(ctx, `INSERT INTO oidc_pending_links (provider, email, user_id, created_at) VALUES (?, ?, ?, ?)`,
			row.provider, row.sub+"@id.example", row.user, now)
		must(t, err)
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO oidc_identities (provider, subject, user_id, email, claims, created_at) VALUES ('one', 's-ann', ?, '', '{}', ?)`, bob.ID, now)
	if err == nil {
		t.Fatal("one identity was given to two users")
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO oidc_pending_links (provider, email, user_id, created_at) VALUES ('one', 'S-ANN@ID.EXAMPLE', ?, ?)`, bob.ID, now)
	if err == nil {
		t.Fatal("one email was pending for two users of a provider")
	}

	must(t, s.DeleteUser(ctx, ann.ID))
	if countRows(t, s, "oidc_identities") != 1 || countRows(t, s, "oidc_pending_links") != 1 {
		t.Fatal("a deleted user's identities or pending links stayed")
	}
	must(t, s.DeleteOIDCProvider(ctx, "one"))
	if countRows(t, s, "oidc_identities") != 0 || countRows(t, s, "oidc_pending_links") != 0 {
		t.Fatal("a removed provider's identities or pending links stayed")
	}
}

func linkFixture(t *testing.T) (s *Store, ann, bob *User) {
	t.Helper()
	s = open(t)
	must(t, s.AddOIDCProvider(ctx, someProvider("one")))
	must(t, s.AddOIDCProvider(ctx, someProvider("two")))
	_, err := s.CreateUser(ctx, "keeper", "h", true)
	must(t, err)
	ann, err = s.CreateUser(ctx, "ann", "h", false)
	must(t, err)
	bob, err = s.CreateUser(ctx, "bob", "h", false)
	must(t, err)
	return s, ann, bob
}

func TestAPendingLinkBecomesAnIdentityOnceAndOnlyOnce(t *testing.T) {
	s, ann, _ := linkFixture(t)
	must(t, s.AddPendingLink(ctx, "one", "Ann@Id.Example", ann.ID))
	p, err := s.PendingLink(ctx, "one", "ann@id.example")
	must(t, err)
	if p.UserID != ann.ID || p.Email != "Ann@Id.Example" || p.Provider != "one" {
		t.Fatalf("pending link: %+v", p)
	}
	at := time.Now()
	id, err := s.UsePendingLink(ctx, "one", "ann@ID.example", "sub-1", map[string]any{"email": "ann@id.example", "groups": []any{"ci"}}, at)
	must(t, err)
	if id.UserID != ann.ID || id.Subject != "sub-1" || id.Email != "ann@ID.example" || id.LastLoginAt == nil {
		t.Fatalf("identity: %+v", id)
	}
	if _, err := s.UsePendingLink(ctx, "one", "ann@id.example", "sub-2", nil, at); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a second use: %v", err)
	}
	if _, err := s.PendingLink(ctx, "one", "ann@id.example"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the used link is still pending: %v", err)
	}
	got, err := s.Identity(ctx, "one", "sub-1")
	must(t, err)
	if got.UserID != ann.ID || got.Claims["groups"] == nil || got.Email != "ann@ID.example" {
		t.Fatalf("identity read back: %+v", got)
	}
	if _, err := s.Identity(ctx, "two", "sub-1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an identity of another provider: %v", err)
	}
}

func TestAnEmailIsLinkedToOneUserOfAProvider(t *testing.T) {
	s, ann, bob := linkFixture(t)
	must(t, s.AddPendingLink(ctx, "one", "ann@id.example", ann.ID))
	must(t, s.AddPendingLink(ctx, "one", "ANN@id.example", ann.ID))
	must(t, s.AddPendingLink(ctx, "two", "ann@id.example", bob.ID))
	var taken *LinkTakenError
	if err := s.AddPendingLink(ctx, "one", "Ann@id.example", bob.ID); !errors.As(err, &taken) || taken.User != "ann" || !taken.Pending {
		t.Fatalf("an email pending for another user: %v", err)
	}
	_, err := s.UsePendingLink(ctx, "one", "ann@id.example", "sub-1", map[string]any{}, time.Now())
	must(t, err)
	if err := s.AddPendingLink(ctx, "one", "ann@id.example", bob.ID); !errors.As(err, &taken) || taken.User != "ann" || taken.Pending {
		t.Fatalf("the email of another user's identity: %v", err)
	}
	must(t, s.AddPendingLink(ctx, "one", "ann@id.example", ann.ID))
}

func TestUnlinkRemovesAUsersIdentitiesAndPendingLinksOfOneProviderAndEndsTheirSessions(t *testing.T) {
	s, ann, bob := linkFixture(t)
	must(t, s.AddPendingLink(ctx, "one", "ann@id.example", ann.ID))
	_, err := s.UsePendingLink(ctx, "one", "ann@id.example", "sub-1", map[string]any{}, time.Now())
	must(t, err)
	must(t, s.AddPendingLink(ctx, "one", "ann.other@id.example", ann.ID))
	must(t, s.AddPendingLink(ctx, "two", "ann@id.example", ann.ID))
	must(t, s.AddPendingLink(ctx, "one", "bob@id.example", bob.ID))
	for _, u := range []*User{ann, bob} {
		must(t, s.CreateSession(ctx, &Session{ID: "s-" + u.Name, UserID: u.ID, CSRF: "c", ExpiresAt: time.Now().Add(time.Hour)}))
	}

	ids, err := s.UserIdentities(ctx, ann.ID)
	must(t, err)
	links, err := s.UserPendingLinks(ctx, ann.ID)
	must(t, err)
	if len(ids) != 1 || len(links) != 2 || links[0].Provider != "one" || links[1].Provider != "two" {
		t.Fatalf("before: %d identities, links %+v", len(ids), links)
	}

	ids1, links1, err := s.Unlink(ctx, ann.ID, "one")
	must(t, err)
	if ids1 != 1 || links1 != 1 {
		t.Fatalf("removed %d identities and %d links, want 1 and 1", ids1, links1)
	}
	ids, _ = s.UserIdentities(ctx, ann.ID)
	links, _ = s.UserPendingLinks(ctx, ann.ID)
	if len(ids) != 0 || len(links) != 1 || links[0].Provider != "two" {
		t.Fatalf("after: %d identities, links %+v", len(ids), links)
	}
	if n, _ := s.CountSessions(ctx, ann.ID); n != 0 {
		t.Fatalf("%d of the user's sessions are left", n)
	}
	if n, _ := s.CountSessions(ctx, bob.ID); n != 1 {
		t.Fatal("another user's session ended")
	}
	if _, err := s.PendingLink(ctx, "one", "bob@id.example"); err != nil {
		t.Fatalf("another user's link went: %v", err)
	}

	must(t, s.CreateSession(ctx, &Session{ID: "s-ann-2", UserID: ann.ID, CSRF: "c", ExpiresAt: time.Now().Add(time.Hour)}))
	ids1, links1, err = s.Unlink(ctx, ann.ID, "one")
	must(t, err)
	if ids1+links1 != 0 {
		t.Fatalf("a second unlink removed %d", ids1+links1)
	}
	if n, _ := s.CountSessions(ctx, ann.ID); n != 1 {
		t.Fatal("an unlink that removed nothing ended sessions")
	}
}

func TestASignInRecordsTheEmailAndClaimsLastSeen(t *testing.T) {
	s, ann, _ := linkFixture(t)
	must(t, s.AddPendingLink(ctx, "one", "ann@id.example", ann.ID))
	id, err := s.UsePendingLink(ctx, "one", "ann@id.example", "sub-1", map[string]any{"email": "ann@id.example"}, time.Now().Add(-time.Hour))
	must(t, err)
	at := time.Now()
	must(t, s.RecordIdentitySignIn(ctx, id.ID, "ann@new.example", map[string]any{"email": "ann@new.example", "hd": "new.example"}, at))
	got, err := s.Identity(ctx, "one", "sub-1")
	must(t, err)
	if got.Email != "ann@new.example" || got.Claims["hd"] != "new.example" || got.LastLoginAt == nil || got.LastLoginAt.Before(at.Add(-time.Second)) {
		t.Fatalf("identity: %+v", got)
	}
	if err := s.RecordIdentitySignIn(ctx, 999, "", nil, at); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a gone identity: %v", err)
	}
}

func TestASignInMakesAUserAndItsIdentityTogether(t *testing.T) {
	s, _, _ := linkFixture(t)
	names := func(n int) string { return []string{"", "ann", "ann-2", "ann-3"}[n] }
	id, made, err := s.CreateUserWithIdentity(ctx, names, "one", "sub-new", "ann@id.example", map[string]any{"email": "ann@id.example"}, time.Now())
	must(t, err)
	if made == nil || made.Name != "ann-2" || made.Hash != "" || made.Admin || id.UserID != made.ID {
		t.Fatalf("made %+v, identity %+v", made, id)
	}
	perms, err := s.Permissions(ctx, made.ID)
	must(t, err)
	if len(perms) != 0 {
		t.Fatalf("a made user has grants %v", perms)
	}
	again, none, err := s.CreateUserWithIdentity(ctx, names, "one", "sub-new", "ann@id.example", nil, time.Now())
	must(t, err)
	if none != nil || again.UserID != made.ID {
		t.Fatalf("a second sign-in of the identity made %+v, identity %+v", none, again)
	}
	other, made3, err := s.CreateUserWithIdentity(ctx, names, "one", "sub-other", "ann@id.example", nil, time.Now())
	must(t, err)
	if made3 == nil || made3.Name != "ann-3" || other.UserID != made3.ID {
		t.Fatalf("another identity of the same name: %+v", made3)
	}
}

func TestEndingAccessEndsSessionsAndRevokesTokensAndAppsOnlyWhenAsked(t *testing.T) {
	s, ann, bob := linkFixture(t)
	for _, u := range []*User{ann, bob} {
		must(t, s.CreateSession(ctx, &Session{ID: "s-" + u.Name, UserID: u.ID, CSRF: "c", ExpiresAt: time.Now().Add(time.Hour)}))
		_, err := s.CreateToken(ctx, u.ID, "t", "hash-"+u.Name)
		must(t, err)
	}
	tokens, apps, err := s.EndAccess(ctx, ann.ID, false)
	must(t, err)
	if tokens != 0 || apps != 0 {
		t.Fatalf("revoked %d tokens, %d apps without being asked", tokens, apps)
	}
	if n, _ := s.CountSessions(ctx, ann.ID); n != 0 {
		t.Fatal("sessions left")
	}
	if n, _ := s.CountTokens(ctx, ann.ID); n != 1 {
		t.Fatal("a token went")
	}
	tokens, _, err = s.EndAccess(ctx, bob.ID, true)
	must(t, err)
	if tokens != 1 {
		t.Fatalf("revoked %d tokens", tokens)
	}
	if n, _ := s.CountTokens(ctx, bob.ID); n != 0 {
		t.Fatal("a token stayed")
	}
}

func TestLinkedUsersCountsEachUserOnceByProvider(t *testing.T) {
	s, ann, bob := linkFixture(t)
	_, err := s.UsePendingLink(ctx, "one", "ann@id.example", "s-ann", nil, time.Now())
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("a link nobody made was used: %v", err)
	}
	must(t, s.AddPendingLink(ctx, "one", "ann@id.example", ann.ID))
	_, err = s.UsePendingLink(ctx, "one", "ann@id.example", "s-ann", nil, time.Now())
	must(t, err)
	must(t, s.AddPendingLink(ctx, "one", "ann@team.example", ann.ID))
	must(t, s.AddPendingLink(ctx, "one", "bob@id.example", bob.ID))
	must(t, s.AddPendingLink(ctx, "two", "bob@team.example", bob.ID))
	got, err := s.LinkedUsers(ctx)
	must(t, err)
	if len(got) != 2 || got["one"] != 2 || got["two"] != 1 {
		t.Fatalf("linked users = %v, want one: 2, two: 1", got)
	}
}

func TestProviderIdentitiesAreTheIdentitiesOfOneProvider(t *testing.T) {
	s, ann, bob := linkFixture(t)
	for _, l := range []struct {
		provider, email string
		user            *User
	}{{"one", "ann@id.example", ann}, {"one", "bob@id.example", bob}, {"two", "ann@team.example", ann}} {
		must(t, s.AddPendingLink(ctx, l.provider, l.email, l.user.ID))
		_, err := s.UsePendingLink(ctx, l.provider, l.email, "sub-"+l.user.Name, nil, time.Now())
		must(t, err)
	}
	ids, err := s.ProviderIdentities(ctx, "one")
	must(t, err)
	if len(ids) != 2 || ids[0].UserID != ann.ID || ids[1].UserID != bob.ID {
		t.Fatalf("identities of one: %v", ids)
	}
	var taken *LinkTakenError
	if err := s.AddPendingLink(ctx, "one", "ann@id.example", bob.ID); !errors.As(err, &taken) || taken.Error() != "the email is that of an identity of ann" {
		t.Fatalf("an email that is ann's identity: %v", err)
	}
}
