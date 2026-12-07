package auth

import (
	"strconv"
	"strings"
)

// NewUserName is the name of a user a sign-in makes: the local part of
// email, else preferred, else the provider's name, in lower case with
// every character a name cannot have turned to a dash, cut to 64, and the
// leading characters that are no letter or digit dropped. What is left
// empty, or a name no user may have, is "user".
func NewUserName(email, preferred, provider string) string {
	source := provider
	switch {
	case email != "":
		source, _, _ = strings.Cut(email, "@")
	case preferred != "":
		source = preferred
	}
	name := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			return r
		}
		return '-'
	}, strings.ToLower(source))
	if len(name) > maxUserName {
		name = name[:maxUserName]
	}
	name = strings.TrimLeft(name, ".-_")
	if CheckUserName(name) != nil {
		return "user"
	}
	return name
}

// NumberedName is the n-th name to try for base: base itself, then
// base-2, base-3 and on, base cut so the whole stays within 64.
func NumberedName(base string, n int) string {
	if n <= 1 {
		return base
	}
	suffix := "-" + strconv.Itoa(n)
	if len(base)+len(suffix) > maxUserName {
		base = base[:maxUserName-len(suffix)]
	}
	return base + suffix
}
