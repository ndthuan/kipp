package web

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/ndthuan/kipp/internal/api"
	"github.com/ndthuan/kipp/internal/auth"
	"github.com/ndthuan/kipp/internal/oidc"
	"github.com/ndthuan/kipp/internal/store"
)

const (
	signInCookie = "__Host-kipp_signin"
	signInFor    = 10 * time.Minute
)

// SignIn is what signing in through OpenID Connect providers needs: the
// address kipp is reached at, the key the sign-in's cookie is signed
// with, how a provider's client secret is opened, and the client that
// calls the providers.
type SignIn struct {
	BaseURL    string
	Key        []byte
	OpenSecret func(provider string, sealed []byte) ([]byte, error)
	Client     *oidc.Client
}

// WithSignIn offers sign-in through the providers in the store. Without
// a BaseURL it offers none.
func WithSignIn(c SignIn) Option {
	return func(s *Site) {
		if c.BaseURL != "" {
			s.signin = &c
		}
	}
}

type providerButton struct {
	Name, Label string
}

type signInState struct {
	Provider string `json:"p"`
	oidc.Request
	Next    string `json:"next"`
	At      int64  `json:"at"`
	Sudo    bool   `json:"sudo,omitempty"`
	Session string `json:"sess,omitempty"`
}

func (s *Site) signInRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /login/oidc/{provider}", s.startSignIn)
	mux.HandleFunc("GET /login/oidc/{provider}/callback", s.signInCallback)
}

func (s *Site) providerButtons(ctx context.Context) []providerButton {
	if s.signin == nil {
		return nil
	}
	ps, err := s.st.OIDCProviders(ctx)
	if err != nil {
		slog.Warn("web: the sign-in providers were not read", "err", err)
		return nil
	}
	out := make([]providerButton, len(ps))
	for i, p := range ps {
		out[i] = providerButton{Name: p.Name, Label: p.Label}
	}
	return out
}

func (s *Site) redirectURI(provider string) string {
	return strings.TrimSuffix(s.signin.BaseURL, "/") + "/login/oidc/" + provider + "/callback"
}

func (s *Site) signInProvider(w http.ResponseWriter, r *http.Request) (*store.OIDCProvider, oidc.Provider, bool) {
	if s.signin == nil {
		http.NotFound(w, r)
		return nil, oidc.Provider{}, false
	}
	p, err := s.st.OIDCProvider(r.Context(), r.PathValue("provider"))
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return nil, oidc.Provider{}, false
	}
	if err != nil {
		s.fail(w, r, err)
		return nil, oidc.Provider{}, false
	}
	secret, err := s.signin.OpenSecret(p.Name, p.Secret)
	if err != nil {
		s.fail(w, r, err)
		return nil, oidc.Provider{}, false
	}
	return p, oidc.Provider{Issuer: p.Issuer, ClientID: p.ClientID, ClientSecret: string(secret)}, true
}

