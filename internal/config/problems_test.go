package config

import (
	"encoding/json"
	"testing"
)

func problemsStage(extra string) string {
	return "stages:\n  build:\n    run: make\n    problems:\n" + extra
}

func TestProblemsReadsMatchAndBuiltin(t *testing.T) {
	j, err := parseMetricsJob(t, problemsStage("      match: ['^--- FAIL:', '(?i)^error\\[E\\d+\\]', '\\*\\* BUILD FAILED \\*\\*']\n      builtin: false\n"))
	if err != nil {
		t.Fatal(err)
	}
	p := j.Stages[0].Problems
	if p == nil || len(p.Match) != 3 || p.Builtin == nil || *p.Builtin {
		t.Fatalf("read as %+v", p)
	}
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(data); got != `{"match":["^--- FAIL:","(?i)^error\\[E\\d+\\]","\\*\\* BUILD FAILED \\*\\*"],"builtin":false}` {
		t.Fatalf("written for the page as %s", got)
	}
}

func TestAStageWithoutProblemsHasNone(t *testing.T) {
	j, err := parseMetricsJob(t, "stages:\n  s: {run: make}\n")
	if err != nil || j.Stages[0].Problems != nil {
		t.Fatalf("%v %+v", err, j.Stages[0].Problems)
	}
}

func TestAnInvalidProblemsMatchFailsTheLoadNamingTheStageAndThePattern(t *testing.T) {
	for pattern, want := range map[string]string{
		`'a(b'`:           `stage build: problems.match "a(b": error parsing regexp`,
		`''`:              `stage build: problems.match "": an empty pattern marks every line`,
		`'\A--- FAIL'`:    `stage build: problems.match "\\A--- FAIL": \A is read differently by the page`,
		`'end\z'`:         `\z is read differently by the page`,
		`'\pL+'`:          `\p is read differently by the page`,
		`'\QFAIL\E'`:      `\Q is read differently by the page`,
		`'(?P<n>FAIL)'`:   `a flag or a (?P<name>) group is read differently by the page`,
		`'x(?i)FAIL'`:     `a flag or a (?P<name>) group is read differently by the page`,
		`'(?s)FAIL'`:      `a flag or a (?P<name>) group is read differently by the page`,
		`'[[:alpha:]]+'`:  `a [[:class:]] is read differently by the page`,
		`'[x[:digit:]]+'`: `a [[:class:]] is read differently by the page`,
		`'(?=FAIL)'`:      `error parsing regexp`,
		`'[]a]'`:          `a class that starts with ] is read differently by the page`,
		`'x[^]a]'`:        `a class that starts with ] is read differently by the page`,
		`'\a'`:            `\a is read differently by the page`,
		`'\x{41}'`:        `\x{...} is read differently by the page`,
		`'\101'`:          `\1 is read differently by the page`,
	} {
		refusedWith(t, problemsStage("      match: ["+pattern+"]\n"), want)
	}
	for _, ok := range []string{`'^--- FAIL:'`, `'^FAIL\t'`, `'^panic: '`, `'^error\[E\d+\]'`, `'^ *FAIL '`, `'^FAILED '`, `'\*\* (BUILD|TEST) FAILED \*\*'`, `'\\A'`, `'(?i)FAIL'`, `'(?:FAIL|ERR)'`, `'(?<n>FAIL)'`, `'\[\[:x'`, `'[[]x'`, `'[a\]]'`, `'\x41'`, `'[\d.]+'`} {
		if _, err := parseMetricsJob(t, problemsStage("      match: ["+ok+"]\n")); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
}

func TestProblemsNeedsMatchOrBuiltinAndNoOtherKey(t *testing.T) {
	refusedWith(t, problemsStage("      {}\n"), "stage build: problems needs match, builtin or both")
	refusedWith(t, problemsStage("      words: false\n"), "field words not found")
}
