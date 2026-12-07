package web

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/ndthuan/kipp/internal/api"
	"github.com/ndthuan/kipp/internal/store"
)

const (
	signInHere          = "/admin/sign-in"
	addProviderRoute    = "POST /admin/sign-in"
	changeProviderRoute = "POST /admin/sign-in/{name}"
	rekeyProviderRoute  = "POST /admin/sign-in/{name}/secret"
	removeProviderRoute = "POST /admin/sign-in/{name}/remove"
	linkRoute           = "POST /admin/users/{name}/links"
	unlinkRoute         = "POST /admin/users/{name}/links/{provider}/remove"
)

var providerFields = []string{"label", "issuer", "client_id", "allow_email", "allow_domain", "allow_claim", "admin_email", "create_users", "no_check"}

var providerFieldLabels = map[string]string{
	api.FieldIssuer: "Issuer", api.FieldClientID: "Client id", api.FieldLabel: "Label", api.FieldSecret: "Client secret",
	api.FieldAllowEmail: "Allowed emails:", api.FieldAllowDomain: "Allowed domains:", api.FieldAllowClaim: "Allowed claims:", api.FieldAdminEmail: "Admin emails:",
}

func (s *Site) signInAdminRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+signInHere, s.withUser(s.signInPage))
	mux.HandleFunc(addProviderRoute, s.withUser(s.oneTime(s.addProvider)))
	mux.HandleFunc(changeProviderRoute, s.withUser(s.changeProvider))
	mux.HandleFunc(rekeyProviderRoute, s.withUser(s.setProviderSecret))
	mux.HandleFunc("GET /admin/sign-in/{name}/remove", s.withUser(s.confirmRemoveProvider))
	mux.HandleFunc(removeProviderRoute, s.withUser(s.removeProvider))
	mux.HandleFunc(linkRoute, s.withUser(s.link))
	mux.HandleFunc(unlinkRoute, s.withUser(s.unlink))
}

type providerView struct {
	api.SignInProvider
	RedirectURI string
}

type signInData struct {
	Providers []*providerView
	Offered   bool
	Notice    string
}

func (s *Site) signInPage(w http.ResponseWriter, r *http.Request, u *store.User) {
	s.showSignIn(w, r, u, http.StatusOK, fillOf(r, addProviderRoute, changeProviderRoute, rekeyProviderRoute))
}

func (s *Site) showSignIn(w http.ResponseWriter, r *http.Request, u *store.User, code int, fill filled) {
	all, err := s.api.Service().SignInProviders(r.Context(), u)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d := signInData{Offered: s.signin != nil}
	for _, p := range all {
		v := &providerView{SignInProvider: p}
		if d.Offered {
			v.RedirectURI = s.redirectURI(p.Name)
		}
		d.Providers = append(d.Providers, v)
	}
	if code == http.StatusOK {
		d.Notice = noticeOf(r)
	}
	s.render(w, r, "signin", code, page{Title: "Sign-in", Here: signInHere, Data: d, Fill: fill, oneTime: true})
}

func listOf(form url.Values, field string) []string {
	var out []string
	for _, v := range form[field] {
		for line := range strings.Lines(v) {
			if line = strings.TrimSpace(line); line != "" && !slices.Contains(out, line) {
				out = append(out, line)
			}
		}
	}
	return out
}

func providerInput(name string, form url.Values) api.ProviderInput {
	return api.ProviderInput{
		Name: name, Label: strings.TrimSpace(form.Get("label")), Issuer: strings.TrimSpace(form.Get("issuer")), ClientID: strings.TrimSpace(form.Get("client_id")),
		AllowEmails: listOf(form, "allow_email"), AllowDomains: listOf(form, "allow_domain"), AllowClaims: listOf(form, "allow_claim"), AdminEmails: listOf(form, "admin_email"),
		CreateUsers: form.Get("create_users") == "on", NoCheck: form.Get("no_check") == "on",
	}
}

func providerSays(err error) string {
	var pe *api.ProviderError
	if !errors.As(err, &pe) {
		return plainly(err)
	}
	switch pe.Field {
	case api.FieldName:
		return pe.Problem + "."
	case api.FieldRules:
		return "A provider needs at least one allowed email, domain or claim: with none, nobody could sign in."
	}
	return providerFieldLabels[pe.Field] + " " + pe.Problem + "."
}

