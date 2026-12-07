package workflow

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

type vector struct {
	What  string     `json:"what"`
	Lines []string   `json:"lines"`
	Want  []*Command `json:"want"`
}

func vectors(t *testing.T) []vector {
	t.Helper()
	data, err := os.ReadFile("testdata/commands.json")
	if err != nil {
		t.Fatal(err)
	}
	var vs []vector
	if err := json.Unmarshal(data, &vs); err != nil {
		t.Fatal(err)
	}
	return vs
}

func TestTheServerReadsTheSharedVectorsAsThePageDoes(t *testing.T) {
	for _, v := range vectors(t) {
		if len(v.Lines) != len(v.Want) {
			t.Fatalf("%s: %d lines and %d answers", v.What, len(v.Lines), len(v.Want))
		}
		var s Stream
		for i, line := range v.Lines {
			got, ok := s.Next(line)
			want := v.Want[i]
			switch {
			case want == nil && ok:
				t.Errorf("%s: %q is a command %+v, want plain text", v.What, line, got)
			case want != nil && !ok:
				t.Errorf("%s: %q is plain text, want %+v", v.What, line, *want)
			case want != nil && !reflect.DeepEqual(got, *want):
				t.Errorf("%s: %q is %+v, want %+v", v.What, line, got, *want)
			}
		}
	}
}

func TestALineLongerThanTheBoundIsPlainText(t *testing.T) {
	var s Stream
	line := "::error::" + strings.Repeat("x", MaxLine-len("::error::"))
	if _, ok := s.Next(line); !ok {
		t.Fatal("a line of MaxLine bytes is a command")
	}
	if _, ok := s.Next(line + "x"); ok {
		t.Fatal("a line over MaxLine bytes is a command")
	}
}
