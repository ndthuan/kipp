package config

import (
	"strings"
	"testing"
)

func TestWithDisabledChangesOnlyTheDisabledLine(t *testing.T) {
	cases := []struct {
		about, text string
		on          bool
		want        string
	}{
		{"disabling adds the line after the name", "# keep me\nname: smoke\nstages:\n  s: {run: 'true'}  # and me\n", true,
			"# keep me\nname: smoke\ndisabled: true\nstages:\n  s: {run: 'true'}  # and me\n"},
		{"enabling removes the line", "name: smoke\ndisabled: true\nstages:\n  s:\n    run: |\n      echo a\n", false,
			"name: smoke\nstages:\n  s:\n    run: |\n      echo a\n"},
		{"disabling a job set to false turns the line", "name: smoke\nstages:\n  s: {run: 'true'}\ndisabled: false\n", true,
			"name: smoke\nstages:\n  s: {run: 'true'}\ndisabled: true\n"},
		{"enabling a job set to false leaves it", "name: smoke\ndisabled: false\nstages:\n  s: {run: 'true'}\n", false,
			"name: smoke\ndisabled: false\nstages:\n  s: {run: 'true'}\n"},
		{"disabling a disabled job leaves it", "name: smoke\ndisabled: true\nstages:\n  s: {run: 'true'}\n", true,
			"name: smoke\ndisabled: true\nstages:\n  s: {run: 'true'}\n"},
		{"enabling an enabled job leaves it", "name: smoke\nstages:\n  s: {run: 'true'}\n", false,
			"name: smoke\nstages:\n  s: {run: 'true'}\n"},
		{"a document marker stays", "---\nname: smoke\nstages:\n  s: {run: 'true'}\n", true,
			"---\nname: smoke\ndisabled: true\nstages:\n  s: {run: 'true'}\n"},
		{"a text with no last line end", "name: smoke\nstages:\n  s: {run: 'true'}\ndisabled: true", false,
			"name: smoke\nstages:\n  s: {run: 'true'}\n"},
	}
	for _, c := range cases {
		got, err := WithDisabled([]byte(c.text), c.on)
		if err != nil {
			t.Fatalf("%s: %v", c.about, err)
		}
		if string(got) != c.want {
			t.Errorf("%s:\ngot  %q\nwant %q", c.about, got, c.want)
		}
	}
}

func TestWithDisabledRefusesWhatItCannotChangeLineByLine(t *testing.T) {
	for about, text := range map[string]string{
		"not YAML":          "name: [\n",
		"not a mapping":     "- name: smoke\n",
		"a flow mapping":    "{name: smoke, stages: {s: {run: 'true'}}}\n",
		"a value below":     "name: smoke\ndisabled:\n  true\nstages:\n  s: {run: 'true'}\n",
		"a name below":      "name:\n  smoke\nstages:\n  s: {run: 'true'}\n",
		"no name to follow": "stages:\n  s: {run: 'true'}\n",
	} {
		if _, err := WithDisabled([]byte(text), !strings.Contains(text, "disabled")); err == nil {
			t.Errorf("%s: no error", about)
		}
	}
}
