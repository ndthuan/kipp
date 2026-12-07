package cli

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/ndthuan/kipp/internal/api"
	"github.com/ndthuan/kipp/internal/oidc"
	"github.com/ndthuan/kipp/internal/secretbox"
	"github.com/ndthuan/kipp/internal/store"
)

const authUsage = `auth add <name> --issuer <url> --client-id <id> [--label <text>] [--allow-email <e>]... [--allow-domain <d>]...
                [--allow-claim <name=value>]... [--admin-email <e>]... [--create-users] [--no-check] --data <dir>
       kipp auth set <name> [the flags of add] [--yes] --data <dir>
       kipp auth secret <name> --data <dir>
       kipp auth list --data <dir>
       kipp auth remove <name> [--yes] --data <dir>

An OpenID Connect provider people may sign in through. add and secret read the client secret from the
first line of stdin. A provider needs at least one allow rule; a sign-in passes when any one matches.
A list flag given to set replaces that list, and given empty, empties it. A set or remove that takes
sign-in from someone names them and changes nothing without --yes.`

type authFlags struct {
	data, issuer, clientID, label string
	lists                         map[string][]string
	createUsers, noCheck, yes     bool
	given                         map[string]bool
	stdin                         io.Reader
	stdout                        io.Writer
}

func cmdAuth(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := newFlags(authUsage, stderr)
	af := &authFlags{stdin: stdin, stdout: stdout, lists: map[string][]string{}}
	data := fs.String("data", "", "the server's data `directory` (required)")
	fs.StringVar(&af.issuer, "issuer", "", "the provider's issuer `URL`: https://, or http:// on this machine")
	fs.StringVar(&af.clientID, "client-id", "", "the client `id` kipp has at the provider")
	fs.StringVar(&af.label, "label", "", "what the button says after \"Sign in with\" (default the name)")
	af.listFlag(fs, "allow-email", "let this verified email `address` sign in; repeatable")
	af.listFlag(fs, "allow-domain", "let every verified email at this `domain` sign in; repeatable")
	af.listFlag(fs, "allow-claim", "let an id_token whose claim `name=value` holds sign in; repeatable")
	af.listFlag(fs, "admin-email", "make the user of this verified email `address` an admin at sign-in; repeatable")
	fs.BoolVar(&af.createUsers, "create-users", false, "make a new user for someone the rules let in whom no user is linked to")
	fs.BoolVar(&af.noCheck, "no-check", false, "do not read the issuer's discovery document")
	fs.BoolVar(&af.yes, "yes", false, "set, remove: go on when the change takes sign-in from someone")
	positional, err := parseArgs(fs, args)
	if err != nil {
		return exitFor(err)
	}
	af.given = given(fs)
	af.data = *data
	return onStore("auth", *data, fs.Usage, stderr, af.action(positional))
}

func (af *authFlags) listFlag(fs *flag.FlagSet, name, usage string) {
	fs.Func(name, usage, func(v string) error {
		if v != "" {
			af.lists[name] = append(af.lists[name], v)
		}
		return nil
	})
}

func (af *authFlags) action(args []string) action {
	switch {
	case len(args) == 2 && args[0] == "add":
		return func(ctx context.Context, st *store.Store) error { return af.add(ctx, st, args[1]) }
	case len(args) == 2 && args[0] == "set":
		return func(ctx context.Context, st *store.Store) error { return af.set(ctx, st, args[1]) }
	case len(args) == 2 && args[0] == "secret":
		return func(ctx context.Context, st *store.Store) error { return af.secret(ctx, st, args[1]) }
	case len(args) == 1 && args[0] == "list":
		return func(ctx context.Context, st *store.Store) error { return authList(ctx, st, af.stdout) }
	case len(args) == 2 && args[0] == "remove":
		return func(ctx context.Context, st *store.Store) error { return af.remove(ctx, st, args[1]) }
	}
	return nil
}

func (af *authFlags) add(ctx context.Context, st *store.Store, name string) error {
	taken := refused("a provider called " + name + " is there already: kipp auth set changes it")
	if _, err := st.OIDCProvider(ctx, name); err == nil {
		return taken
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	p := &store.OIDCProvider{Name: name}
	if err := af.apply(ctx, p); err != nil {
		return err
	}
	sealed, err := af.sealedSecret(ctx, st, name)
	if err != nil {
		return err
	}
	p.Secret = sealed
	if err := st.AddOIDCProvider(ctx, *p); errors.Is(err, store.ErrNameTaken) {
		return taken
	} else if err != nil {
		return err
	}
	say(af.stdout, "%s: added", name)
	return record(ctx, st, "auth.add", name, api.OIDCProviderDetail(p))
}

func (af *authFlags) set(ctx context.Context, st *store.Store, name string) error {
	p, err := findProvider(ctx, st, name)
	if err != nil {
		return err
	}
	if err := af.apply(ctx, p); err != nil {
		return err
	}
	change := api.AccessChange{Provider: name, Rules: api.ProviderRules(p)}
	return takeAccess(ctx, st, change, af.yes, af.stdout, func() error {
		if err := st.UpdateOIDCProvider(ctx, *p); errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("no provider called %s", name)
		} else if err != nil {
			return err
		}
		say(af.stdout, "%s: changed", name)
		return record(ctx, st, "auth.set", name, api.OIDCProviderDetail(p))
	})
}