func (s *Site) addProvider(w http.ResponseWriter, r *http.Request, u *store.User) {
	name := strings.TrimSpace(r.PostFormValue("name"))
	err := s.api.Service().AddSignInProvider(r.Context(), u, api.SessionFrom(r.Context()), providerInput(name, r.PostForm), r.PostFormValue("secret"))
	if err != nil {
		s.refusedAs(w, r, err, func(code int, _ string) {
			s.showSignIn(w, r, u, code, filledAs(addProviderRoute, r.PostForm, "").saying(providerSays(err)))
		})
		return
	}
	done(w, r, signInHere, "provider-added")
}

func (s *Site) changeProvider(w http.ResponseWriter, r *http.Request, u *store.User) {
	name := r.PathValue("name")
	losses, made, err := s.api.Service().ChangeSignInProvider(r.Context(), u, api.SessionFrom(r.Context()), providerInput(name, r.PostForm), confirmed(r))
	switch {
	case err != nil:
		s.refusedAs(w, r, err, func(code int, _ string) {
			s.showSignIn(w, r, u, code, filledAs(changeProviderRoute, r.PostForm, name).saying(providerSays(err)))
		})
	case !made:
		s.confirmLoss(w, r, signInHere, losses, confirmData{
			Heading: "Change " + name + " and take sign-in from " + whoOf(losses) + "?",
			Button:  "Change " + name, Back: signInHere, Hidden: carriedFields(r.PostForm, providerFields),
		}, name)
	default:
		done(w, r, signInHere, "provider-changed")
	}
}

func confirmed(r *http.Request) bool { return r.PostFormValue("confirmed") == "1" }

func carriedFields(form url.Values, fields []string) []hiddenField {
	var out []hiddenField
	for _, f := range fields {
		for _, v := range form[f] {
			out = append(out, hiddenField{f, v})
		}
	}
	return out
}

func whoOf(losses []api.AccessLoss) string {
	names := make([]string, len(losses))
	for i, l := range losses {
		names[i] = l.User.Name
	}
	return strings.Join(names, ", ")
}

func lossLines(losses []api.AccessLoss, provider string) []string {
	lines := make([]string, 0, len(losses)+1)
	for _, l := range losses {
		lines = append(lines, l.Says(provider)+".")
	}
	return append(lines, "Nothing is changed until you confirm.")
}

func (s *Site) confirmLoss(w http.ResponseWriter, r *http.Request, here string, losses []api.AccessLoss, d confirmData, provider string) {
	d.Lines = append(d.Lines, lossLines(losses, provider)...)
	d.Hidden = append(d.Hidden, hiddenField{"confirmed", "1"})
	s.confirm(w, r, here, d)
}

func (s *Site) setProviderSecret(w http.ResponseWriter, r *http.Request, u *store.User) {
	name := r.PathValue("name")
	err := s.api.Service().SetSignInProviderSecret(r.Context(), u, api.SessionFrom(r.Context()), name, r.PostFormValue("secret"))
	if err != nil {
		s.refusedAs(w, r, err, func(code int, _ string) {
			s.showSignIn(w, r, u, code, filledAs(rekeyProviderRoute, nil, name).saying(providerSays(err)))
		})
		return
	}
	done(w, r, signInHere, "provider-rekeyed")
}

func (s *Site) confirmRemoveProvider(w http.ResponseWriter, r *http.Request, u *store.User) {
	name := r.PathValue("name")
	losses, err := s.api.Service().LosingSignIn(r.Context(), u, name, "")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d := confirmData{
		Heading: "Remove the sign-in provider " + name + "?",
		Lines:   []string{"Its identities and pending links go with it, and nobody signs in through it any more."},
		Button:  "Remove " + name, Back: signInHere,
	}
	if len(losses) == 0 {
		d.Lines = append(d.Lines, "Nobody loses sign-in by it: every user linked to it has another way in.")
	}
	s.confirmLoss(w, r, signInHere, losses, d, name)
}

func (s *Site) removeProvider(w http.ResponseWriter, r *http.Request, u *store.User) {
	name := r.PathValue("name")
	if !confirmed(r) {
		s.confirmRemoveProvider(w, r, u)
		return
	}
	if _, _, err := s.api.Service().RemoveSignInProvider(r.Context(), u, api.SessionFrom(r.Context()), name, true); err != nil {
		s.fail(w, r, err)
		return
	}
	done(w, r, signInHere, "provider-removed")
}