func (s *Site) startSignIn(w http.ResponseWriter, r *http.Request) {
	p, op, ok := s.signInProvider(w, r)
	if !ok {
		return
	}
	next := localPath(r.URL.Query().Get("next"))
	state := signInState{Provider: p.Name, Request: oidc.NewRequest(), Next: next, At: s.now().Unix()}
	to, err := s.signin.Client.AuthURL(r.Context(), op, s.redirectURI(p.Name), state.Request, nil)
	if err != nil {
		slog.Warn("web: a sign-in could not start", "provider", p.Name, "err", err)
		s.signInRefused(w, r, http.StatusBadGateway, next, p.Label+" cannot be reached now. Try again later.")
		return
	}
	http.SetCookie(w, s.stateCookie(state))
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func (s *Site) signInCallback(w http.ResponseWriter, r *http.Request) {
	if s.signin == nil {
		http.NotFound(w, r)
		return
	}
	if state, ok := s.readState(r); ok && state.Sudo {
		s.authed.ServeHTTP(w, r)
		return
	}
	clearStateCookie(w)
	state, ok := s.readState(r)
	q := r.URL.Query()
	if !ok || state.Provider != r.PathValue("provider") || q.Get("state") == "" || !hmac.Equal([]byte(q.Get("state")), []byte(state.State)) {
		slog.Warn("web: a sign-in was refused", "provider", r.PathValue("provider"), "why", "no sign-in of this browser's matches the callback")
		s.signInRefused(w, r, http.StatusBadRequest, "/", "That sign-in was not started here, or took longer than 10 minutes. Try again.")
		return
	}
	p, op, ok := s.signInProvider(w, r)
	if !ok {
		return
	}
	if e := q.Get("error"); e != "" {
		slog.Warn("web: a sign-in was refused", "provider", p.Name, "why", "the provider answered "+e)
		s.signInRefused(w, r, http.StatusForbidden, state.Next, p.Label+" did not sign you in.")
		return
	}
	claims, err := s.signin.Client.Redeem(r.Context(), op, s.redirectURI(p.Name), q.Get("code"), state.Request)
	if err != nil {
		slog.Warn("web: a sign-in was refused", "provider", p.Name, "why", err.Error())
		s.signInRefused(w, r, http.StatusBadGateway, state.Next, "The answer of "+p.Label+" could not be checked. Try again.")
		return
	}
	userID, refusal := s.signedInUser(r.Context(), p, claims)
	if refusal != "" {
		s.signInRefused(w, r, http.StatusForbidden, state.Next, refusal)
		return
	}
	sess, err := s.auth.OpenSession(r.Context(), userID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.endHeldSession(r)
	s.sudoForConsent(r, state.Next, sess, freshAuth(claims, s.now()))
	http.SetCookie(w, api.SessionCookieFor(sess))
	redirect(w, r, state.Next, http.StatusSeeOther)
}

var errNoUser = errors.New("no user is linked to the account")

func (s *Site) signedInUser(ctx context.Context, p *store.OIDCProvider, claims oidc.Claims) (int64, string) {
	who := []any{"provider", p.Name, "sub", claims.Subject()}
	if e, _ := claims["email"].(string); e != "" {
		who = []any{"provider", p.Name, "email", e}
	}
	refuse := func(why, says string) (int64, string) {
		slog.Warn("web: a sign-in was refused", append(who, "why", why)...)
		return 0, says
	}
	if !api.ProviderRules(p).Allow(claims) {
		return refuse("the provider's rules let no claim of the account in", "This "+p.Label+" account may not sign in here.")
	}
	userID, err := s.userOf(ctx, p, claims)
	switch {
	case errors.Is(err, errNoUser):
		return refuse(err.Error(), "No kipp user is linked to this account. Ask an admin.")
	case err != nil:
		return refuse(err.Error(), "The sign-in could not be recorded. Try again.")
	}
	s.adminByEmail(ctx, p, userID, claims)
	return userID, ""
}

func (s *Site) userOf(ctx context.Context, p *store.OIDCProvider, claims oidc.Claims) (int64, error) {
	lastEmail, _ := claims["email"].(string)
	id, err := s.st.Identity(ctx, p.Name, claims.Subject())
	if err == nil {
		return id.UserID, s.st.RecordIdentitySignIn(ctx, id.ID, lastEmail, claims, s.now())
	}
	if !errors.Is(err, store.ErrNotFound) {
		return 0, err
	}
	if email, verified := oidc.VerifiedEmail(claims); verified {
		id, err := s.st.UsePendingLink(ctx, p.Name, email, claims.Subject(), claims, s.now())
		if err == nil {
			s.recordLinked(ctx, p.Name, id)
			return id.UserID, nil
		}
		if !errors.Is(err, store.ErrNotFound) {
			return 0, err
		}
	}
	if !p.CreateUsers {
		return 0, errNoUser
	}
	preferred, _ := claims["preferred_username"].(string)
	base := auth.NewUserName(lastEmail, preferred, p.Name)
	id, made, err := s.st.CreateUserWithIdentity(ctx, func(n int) string { return auth.NumberedName(base, n) }, p.Name, claims.Subject(), lastEmail, claims, s.now())
	if err != nil {
		return 0, err
	}
	if made != nil {
		s.api.Service().Record(ctx, store.KeptByKipp, "user.add", made.Name, "user, made by a sign-in through "+p.Name)
	}
	return id.UserID, nil
}

func (s *Site) adminByEmail(ctx context.Context, p *store.OIDCProvider, userID int64, claims oidc.Claims) {
	email, verified := oidc.VerifiedEmail(claims)
	if !verified || !slices.ContainsFunc(p.AdminEmails, func(e string) bool { return strings.EqualFold(e, email) }) {
		return
	}
	u, err := s.st.UserByID(ctx, userID)
	if err == nil && !u.Admin {
		err = s.st.SetAdmin(ctx, userID, true)
		if err == nil {
			s.api.Service().Record(ctx, store.KeptByKipp, "user.admin", u.Name, "on, by a sign-in through "+p.Name)
		}
	}
	if err != nil {
		slog.Warn("web: a sign-in by an admin email did not make its user an admin", "provider", p.Name, "email", email, "err", err)
	}
}

func (s *Site) recordLinked(ctx context.Context, provider string, id *store.Identity) {
	u, err := s.st.UserByID(ctx, id.UserID)
	if err != nil {
		slog.Warn("web: the user of a linked identity was not read", "err", err)
		return
	}
	s.api.Service().Record(ctx, store.KeptByKipp, "identity.link", u.Name, provider+" "+id.Email)
}

func (s *Site) signInRefused(w http.ResponseWriter, r *http.Request, code int, next, msg string) {
	s.render(w, r, "login", code, page{Title: "Log in", Error: msg, Data: s.loginData(r, next, "")})
}

func clearStateCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: signInCookie, Path: "/", MaxAge: -1, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
}

func (s *Site) stateCookie(st signInState) *http.Cookie {
	payload, err := json.Marshal(st)
	if err != nil {
		panic(err)
	}
	value := base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(s.stateMAC(payload))
	return &http.Cookie{Name: signInCookie, Value: value, Path: "/", MaxAge: int(signInFor / time.Second), Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode}
}

func (s *Site) stateMAC(payload []byte) []byte {
	m := hmac.New(sha256.New, s.signin.Key)
	m.Write([]byte("kipp sign-in state\x00"))
	m.Write(payload)
	return m.Sum(nil)
}

func (s *Site) readState(r *http.Request) (signInState, bool) {
	var st signInState
	c, err := r.Cookie(signInCookie)
	if err != nil {
		return st, false
	}
	data, sig, ok := strings.Cut(c.Value, ".")
	if !ok {
		return st, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(data)
	if err != nil {
		return st, false
	}
	mac, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(mac, s.stateMAC(payload)) {
		return st, false
	}
	if err := json.Unmarshal(payload, &st); err != nil {
		return st, false
	}
	age := s.now().Sub(time.Unix(st.At, 0))
	return st, age >= 0 && age <= signInFor
}
