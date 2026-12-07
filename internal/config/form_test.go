package config

import (
	"errors"
	"reflect"
	"testing"
)

const formText = `---
# a job
name: smoke
description: "Checks the build"  # shown on the page
group: backend
timeout: 1h
triggers:
  webhook: {repo: acme/app, branches: [main]}
  cron: "0 3 * * *"
# the stages
stages:
  lint: {run: echo lint}
  unit:
    run: |
      echo unit # not a comment
`

func TestFormOfReadsEachValueAsTheTextWritesIt(t *testing.T) {
	f, err := FormOf([]byte(formText))
	if err != nil {
		t.Fatal(err)
	}
	want := Form{Description: "Checks the build", Group: "backend", Cron: "0 3 * * *", Timeout: "1h", EditParams: true, EditEnv: true, EditSecrets: true, EditStages: true,
		Stages: []FormStage{{Was: "lint", Name: "lint", Run: "echo lint"}, {Was: "unit", Name: "unit", Run: "echo unit # not a comment\n"}}}
	if !reflect.DeepEqual(f, want) {
		t.Fatalf("got %+v, want %+v", f, want)
	}
	f, err = FormOf([]byte("name: x\ndisabled: true\nconcurrency: drop\ntriggers:\nstages:\n  s: {run: 'true'}\n"))
	if err != nil || !reflect.DeepEqual(f, Form{Disabled: true, Concurrency: "drop", EditParams: true, EditEnv: true, EditSecrets: true,
		EditStages: true, Stages: []FormStage{{Was: "s", Name: "s", Run: "true"}}}) {
		t.Fatalf("got %+v, %v", f, err)
	}
}

