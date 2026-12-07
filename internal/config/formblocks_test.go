package config

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

const blocksText = `name: smoke
# the params
params:
  TIER: {type: choice, options: [quick, full]}
  WHO:
    default: world
    description: Who to greet
  FAST: {type: bool}
env:
  REGION: eu
  PORT: 8080
secrets: [DEPLOY_KEY]
# the stages
stages:
  s:
    run: echo $WHO
`

func formOf(t *testing.T, text string) Form {
	t.Helper()
	f, err := FormOf([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestFormOfReadsTheBlocksAsRows(t *testing.T) {
	f := formOf(t, blocksText)
	wantParams := []FormParam{
		{Name: "TIER", Type: "choice", Options: "quick, full"},
		{Name: "WHO", Type: "string", Default: "world", Description: "Who to greet"},
		{Name: "FAST", Type: "bool", Default: "false"},
	}
	if !reflect.DeepEqual(f.Params, wantParams) {
		t.Errorf("params: %+v", f.Params)
	}
	if !reflect.DeepEqual(f.Env, []FormEnv{{"REGION", "eu"}, {"PORT", "8080"}}) {
		t.Errorf("env: %+v", f.Env)
	}
	if !reflect.DeepEqual(f.Secrets, []string{"DEPLOY_KEY"}) {
		t.Errorf("secrets: %+v", f.Secrets)
	}
	if !f.EditParams || !f.EditEnv || !f.EditSecrets {
		t.Errorf("a block is read only: %+v", f)
	}
}

func TestABlockARowCannotShowIsReadOnly(t *testing.T) {
	for about, c := range map[string]struct {
		text string
		ro   func(Form) bool
	}{
		"an option with a comma":    {"name: x\nparams:\n  A: {type: choice, options: ['a,b', c]}\nstages:\n  s: {run: 'true'}\n", func(f Form) bool { return !f.EditParams && f.EditEnv }},
		"a default of two lines":    {"name: x\nparams:\n  A: {type: text, default: \"a\\nb\"}\nstages:\n  s: {run: 'true'}\n", func(f Form) bool { return !f.EditParams }},
		"an env value of two lines": {"name: x\nenv:\n  A: |\n    one\n    two\nstages:\n  s: {run: 'true'}\n", func(f Form) bool { return !f.EditEnv && f.EditParams }},
		"secrets as a mapping":      {"name: x\nsecrets: {A: b}\nstages:\n  s: {run: 'true'}\n", func(f Form) bool { return !f.EditSecrets }},
	} {
		f := formOf(t, c.text)
		if !c.ro(f) {
			t.Errorf("%s: %+v", about, f)
		}
		f.Description = "changed"
		got, err := WithForm([]byte(c.text), f)
		if err != nil {
			t.Fatalf("%s: %v", about, err)
		}
		if want := strings.Replace(c.text, "name: x\n", "name: x\ndescription: changed\n", 1); string(got) != want {
			t.Errorf("%s: a read-only block moved:\n%s", about, got)
		}
	}
}

func TestWithFormRewritesOnlyTheBlocksThatChanged(t *testing.T) {
	cases := []struct {
		about, text string
		change      func(*Form)
		want        string
	}{
		{"blocks sent unchanged leave the text", blocksText, func(*Form) {}, blocksText},
		{"a changed param rewrites the params and nothing else", blocksText, func(f *Form) { f.Params[1].Default = "you" },
			strings.Replace(blocksText, `  TIER: {type: choice, options: [quick, full]}
  WHO:
    default: world
    description: Who to greet
  FAST: {type: bool}
`, `  TIER:
    type: choice
    options: [quick, full]
  WHO:
    default: you
    description: Who to greet
  FAST:
    type: bool
`, 1)},
		{"a new env row goes after the others", blocksText, func(f *Form) { f.Env = append(f.Env, FormEnv{"MODE", "fast"}) },
			strings.Replace(blocksText, "  PORT: 8080\n", "  PORT: \"8080\"\n  MODE: fast\n", 1)},
		{"an emptied block is removed", blocksText, func(f *Form) { f.Secrets = []string{""} },
			strings.Replace(blocksText, "secrets: [DEPLOY_KEY]\n", "", 1)},
		{"secrets added", blocksText, func(f *Form) { f.Secrets = append(f.Secrets, "CHAT_TOKEN") },
			strings.Replace(blocksText, "secrets: [DEPLOY_KEY]\n", "secrets: [DEPLOY_KEY, CHAT_TOKEN]\n", 1)},
		{"a missing block goes before the stages and their comment", "name: x\n# the stages\nstages:\n  s: {run: 'true'}\n",
			func(f *Form) { f.Env = []FormEnv{{"A", "1"}}; f.Params = []FormParam{{Name: "P", Type: "string"}} },
			"name: x\nparams:\n  P: {}\nenv:\n  A: \"1\"\n# the stages\nstages:\n  s: {run: 'true'}\n"},
		{"a block keeps the indent of the text", "name: x\nenv:\n    A: one\nstages:\n    s: {run: 'true'}\n",
			func(f *Form) { f.Env[0].Value = "two" },
			"name: x\nenv:\n    A: two\nstages:\n    s: {run: 'true'}\n"},
		{"a flow block comes back as block YAML", "name: x\nenv: {A: one, B: two}\nstages:\n  s: {run: 'true'}\n",
			func(f *Form) { f.Env = f.Env[1:] },
			"name: x\nenv:\n  B: two\nstages:\n  s: {run: 'true'}\n"},
		{"a block at the end with a document marker", "---\nname: x\nstages:\n  s: {run: 'true'}\nenv:\n  A: one\n",
			func(f *Form) { f.Env[0].Name = "B" },
			"---\nname: x\nstages:\n  s: {run: 'true'}\nenv:\n  B: one\n"},
		{"a choice param keeps its order as sent", blocksText, func(f *Form) { f.Params = []FormParam{f.Params[2], f.Params[0], f.Params[1]} },
			strings.Replace(blocksText, `  TIER: {type: choice, options: [quick, full]}
  WHO:
    default: world
    description: Who to greet
  FAST: {type: bool}
`, `  FAST:
    type: bool
  TIER:
    type: choice
    options: [quick, full]
  WHO:
    default: world
    description: Who to greet
`, 1)},
	}
	for _, c := range cases {
		f := formOf(t, c.text)
		c.change(&f)
		got, err := WithForm([]byte(c.text), f)
		if err != nil {
			t.Fatalf("%s: %v", c.about, err)
		}
		if string(got) != c.want {
			t.Errorf("%s:\ngot  %q\nwant %q", c.about, got, c.want)
		}
		name, _ := NameOf(got)
		if _, err := ParseJob(name+".yml", got); err != nil {
			t.Errorf("%s: the new text is no job: %v", c.about, err)
		}
	}
}

func TestWithFormRefusesEmptyAndDoubleNames(t *testing.T) {
	text := "name: x\nstages:\n  s: {run: 'true'}\n"
	for about, f := range map[string]Form{
		"a param with no name":  {EditParams: true, Params: []FormParam{{Type: "string", Default: "x"}}},
		"a param twice":         {EditParams: true, Params: []FormParam{{Name: "A"}, {Name: "A"}}},
		"an env value, no name": {EditEnv: true, Env: []FormEnv{{Value: "x"}}},
		"an env entry twice":    {EditEnv: true, Env: []FormEnv{{"A", "1"}, {"A", "2"}}},
		"a secret twice":        {EditSecrets: true, Secrets: []string{"A", "A"}},
		"a two-line env value":  {EditEnv: true, Env: []FormEnv{{"A", "1\n2"}}},
	} {
		if _, err := WithForm([]byte(text), f); !isErrors(err) {
			t.Errorf("%s: %v", about, err)
		}
	}
	f := Form{EditParams: true, Params: []FormParam{{Name: "A", Type: "choice"}}}
	got, err := WithForm([]byte(text), f)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseJob("x.yml", got); err == nil || !strings.Contains(err.Error(), "choice needs options") {
		t.Errorf("a choice with no options: %v", err)
	}
}

func isErrors(err error) bool {
	_, ok := errors.AsType[*Errors](err)
	return ok
}

func TestFormCommentsNamesTheBlocksThatHoldOne(t *testing.T) {
	text := "name: x\nparams:  # why\n  A: {}\nenv:\n  # the region\n  REGION: eu\nsecrets: [A]\nstages:\n  s:\n    run: |\n      echo # not a comment\n"
	got := FormComments([]byte(text))
	if !reflect.DeepEqual(got, map[string]bool{"params": true, "env": true}) {
		t.Errorf("got %v", got)
	}
}