func takeAccess(ctx context.Context, st *store.Store, c api.AccessChange, yes bool, stdout io.Writer, change func() error) error {
	losses, done, err := api.ChangeAccess(ctx, st, c, yes, change, func(action, target, detail string) error {
		return record(ctx, st, action, target, detail)
	})
	if err != nil || done {
		return err
	}
	for _, l := range losses {
		say(stdout, "%s", l.Says(c.Provider))
	}
	return refused("this takes sign-in from the users above, and nothing was changed: run it again with --yes to go on")
}

func (af *authFlags) secret(ctx context.Context, st *store.Store, name string) error {
	if _, err := findProvider(ctx, st, name); err != nil {
		return err
	}
	sealed, err := af.sealedSecret(ctx, st, name)
	if err != nil {
		return err
	}
	if err := st.SetOIDCProviderSecret(ctx, name, sealed); errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("no provider called %s", name)
	} else if err != nil {
		return err
	}
	say(af.stdout, "%s: secret set", name)
	return record(ctx, st, "auth.secret", name, "")
}

func findProvider(ctx context.Context, st *store.Store, name string) (*store.OIDCProvider, error) {
	p, err := st.OIDCProvider(ctx, name)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("no provider called %s", name)
	}
	return p, err
}

func (af *authFlags) apply(ctx context.Context, p *store.OIDCProvider) error {
	if af.given["issuer"] {
		p.Issuer = af.issuer
	}
	if af.given["client-id"] {
		p.ClientID = af.clientID
	}
	if af.given["label"] {
		p.Label = af.label
	}
	if p.Label == "" {
		p.Label = p.Name
	}
	for flag, dst := range map[string]*[]string{"allow-email": &p.AllowEmails, "allow-domain": &p.AllowDomains, "allow-claim": &p.AllowClaims, "admin-email": &p.AdminEmails} {
		if af.given[flag] {
			*dst = af.lists[flag]
		}
	}
	if af.given["create-users"] {
		p.CreateUsers = af.createUsers
	}
	if err := checkProvider(p); err != nil {
		return err
	}
	if !af.given["issuer"] || af.noCheck {
		return nil
	}
	if _, err := oidc.Discover(ctx, nil, p.Issuer); err != nil {
		return refused("--issuer: " + err.Error() + " (--no-check skips this check)")
	}
	return nil
}

func checkProvider(p *store.OIDCProvider) error {
	var pe *api.ProviderError
	if err := api.CheckProvider(p); errors.As(err, &pe) {
		return refused(flagSays(pe))
	} else if err != nil {
		return err
	}
	return nil
}

func flagSays(e *api.ProviderError) string {
	switch e.Field {
	case api.FieldName:
		return e.Problem
	case api.FieldRules:
		return "a provider needs at least one --allow-email, --allow-domain or --allow-claim: with none, nobody could sign in"
	}
	return "--" + e.Field + " " + e.Problem
}

func (af *authFlags) sealedSecret(ctx context.Context, st *store.Store, name string) ([]byte, error) {
	line, err := bufio.NewReader(io.LimitReader(af.stdin, api.MaxClientSecret+1)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	line = strings.TrimRight(line, "\r\n")
	switch {
	case line == "":
		return nil, refused("no client secret on stdin")
	case len(line) > api.MaxClientSecret:
		return nil, refused(fmt.Sprintf("the client secret is longer than %d bytes", api.MaxClientSecret))
	}
	key, err := sealingKey(ctx, st, af.data)
	if err != nil {
		return nil, err
	}
	return secretbox.Seal(key, oidc.SecretName(name), []byte(line))
}

func authList(ctx context.Context, st *store.Store, stdout io.Writer) error {
	ps, err := st.OIDCProviders(ctx)
	if err != nil {
		return err
	}
	for _, p := range ps {
		say(stdout, "%s  %s", p.Name, p.Label)
		field := func(name, value string) { say(stdout, "  %-12s  %s", name, value) }
		field("issuer", p.Issuer)
		field("client id", p.ClientID)
		for _, l := range []struct {
			name string
			list []string
		}{{"allow email", p.AllowEmails}, {"allow domain", p.AllowDomains}, {"allow claim", p.AllowClaims}, {"admin email", p.AdminEmails}} {
			if len(l.list) > 0 {
				field(l.name, strings.Join(l.list, ", "))
			}
		}
		state := "off"
		if p.CreateUsers {
			state = "on"
		}
		field("create users", state)
	}
	return nil
}

func (af *authFlags) remove(ctx context.Context, st *store.Store, name string) error {
	if _, err := findProvider(ctx, st, name); err != nil {
		return err
	}
	return takeAccess(ctx, st, api.AccessChange{Provider: name, Removed: true}, af.yes, af.stdout, func() error {
		if err := st.DeleteOIDCProvider(ctx, name); errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("no provider called %s", name)
		} else if err != nil {
			return err
		}
		say(af.stdout, "%s: removed", name)
		return record(ctx, st, "auth.remove", name, "")
	})
}