func (s *Site) link(w http.ResponseWriter, r *http.Request, u *store.User) {
	name := r.PathValue("name")
	err := s.api.Service().LinkUser(r.Context(), u, api.SessionFrom(r.Context()), name, r.PostFormValue("provider"), strings.TrimSpace(r.PostFormValue("email")))
	if err != nil {
		s.refusedAs(w, r, err, func(code int, msg string) {
			s.showUser(w, r, u, name, code, nil, filledAs(linkRoute, r.PostForm, "").saying(msg))
		})
		return
	}
	done(w, r, userPath(name), "linked")
}

func (s *Site) unlink(w http.ResponseWriter, r *http.Request, u *store.User) {
	name, provider := r.PathValue("name"), r.PathValue("provider")
	losses, made, err := s.api.Service().UnlinkUser(r.Context(), u, api.SessionFrom(r.Context()), name, provider, confirmed(r))
	switch {
	case err != nil:
		s.fail(w, r, err)
	case !made:
		s.confirmLoss(w, r, "/admin/users", losses, confirmData{Heading: "Unlink " + name + " from " + provider + "?", Button: "Unlink " + name, Back: userPath(name)}, provider)
	default:
		done(w, r, userPath(name), "unlinked")
	}
}

type signInRow struct {
	Provider, Label, Email string
	LastLoginAt            *time.Time
	Pending                bool
}

func (s *Site) signInRows(r *http.Request, ins *api.SignIns) ([]signInRow, error) {
	ps, err := s.st.OIDCProviders(r.Context())
	if err != nil {
		return nil, err
	}
	label := map[string]string{}
	for _, p := range ps {
		label[p.Name] = p.Label
	}
	rows := make([]signInRow, 0, len(ins.Identities)+len(ins.Pending))
	for _, id := range ins.Identities {
		rows = append(rows, signInRow{Provider: id.Provider, Label: label[id.Provider], Email: id.Email, LastLoginAt: id.LastLoginAt})
	}
	for _, l := range ins.Pending {
		rows = append(rows, signInRow{Provider: l.Provider, Label: label[l.Provider], Email: l.Email, Pending: true})
	}
	return rows, nil
}

func (s *Site) userLinks(r *http.Request, u *store.User, name string) ([]signInRow, []api.SignInProvider, error) {
	svc := s.api.Service()
	ins, err := svc.UserSignIns(r.Context(), u, name)
	if err != nil {
		return nil, nil, err
	}
	rows, err := s.signInRows(r, ins)
	if err != nil {
		return nil, nil, err
	}
	providers, err := svc.SignInProviders(r.Context(), u)
	return rows, providers, err
}

type providerEntryData struct {
	ID, Label, Issuer, ClientID string
	Lists                       []listField
	CreateUsers, NoCheck        bool
}

type listField struct {
	Field, Label, Help, Item string
	Values                   []string
}

func providerEntry(form, id string, p *providerView, fill filled) providerEntryData {
	var have api.SignInProvider
	if p != nil {
		have = p.SignInProvider
	}
	d := providerEntryData{ID: "edit-" + id, Label: have.Label, Issuer: have.Issuer, ClientID: have.ClientID, CreateUsers: have.CreateUsers}
	lists := map[string][]string{"allow_email": have.AllowEmails, "allow_domain": have.AllowDomains, "allow_claim": have.AllowClaims, "admin_email": have.AdminEmails}
	if p == nil {
		d.ID = id
	}
	if fill.Is(form) && (p == nil || fill.IsRow(form, id)) {
		d.Label, d.Issuer, d.ClientID = fill.Value(form, "label"), fill.Value(form, "issuer"), fill.Value(form, "client_id")
		d.CreateUsers, d.NoCheck = fill.Value(form, "create_users") == "on", fill.Value(form, "no_check") == "on"
		for field := range lists {
			lists[field] = listOf(fill.values, field)
		}
	}
	d.Lists = []listField{
		{"allow_email", "Allowed emails", "Each email the provider verified that may sign in, one a line.", "an email", lists["allow_email"]},
		{"allow_domain", "Allowed domains", "Each domain whose verified emails may sign in, one a line, as example.com.", "a domain", lists["allow_domain"]},
		{"allow_claim", "Allowed claims", "Each claim of the id_token that lets one in, one a line, as name=value: groups=ci holds for a groups list that has ci.", "a claim", lists["allow_claim"]},
		{"admin_email", "Admin emails", "The user who signs in with one of these verified emails is made an admin, one a line.", "an email", lists["admin_email"]},
	}
	return d
}

func listText(values []string) string { return strings.Join(values, "\n") }
