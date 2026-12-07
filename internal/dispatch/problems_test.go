package dispatch

import (
	"os"
	"testing"

	"github.com/ndthuan/kipp/internal/config"
)

const problemsJob = `
name: p
stages:
  test:
    run: echo ok
    problems:
      match: ['^--- FAIL:']
      builtin: false
  plain:
    run: echo ok
`

func TestAStagesProblemsAreKeptBesideItsLogForThePage(t *testing.T) {
	h := newHarness(t, map[string]string{"p": problemsJob})
	b := h.wait(t, h.trigger(t, "p").ID)
	data, err := os.ReadFile(h.d.LogPath(b.Job, b.Number, "test") + config.ProblemsSuffix)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(data); got != `{"match":["^--- FAIL:"],"builtin":false}` {
		t.Fatalf("%s", got)
	}
	if _, err := os.Stat(h.d.LogPath(b.Job, b.Number, "plain") + config.ProblemsSuffix); !os.IsNotExist(err) {
		t.Fatalf("a stage with no problems has a file of them: %v", err)
	}
}
