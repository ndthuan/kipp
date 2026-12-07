package auth

import (
	"strings"
	"testing"
)

func TestANewUsersNameComesFromTheirEmailThenTheirUsernameThenTheProvider(t *testing.T) {
	long := strings.Repeat("a", 70)
	for what, c := range map[string]struct {
		email, preferred, provider, want string
	}{
		"a plain address":                   {"ann@id.example", "x", "p", "ann"},
		"upper case and outside the rule":   {"Ann.O'Brien+ci@id.example", "", "p", "ann.o-brien-ci"},
		"longer than 64":                    {long + "@id.example", "", "p", strings.Repeat("a", 64)},
		"a local part starting with . or _": {"._ann@id.example", "", "p", "ann"},
		"all symbols":                       {"+++@id.example", "", "p", "user"},
		"kipp's own name":                   {"kipp@id.example", "", "p", "user"},
		"no email":                          {"", "Ann Lee", "p", "ann-lee"},
		"no email and no username":          {"", "", "some-id", "some-id"},
		"vowel marks":                       {"trần@id.example", "", "p", "tr-n"},
	} {
		if got := NewUserName(c.email, c.preferred, c.provider); got != c.want {
			t.Errorf("%s: got %q, want %q", what, got, c.want)
		}
	}
}

func TestATakenNameGetsASuffixWithinSixtyFourCharacters(t *testing.T) {
	long := strings.Repeat("a", 64)
	for _, c := range []struct {
		base string
		n    int
		want string
	}{
		{"ann", 1, "ann"},
		{"ann", 2, "ann-2"},
		{"ann", 3, "ann-3"},
		{long, 2, strings.Repeat("a", 62) + "-2"},
		{long, 10, strings.Repeat("a", 61) + "-10"},
	} {
		if got := NumberedName(c.base, c.n); got != c.want || len(got) > 64 {
			t.Errorf("%s #%d: got %q, want %q", c.base, c.n, got, c.want)
		}
	}
}