func TestWithFormChangesOnlyTheLinesOfTheFieldsThatChanged(t *testing.T) {
	read := func(text string) Form {
		t.Helper()
		f, err := FormOf([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	with := func(f Form, change func(*Form)) Form {
		change(&f)
		return f
	}
	cases := []struct {
		about, text string
		change      func(*Form)
		want        string
	}{
		{"a form sent unchanged leaves the text", formText, func(*Form) {}, formText},
		{"a changed description keeps its line comment", formText, func(f *Form) { f.Description = "true" },
			"---\n# a job\nname: smoke\ndescription: \"true\" # shown on the page\ngroup: backend\ntimeout: 1h\ntriggers:\n  webhook: {repo: acme/app, branches: [main]}\n  cron: \"0 3 * * *\"\n# the stages\nstages:\n  lint: {run: echo lint}\n  unit:\n    run: |\n      echo unit # not a comment\n"},
		{"a removed group drops its line", formText, func(f *Form) { f.Group = "" },
			"---\n# a job\nname: smoke\ndescription: \"Checks the build\"  # shown on the page\ntimeout: 1h\ntriggers:\n  webhook: {repo: acme/app, branches: [main]}\n  cron: \"0 3 * * *\"\n# the stages\nstages:\n  lint: {run: echo lint}\n  unit:\n    run: |\n      echo unit # not a comment\n"},
		{"a changed cron keeps its indent", formText, func(f *Form) { f.Cron = "*/5 * * * *" },
			"---\n# a job\nname: smoke\ndescription: \"Checks the build\"  # shown on the page\ngroup: backend\ntimeout: 1h\ntriggers:\n  webhook: {repo: acme/app, branches: [main]}\n  cron: '*/5 * * * *'\n# the stages\nstages:\n  lint: {run: echo lint}\n  unit:\n    run: |\n      echo unit # not a comment\n"},
		{"a removed cron keeps the other triggers", formText, func(f *Form) { f.Cron = "" },
			"---\n# a job\nname: smoke\ndescription: \"Checks the build\"  # shown on the page\ngroup: backend\ntimeout: 1h\ntriggers:\n  webhook: {repo: acme/app, branches: [main]}\n# the stages\nstages:\n  lint: {run: echo lint}\n  unit:\n    run: |\n      echo unit # not a comment\n"},
		{"new keys go after the name and before the stages and their comment", "name: x\n# the stages\nstages:\n  s: {run: 'true'}\n",
			func(f *Form) {
				*f = Form{Description: "D", Group: "g", Disabled: true, Cron: "0 1 * * *", Timeout: "30m", Concurrency: "drop"}
			},
			"name: x\ndescription: D\ngroup: g\ndisabled: true\ntriggers:\n  cron: 0 1 * * *\ntimeout: 30m\nconcurrency: drop\n# the stages\nstages:\n  s: {run: 'true'}\n"},
		{"a group goes after a description that is not at the top", "name: x\nstages:\n  s: {run: 'true'}\ndescription: D\n",
			func(f *Form) { f.Group = "g" },
			"name: x\nstages:\n  s: {run: 'true'}\ndescription: D\ngroup: g\n"},
		{"a key goes before the stages wherever they are", "stages: {s: {run: 'true'}}\nname: x",
			func(f *Form) { f.Timeout = "5m" },
			"timeout: 5m\nstages: {s: {run: 'true'}}\nname: x\n"},
		{"a key with no stages to precede goes at the end", "name: x",
			func(f *Form) { f.Timeout = "5m" },
			"name: x\ntimeout: 5m\n"},
		{"a cron goes under a triggers that has none", "name: x\ntriggers:\n    after: [y]\nstages:\n  s: {run: 'true'}\n",
			func(f *Form) { f.Cron = "0 * * * *" },
			"name: x\ntriggers:\n    cron: 0 * * * *\n    after: [y]\nstages:\n  s: {run: 'true'}\n"},
		{"a cron goes under an empty triggers", "name: x\ntriggers:\nstages:\n  s: {run: 'true'}\n",
			func(f *Form) { f.Cron = "0 * * * *" },
			"name: x\ntriggers:\n  cron: 0 * * * *\nstages:\n  s: {run: 'true'}\n"},
		{"the last cron takes its triggers with it", "name: x\ntriggers:\n  cron: 0 * * * *\nstages:\n  s: {run: 'true'}\n",
			func(f *Form) { f.Cron = "" },
			"name: x\nstages:\n  s: {run: 'true'}\n"},
		{"a value the text quotes is not touched", "name: x\ntimeout: '1h'\nconcurrency: \"drop\"\nstages:\n  s: {run: 'true'}\n",
			func(*Form) {}, "name: x\ntimeout: '1h'\nconcurrency: \"drop\"\nstages:\n  s: {run: 'true'}\n"},
		{"disabled false stays when the box is clear", "name: x\ndisabled: false\nstages:\n  s: {run: 'true'}\n",
			func(*Form) {}, "name: x\ndisabled: false\nstages:\n  s: {run: 'true'}\n"},
	}
	for _, c := range cases {
		got, err := WithForm([]byte(c.text), with(read(c.text), c.change))
		if err != nil {
			t.Fatalf("%s: %v", c.about, err)
		}
		if string(got) != c.want {
			t.Errorf("%s:\ngot  %q\nwant %q", c.about, got, c.want)
		}
		name, _ := NameOf(got)
		if _, err := ParseJob(name+".yml", got); err != nil && c.text != "name: x" {
			t.Errorf("%s: the new text is no job: %v", c.about, err)
		}
	}
}

func TestFormOfRefusesWhatItCannotChangeLineByLine(t *testing.T) {
	for about, text := range map[string]string{
		"not YAML":                   "name: [\n",
		"empty":                      "",
		"not a mapping":              "- name: smoke\n",
		"a flow mapping":             "{name: smoke, stages: {s: {run: 'true'}}}\n",
		"a description below":        "name: smoke\ndescription:\n  long\nstages:\n  s: {run: 'true'}\n",
		"a folded description":       "name: smoke\ndescription: >\n  long\nstages:\n  s: {run: 'true'}\n",
		"a plain value on two lines": "name: smoke\ndescription: one\n  two\nstages:\n  s: {run: 'true'}\n",
		"flow triggers":              "name: smoke\ntriggers: {cron: '@daily'}\nstages:\n  s: {run: 'true'}\n",
		"a cron below":               "name: smoke\ntriggers:\n  cron:\n    '@daily'\nstages:\n  s: {run: 'true'}\n",
		"an alias":                   "name: &n smoke\ngroup: *n\nstages:\n  s: {run: 'true'}\n",
	} {
		_, err := FormOf([]byte(text))
		if _, ok := errors.AsType[*Errors](err); !ok {
			t.Errorf("%s: %v", about, err)
		}
	}
}

func TestWithFormRefusesAValueOfMoreThanOneLine(t *testing.T) {
	_, err := WithForm([]byte("name: x\nstages:\n  s: {run: 'true'}\n"), Form{Description: "a\nb"})
	if _, ok := errors.AsType[*Errors](err); !ok {
		t.Fatalf("got %v", err)
	}
}

func TestWithNameChangesTheNameLine(t *testing.T) {
	got, err := WithName([]byte("# a job\nname: my-job\nstages:\n  s: {run: 'true'}\n"), "fresh")
	if err != nil || string(got) != "# a job\nname: fresh\nstages:\n  s: {run: 'true'}\n" {
		t.Fatalf("got %q, %v", got, err)
	}
	for about, c := range map[string][2]string{
		"no name given":   {"name: x\n", ""},
		"no name to set":  {"stages:\n  s: {run: 'true'}\n", "x"},
		"a name below it": {"name:\n  x\n", "y"},
	} {
		if _, err := WithName([]byte(c[0]), c[1]); !isErrors(err) {
			t.Errorf("%s: %v", about, err)
		}
	}
}
