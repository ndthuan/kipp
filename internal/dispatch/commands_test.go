package dispatch

import (
	"strings"
	"testing"

	"github.com/ndthuan/kipp/internal/store"
)

const maskJob = `
name: m
stages:
  s:
    run: |
      echo "before value-to-hide-1"
      echo "::add-mask::value-to-hide-1"
      echo "after value-to-hide-1"
      echo "::add-mask::abc"
      echo "abc is not hidden"
      echo "::stop-commands::pause-token"
      echo "::add-mask::not-a-mask-22"
      echo "::pause-token::"
      echo "not-a-mask-22 stays"
      echo "tail value-to-hide-1"
      exit 3
    retries: 1
  t:
    run: echo "other stage value-to-hide-1"
`

func TestAnAddMaskValueIsMaskedInTheStoredLogFromItsLineOn(t *testing.T) {
	h := newHarness(t, map[string]string{"m": maskJob})
	b := h.wait(t, h.trigger(t, "m").ID)
	if b.Status != store.Failed {
		t.Fatalf("%v", b.Status)
	}
	log := h.log(t, b, "s")
	first := "before value-to-hide-1\n" +
		"::add-mask::***\n" +
		"after ***\n" +
		"::add-mask::***\n" +
		"::warning::kipp: ::add-mask:: refused: a value to mask is at least 8 characters: a shorter one would be masked out of ordinary words\n" +
		"abc is not hidden\n" +
		"::stop-commands::pause-token\n" +
		"::add-mask::not-a-mask-22\n" +
		"::pause-token::\n" +
		"not-a-mask-22 stays\n" +
		"tail ***\n"
	want := first + "kipp: try 2 of 2\n" + strings.Replace(first, "before value-to-hide-1", "before ***", 1)
	if log != want {
		t.Fatalf("log:\n%s\nwant:\n%s", log, want)
	}
	if other := h.log(t, b, "t"); !strings.Contains(other, "value-to-hide-1") {
		t.Fatalf("a mask of one stage reached another: %q", other)
	}
}
