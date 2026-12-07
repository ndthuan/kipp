package cli

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

const slowJob = "name: slow\nstages:\n  s: {run: 'sleep 4'}\n"

func TestQuietOnStatusAndOffAreTheServersAndARefusedBuildSaysWhy(t *testing.T) {
	s := start(t, map[string]string{"plain.yml": "name: plain\nstages:\n  s: {run: 'true'}\n"})
	code, out, _ := s.kipp("quiet", "status")
	eq(t, "status", code, 0)
	eq(t, "what it says", out, "quiet off: 0 running, 0 queued\n")

	code, out, _ = s.kipp("quiet", "on")
	eq(t, "on", code, 0)
	matches(t, "what it says", out, `^quiet on since \d{4}-\d\d-\d\d \d\d:\d\d:\d\d \S+: 0 running, 0 queued\n$`)

	code, _, errOut := s.kipp("run", "plain")
	eq(t, "a build while quiet", code, 1)
	contains(t, errOut, "kipp is quiet: restarting once running builds end")

	code, out, _ = s.kipp("quiet", "off")
	eq(t, "off", code, 0)
	eq(t, "what it says", out, "quiet off: 0 running, 0 queued\n")
	eq(t, "a build after quiet", func() int { c, _, _ := s.kipp("run", "plain", "--wait"); return c }(), 0)

	code, _, errOut = kipp("", "quiet", "on", "--url", s.url, "--token", "kipp_nobody")
	eq(t, "a token nobody holds", code, 3)
	contains(t, errOut, "refused")
	code, _, _ = s.kipp("quiet", "sideways")
	eq(t, "a word it does not know", code, 2)
	code, _, _ = s.kipp("quiet", "off", "--wait")
	eq(t, "--wait on off", code, 2)
}

func TestQuietOnWaitReturnsWhenIdleAndTurnsQuietOffAtTheTimeout(t *testing.T) {
	old := quietPoll
	quietPoll = 50 * time.Millisecond
	t.Cleanup(func() { quietPoll = old })
	s := start(t, map[string]string{"slow.yml": slowJob})

	code, out, _ := s.kipp("quiet", "on", "--wait", "--timeout", "5s")
	eq(t, "idle server", code, 0)
	matches(t, "what it says", out, `^quiet on since .+: 0 running, 0 queued\n$`)
	ok(t, "", "quiet", "off", "--url", s.url, "--token", s.token)

	eq(t, "start", func() int { c, _, _ := s.kipp("run", "slow"); return c }(), 0)
	code, out, errOut := s.kipp("quiet", "on", "--wait", "--timeout", "300ms")
	eq(t, "a build outlasts the timeout", code, 1)
	matches(t, "what it says", out, `quiet on since .+: 1 running, 0 queued`)
	contains(t, errOut, "still busy after 300ms", "quiet is off again")
	_, out, _ = s.kipp("quiet", "status")
	eq(t, "quiet is off again", out, "quiet off: 1 running, 0 queued\n")

	code, out, _ = s.kipp("quiet", "on", "--wait", "--timeout", "30s")
	eq(t, "the build ends", code, 0)
	matches(t, "what it ends with", out, `: 0 running, 0 queued\n$`)
}

func TestQuietRerunChoosesARunningBuildAndTheCountsSayItRunsAgain(t *testing.T) {
	s := start(t, map[string]string{"slow.yml": slowJob})
	eq(t, "start", func() int { c, _, _ := s.kipp("run", "slow"); return c }(), 0)
	code, _, errOut := s.kipp("quiet", "rerun", "slow", "1")
	eq(t, "rerun while not quiet", code, 1)
	contains(t, errOut, "not quiet")
	ok(t, "", "quiet", "on", "--url", s.url, "--token", s.token)
	code, out, _ := s.kipp("quiet", "rerun", "slow", "1")
	eq(t, "rerun", code, 0)
	matches(t, "what it says", out, `^quiet on since .+: 0 running, 0 queued, 1 will run again after the restart\n$`)
	for _, bad := range [][]string{{"rerun", "slow"}, {"rerun", "slow", "x"}, {"rerun", "slow", "0"}, {"on", "--restart"}, {"status", "x"}} {
		code, _, _ = s.kipp(append([]string{"quiet"}, bad...)...)
		eq(t, "quiet "+strings.Join(bad, " "), code, 2)
	}
	ok(t, "", "quiet", "off", "--url", s.url, "--token", s.token)
}

func TestTheQuietTextNamesTheBuildsHoldingItAndHowToRunThemAgain(t *testing.T) {
	q := quietState{Quiet: true, Running: 2, Hint: "Only a #1 and b #2 still run; they may be waiting on something quiet holds back"}
	q.Holding = []quietBuild{{"a", 1}, {"b", 2}}
	eq(t, "text", q.text(time.UTC), `quiet on: 2 running, 0 queued
Only a #1 and b #2 still run; they may be waiting on something quiet holds back.
To run it again after the restart and restart now:
  kipp quiet rerun a 1
  kipp quiet rerun b 2 --restart
To have its job always run again after a restart, add to its job file: rerun_on_restart: true`)
}

func TestTheQuietTextSaysSinceWhenInTheGivenZone(t *testing.T) {
	q := quietState{Quiet: true, Since: "2026-12-04T04:46:02Z", Queued: 1}
	eq(t, "text", q.text(time.FixedZone("ICT", 7*3600)), "quiet on since 2026-12-04 11:46:02 ICT: 0 running, 1 queued")
	q = quietState{Since: "", Running: 1}
	eq(t, "text when off", q.text(time.UTC), "quiet off: 1 running, 0 queued")
}

func matches(t *testing.T, what, s, pattern string) {
	t.Helper()
	if !regexp.MustCompile(pattern).MatchString(s) {
		t.Fatalf("%s: %q does not match %s", what, s, pattern)
	}
}
