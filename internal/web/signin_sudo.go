package web

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/ndthuan/kipp/internal/api"
	"github.com/ndthuan/kipp/internal/oidc"
	"github.com/ndthuan/kipp/internal/store"
)

const freshFor = 5 * time.Minute

func (s *Site) sudoSignInRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /sudo/oidc/{provider}", s.withUser(s.startSudoSignIn))
	mux.HandleFunc("GET /login/oidc/{provider}/callback", s.withUser(s.sudoCallback))
}

func freshAuth(claims oidc.Claims, now time.Time) bool {
	at, ok := claims.AuthTime()
	return ok && now.Sub(at) <= freshFor && at.Sub(now) <= time.Minute
}

func sessionMark(id string) string {
	sum := sha256.Sum256([]byte("kipp sign-in session\x00" + id))
	return hex.EncodeToString(sum[:])
}

func (s *Site) sudoProviders(ctx context.Context, u *store.User) ([]providerButton, []string) {
	if s.signin == nil {
		return nil, nil
	}
	ids, err := s.st.UserIdentities(ctx, u.ID)
	if err != nil {
		slog.Warn("web: the identities of a user asked for sudo were not read", "err", err)
		return nil, nil
	}
	var buttons []providerButton
	var origins []string
	for _, id := range ids {
		if slices.ContainsFunc(buttons, func(b providerButton) bool { return b.Name == id.Provider }) {
			continue
		}
		p, err := s.st.OIDCProvider(ctx, id.Provider)
		if err != nil {
			continue
		}
		buttons = append(buttons, providerButton{Name: p.Name, Label: p.Label})
		if doc, err := s.signin.Client.Discovery(ctx, p.Issuer); err == nil {
			if source := formAction(doc.AuthorizationEndpoint); source != "'self'" {
				origins = append(origins, source[len("'self' "):])
			}
		}
	}
	return buttons, origins
}

func (s *Site) startSudoSignIn(w http.ResponseWriter, r *http.Request, u *store.User) {
	p, op, ok := s.signInProvider(w, r)
	if !ok {
		return
	}
	form := url.Values{}
	for k, vs := range r.PostForm {
		if k != "csrf" {
			form[k] = slices.Clone(vs)
		}
	}
	d := sudoFor(form.Get("action"), form.Get("about"))
	d.Next = localPath(form.Get("next"))
	d.Carry = carryOf(d.Action, form, carryPrefix)
	if !s.holdsIdentity(r.Context(), u, p.Name) {
		s.renderSudo(w, r, http.StatusForbidden, "No account of yours at "+p.Label+" is linked here.", d)
		return
	}
	if len(form.Encode()) > api.MaxBody {
		s.errorPage(w, r, http.StatusRequestEntityTooLarge, "Too large", "The form is too large to keep while you sign in.")
		return
	}
	state := signInState{Provider: p.Name, Request: oidc.NewRequest(), Next: d.Next, At: s.now().Unix(),
		Sudo: true, Session: sessionMark(api.SessionFrom(r.Context()).ID)}
	to, err := s.signin.Client.AuthURL(r.Context(), op, s.redirectURI(p.Name), state.Request, url.Values{"max_age": {"0"}})
	if err != nil {
		slog.Warn("web: a sign-in for sudo could not start", "provider", p.Name, "err", err)
		s.renderSudo(w, r, http.StatusBadGateway, p.Label+" cannot be reached now. Try again later.", d)
		return
	}
	s.kept.put(state.State, u.ID, form)
	http.SetCookie(w, s.stateCookie(state))
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func (s *Site) holdsIdentity(ctx context.Context, u *store.User, provider string) bool {
	ids, err := s.st.UserIdentities(ctx, u.ID)
	return err == nil && slices.ContainsFunc(ids, func(id *store.Identity) bool { return id.Provider == provider })
}

func (s *Site) sudoCallback(w http.ResponseWriter, r *http.Request, u *store.User) {
	clearStateCookie(w)
	state, ok := s.readState(r)
	q := r.URL.Query()
	if !ok || !state.Sudo || state.Provider != r.PathValue("provider") || !hmac.Equal([]byte(q.Get("state")), []byte(state.State)) {
		s.renderSudo(w, r, http.StatusBadRequest, "That sign-in was not started here, or took longer than 10 minutes. Send the change again.", sudoFor("", ""))
		return
	}
	form, kept := s.kept.take(state.State, u.ID)
	d := sudoFor(form.Get("action"), form.Get("about"))
	d.Next = state.Next
	d.Carry = carryOf(d.Action, form, carryPrefix)
	sess := api.SessionFrom(r.Context())
	if state.Session != sessionMark(sess.ID) {
		s.renderSudo(w, r, http.StatusForbidden, "That sign-in was started in another session. Send the change again.", d)
		return
	}
	p, op, ok := s.signInProvider(w, r)
	if !ok {
		return
	}
	if why := s.confirmFresh(r, u, p, op, state); why != "" {
		s.renderSudo(w, r, http.StatusForbidden, why, d)
		return
	}
	until := s.now().Add(api.SudoFor)
	if err := s.st.SetSessionSudo(r.Context(), sess.ID, until); err != nil {
		s.fail(w, r, err)
		return
	}
	sess.SudoUntil = &until
	if !kept {
		redirect(w, r, state.Next, http.StatusSeeOther)
		return
	}
	s.afterSudo(w, r, u, d, form)
}

func (s *Site) confirmFresh(r *http.Request, u *store.User, p *store.OIDCProvider, op oidc.Provider, state signInState) string {
	refuse := func(why, says string) string {
		slog.Warn("web: a sign-in for sudo was refused", "provider", p.Name, "user", u.Name, "why", why)
		return says
	}
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		return refuse("the provider answered "+e, p.Label+" did not confirm it is you.")
	}
	claims, err := s.signin.Client.Redeem(r.Context(), op, s.redirectURI(p.Name), q.Get("code"), state.Request)
	if err != nil {
		return refuse(err.Error(), "The answer of "+p.Label+" could not be checked. Try again.")
	}
	id, err := s.st.Identity(r.Context(), p.Name, claims.Subject())
	switch {
	case errors.Is(err, store.ErrNotFound) || (err == nil && id.UserID != u.ID):
		return refuse("the account is not one of the user's", "That "+p.Label+" account is not yours here.")
	case err != nil:
		return refuse(err.Error(), "The sign-in could not be checked. Try again.")
	case !api.ProviderRules(p).Allow(claims):
		return refuse("the provider's rules let no claim of the account in", "This "+p.Label+" account may not sign in here.")
	case !freshAuth(claims, s.now()):
		return refuse("no auth_time of the last 5 minutes", p.Label+" did not confirm a fresh sign-in.")
	}
	lastEmail, _ := claims["email"].(string)
	if err := s.st.RecordIdentitySignIn(r.Context(), id.ID, lastEmail, claims, s.now()); err != nil {
		slog.Warn("web: a sign-in for sudo was not recorded", "err", err)
	}
	return ""
}
