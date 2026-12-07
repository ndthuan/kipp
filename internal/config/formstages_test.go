package config

import (
	"reflect"
	"strings"
	"testing"
)

const stagesText = `name: app
timeout: 20m
stages:
  lint: {run: make lint, runs_on: linux}
  unit:
    run: |
      go test ./...
      echo done
    junit: report.xml
    env: {GOFLAGS: -race}
    cache:
      - key: go
        paths: [~/go]
  smoke:
    needs: [lint, unit]
    run: ./smoke.sh
    retries: 2
`

func TestFormOfReadsEachStageAsAFieldset(t *testing.T) {
	f := formOf(t, stagesText)
	want := []FormStage{
		{Was: "lint", Name: "lint", Run: "make lint", RunsOn: "linux"},
		{Was: "unit", Name: "unit", Run: "go test ./...\necho done\n"},
		{Was: "smoke", Name: "smoke", Run: "./smoke.sh", Needs: "lint, unit"},
	}
	if !reflect.DeepEqual(f.Stages, want) || !f.EditStages {
		t.Fatalf("got %+v", f.Stages)
	}
}

func TestWithFormEditsTheStagesInPlace(t *testing.T) {
	const unitBlock = `  unit:
    run: |
      go test ./...
      echo done
    junit: report.xml
    env: {GOFLAGS: -race}
    cache:
      - key: go
        paths: [~/go]
`
	cases := []struct {
		about, text string
		change      func(*Form)
		want        string
	}{
		{"stages sent unchanged leave the text", stagesText, func(*Form) {}, stagesText},
		{"a changed run keeps every other field of its stage", stagesText, func(f *Form) { f.Stages[2].Run = "./smoke.sh --fast" },
			"name: app\ntimeout: 20m\nstages:\n  lint:\n    run: make lint\n    runs_on: linux\n" + unitBlock +
				"  smoke:\n    needs: [lint, unit]\n    run: ./smoke.sh --fast\n    retries: 2\n"},
		{"a run of several lines is a literal block", stagesText, func(f *Form) { f.Stages[0].Run = "make lint\nmake vet" },
			"name: app\ntimeout: 20m\nstages:\n  lint:\n    run: |-\n      make lint\n      make vet\n    runs_on: linux\n" + unitBlock +
				"  smoke:\n    needs: [lint, unit]\n    run: ./smoke.sh\n    retries: 2\n"},
		{"a renamed stage is renamed in the needs of the others", stagesText, func(f *Form) { f.Stages[1].Name = "test" },
			"name: app\ntimeout: 20m\nstages:\n  lint:\n    run: make lint\n    runs_on: linux\n" + strings.Replace(unitBlock, "  unit:", "  test:", 1) +
				"  smoke:\n    needs: [lint, test]\n    run: ./smoke.sh\n    retries: 2\n"},
		{"a new stage goes where it is sent", stagesText, func(f *Form) {
			f.Stages = append(f.Stages, FormStage{Name: "deploy", Run: "./deploy.sh", Needs: "smoke", RunsOn: "linux, arm64"})
		},
			"name: app\ntimeout: 20m\nstages:\n  lint:\n    run: make lint\n    runs_on: linux\n" + unitBlock +
				"  smoke:\n    needs: [lint, unit]\n    run: ./smoke.sh\n    retries: 2\n  deploy:\n    run: ./deploy.sh\n    needs: [smoke]\n    runs_on: [linux, arm64]\n"},
		{"a stage not sent is removed, and needs and runs_on emptied go", stagesText, func(f *Form) {
			f.Stages = []FormStage{f.Stages[0], f.Stages[2]}
			f.Stages[0].RunsOn = ""
			f.Stages[1].Needs = "lint"
		},
			"name: app\ntimeout: 20m\nstages:\n  lint:\n    run: make lint\n  smoke:\n    needs: [lint]\n    run: ./smoke.sh\n    retries: 2\n"},
		{"a comment after the stages stays once", "name: x\nstages:\n  a:\n    run: one  # inside\n  # last\n# after\ntimeout: 1m\n",
			func(f *Form) { f.Stages[0].Run = "two" },
			"name: x\nstages:\n  a:\n    run: two\n# after\ntimeout: 1m\n"},
		{"stages keep the indent of the text", "name: x\nstages:\n    a:\n        run: one\n", func(f *Form) { f.Stages[0].Run = "two" },
			"name: x\nstages:\n    a:\n        run: two\n"},
	}
	for _, c := range cases {
		f := formOf(t, c.text)
		c.change(&f)
		got, err := WithForm([]byte(c.text), f)
		if err != nil {
			t.Fatalf("%s: %v", c.about, err)
		}
		if string(got) != c.want {
			t.Errorf("%s:\ngot  %s\nwant %s", c.about, got, c.want)
		}
		name, _ := NameOf(got)
		if _, err := ParseJob(name+".yml", got); err != nil {
			t.Errorf("%s: the new text is no job: %v", c.about, err)
		}
	}
}

func TestRemovingANeededStageIsRefusedByTheJobCheck(t *testing.T) {
	f := formOf(t, stagesText)
	f.Stages = f.Stages[1:]
	got, err := WithForm([]byte(stagesText), f)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseJob("app.yml", got); err == nil || !strings.Contains(err.Error(), "lint") {
		t.Errorf("got %v", err)
	}
}

func TestWithFormRefusesAStageWithNoNameOrTwice(t *testing.T) {
	for about, stages := range map[string][]FormStage{
		"no name": {{Run: "x"}},
		"twice":   {{Name: "a", Run: "x"}, {Name: "a", Run: "y"}},
	} {
		if _, err := WithForm([]byte(stagesText), Form{EditStages: true, Stages: stages}); !isErrors(err) {
			t.Errorf("%s: %v", about, err)
		}
	}
}
