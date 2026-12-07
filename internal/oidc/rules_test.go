package oidc

import "testing"

func TestASignInPassesWhenAnyOneRuleMatches(t *testing.T) {
	rules := Rules{
		Emails:  []string{"Ann@Id.Example"},
		Domains: []string{"team.example"},
		Claims:  []string{"hd=corp.example", "groups=ci-admins"},
	}
	for what, c := range map[string]struct {
		claims map[string]any
		want   bool
	}{
		"an exact email":                       {map[string]any{"email": "ann@id.example", "email_verified": true}, true},
		"an email in another case":             {map[string]any{"email": "ANN@ID.EXAMPLE", "email_verified": true}, true},
		"a domain":                             {map[string]any{"email": "bob@team.example", "email_verified": true}, true},
		"a domain in another case":             {map[string]any{"email": "bob@TEAM.Example", "email_verified": true}, true},
		"a subdomain is not the domain":        {map[string]any{"email": "bob@x.team.example", "email_verified": true}, false},
		"a scalar claim":                       {map[string]any{"hd": "corp.example"}, true},
		"a scalar claim in another case":       {map[string]any{"hd": "Corp.example"}, false},
		"a list claim that holds the value":    {map[string]any{"groups": []any{"dev", "ci-admins"}}, true},
		"a list claim without the value":       {map[string]any{"groups": []any{"dev"}}, false},
		"an unverified email":                  {map[string]any{"email": "ann@id.example", "email_verified": false}, false},
		"an email with no verified claim":      {map[string]any{"email": "bob@team.example"}, false},
		"a verified claim given as text":       {map[string]any{"email": "bob@team.example", "email_verified": "true"}, true},
		"an unverified email, a matched claim": {map[string]any{"email": "eve@else.example", "groups": []any{"ci-admins"}}, true},
		"nothing matches":                      {map[string]any{"email": "eve@else.example", "email_verified": true, "hd": "else.example"}, false},
		"no claims":                            {map[string]any{}, false},
	} {
		if got := rules.Allow(c.claims); got != c.want {
			t.Errorf("%s: got %v, want %v", what, got, c.want)
		}
	}
}

func TestAClaimRuleComparesNumbersAndBooleansAsWritten(t *testing.T) {
	rules := Rules{Claims: []string{"level=3", "staff=true"}}
	if !rules.Allow(map[string]any{"level": float64(3)}) {
		t.Error("a number claim")
	}
	if !rules.Allow(map[string]any{"staff": true}) {
		t.Error("a boolean claim")
	}
	if rules.Allow(map[string]any{"level": float64(4), "staff": false}) {
		t.Error("other values")
	}
}

func TestNoRulesAllowNobody(t *testing.T) {
	if (Rules{}).Allow(map[string]any{"email": "ann@id.example", "email_verified": true}) {
		t.Fatal("a provider with no rule let someone in")
	}
	if !(Rules{}).Empty() || (Rules{Domains: []string{"id.example"}}).Empty() {
		t.Fatal("Empty")
	}
}

func holdsShape(t *testing.T, what string, check func(string) error, good, bad []string) {
	t.Helper()
	for _, s := range good {
		if err := check(s); err != nil {
			t.Errorf("%s %q: %v", what, s, err)
		}
	}
	for _, s := range bad {
		if check(s) == nil {
			t.Errorf("%q passed as %s", s, what)
		}
	}
}

func TestEachRuleIsCheckedForItsShape(t *testing.T) {
	holdsShape(t, "an email", CheckEmail,
		[]string{"ann@id.example", "a.b+c@sub.id.example"},
		[]string{"", "ann", "@id.example", "ann@", "ann@@id.example", "Ann <ann@id.example>", "ann @id.example", "ann@id_example"})
	holdsShape(t, "a domain", CheckDomain,
		[]string{"id.example", "Sub.Id-1.example", "localhost"},
		[]string{"", "@id.example", "id..example", ".id.example", "id.example.", "-id.example", "id example", "id_example"})
	holdsShape(t, "a claim rule", CheckClaim,
		[]string{"hd=corp.example", "groups=ci admins", "https://id.example/claims/role=admin", "x=a=b"},
		[]string{"", "hd", "=x", "hd=", "a b=c", "hd=line\nbreak"})
}

func TestAnIssuerIsHTTPSOrHTTPOnThisMachine(t *testing.T) {
	holdsShape(t, "an issuer", CheckIssuer,
		[]string{"https://id.example", "https://id.example/realms/ci", "http://127.0.0.1:8080", "http://localhost:9000/x", "http://[::1]:1"},
		[]string{"", "id.example", "http://id.example", "http://192.0.2.1", "ftp://id.example", "https://u:p@id.example", "https://id.example?x=1", "https://id.example#f", "https://"})
}
