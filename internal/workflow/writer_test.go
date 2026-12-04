package workflow

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/ndthuan/kipp/internal/mask"
)

const short = 8

type sink struct {
	out    bytes.Buffer
	masked *mask.Writer
	stream Stream
	added  []string
}

func newSink() *sink {
	s := &sink{}
	s.masked = mask.NewWriter(&s.out, nil)
	return s
}

func (s *sink) writer() *Writer {
	return NewWriter(s.masked, &s.stream, func(v string) error {
		if len(v) < short {
			return errors.New("a value to mask is at least 8 characters")
		}
		s.added = append(s.added, v)
		s.masked.Add(v)
		return nil
	})
}

func (s *sink) run(t *testing.T, writes ...string) string {
	t.Helper()
	w := s.writer()
	for _, p := range writes {
		if _, err := w.Write([]byte(p)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := s.masked.Flush(); err != nil {
		t.Fatal(err)
	}
	return s.out.String()
}

func TestAnAddMaskValueIsMaskedInLaterLinesAndNeverStored(t *testing.T) {
	got := newSink().run(t, "early hunter22secret\n::add-mask::hunter22secret\nlate hunter22secret\n")
	want := "early hunter22secret\n::add-mask::***\nlate ***\n"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestAnAddMaskValueIsDecodedBeforeItIsMasked(t *testing.T) {
	got := newSink().run(t, "::add-mask::100%25sure!\nit is 100%sure!\n")
	if got != "::add-mask::***\nit is ***\n" {
		t.Fatalf("%q", got)
	}
}

func TestAShortAddMaskValueIsRefusedWithAWarningLine(t *testing.T) {
	s := newSink()
	got := s.run(t, "::add-mask::abc\nabc stays\n")
	want := "::add-mask::***\n::warning::kipp: ::add-mask:: refused: a value to mask is at least 8 characters\nabc stays\n"
	if got != want || len(s.added) != 0 {
		t.Fatalf("got %q (masked %q), want %q", got, s.added, want)
	}
}

func TestAnAddMaskInsideStopCommandsIsNotApplied(t *testing.T) {
	s := newSink()
	got := s.run(t, "::stop-commands::tok-1\n::add-mask::plaintext99\nplaintext99\n::tok-1::\n::add-mask::masked9999\nmasked9999\n")
	want := "::stop-commands::tok-1\n::add-mask::plaintext99\nplaintext99\n::tok-1::\n::add-mask::***\n***\n"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestTheStopLastsAcrossWritersOfTheSameStream(t *testing.T) {
	s := newSink()
	s.run(t, "::stop-commands::tok-2\n")
	got := s.run(t, "::add-mask::plaintext99\n")
	if !strings.HasSuffix(got, "::add-mask::plaintext99\n") {
		t.Fatalf("%q", got)
	}
}

func TestACommandSplitAtEveryByteIsActedOn(t *testing.T) {
	const in = "a\r\n::add-mask::split-value-1\r\nsplit-value-1 b\n"
	for i := 0; i <= len(in); i++ {
		got := newSink().run(t, in[:i], in[i:])
		if got != "a\r\n::add-mask::***\r\n*** b\n" {
			t.Fatalf("split %d: %q", i, got)
		}
	}
}

func TestOnlyTheLastPieceOfALineIsACommand(t *testing.T) {
	got := newSink().run(t, "::add-mask::progress-value\r50%\nprogress-value\n50%\r::add-mask::final-value\nfinal-value\n")
	want := "::add-mask::progress-value\r50%\nprogress-value\n50%\r::add-mask::***\n***\n"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestAnUnendedLastLineIsActedOn(t *testing.T) {
	got := newSink().run(t, "::add-mask::the-last-value")
	if got != "::add-mask::***" {
		t.Fatalf("%q", got)
	}
}

func TestOrdinaryOutputIsNotHeld(t *testing.T) {
	s := newSink()
	w := s.writer()
	if _, err := w.Write([]byte("50% done")); err != nil {
		t.Fatal(err)
	}
	if got := s.out.String(); got != "50% done" {
		t.Fatalf("a line that is no command was held: %q", got)
	}
	if _, err := w.Write([]byte("\n:x")); err != nil {
		t.Fatal(err)
	}
	if got := s.out.String(); got != "50% done\n:x" {
		t.Fatalf("a line that cannot be a command was held: %q", got)
	}
}

func TestALineOverTheBoundIsWrittenAsItCame(t *testing.T) {
	long := "::add-mask::" + strings.Repeat("v", MaxLine)
	got := newSink().run(t, long+"\n"+strings.Repeat("v", 20)+"\n")
	if got != long+"\n"+strings.Repeat("v", 20)+"\n" {
		t.Fatal("a line over MaxLine was read as a command")
	}
}
