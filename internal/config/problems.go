package config

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// ProblemsSuffix ends the name of the file beside a stage's log that holds
// the stage's problems, for the page that draws the log.
const ProblemsSuffix = ".problems"

// StageProblems is a stage's problems: patterns of lines the page marks as
// problems besides its own rules, and whether its rules that read the words
// of a line hold (Builtin, true unless set false).
type StageProblems struct {
	Match   []string `yaml:"match" json:"match,omitempty"`
	Builtin *bool    `yaml:"builtin" json:"builtin,omitempty"`
}

func (p *StageProblems) check(stage string) error {
	if p == nil {
		return nil
	}
	if len(p.Match) == 0 && p.Builtin == nil {
		return fmt.Errorf("stage %s: problems needs match, builtin or both", stage)
	}
	for _, m := range p.Match {
		if err := checkProblemPattern(m); err != nil {
			return fmt.Errorf("stage %s: problems.match %q: %w", stage, m, err)
		}
	}
	return nil
}

var posixClass = regexp.MustCompile(`^\[:\^?[a-z]+:\]`)

var errFlags = errors.New("a flag or a (?P<name>) group is read differently by the page; only a leading (?i) is read")

func checkProblemPattern(pattern string) error {
	if pattern == "" {
		return errors.New("an empty pattern marks every line")
	}
	if _, err := regexp.Compile(pattern); err != nil {
		return err
	}
	return checkSharedSyntax(strings.TrimPrefix(pattern, "(?i)"))
}

func checkSharedSyntax(body string) error {
	inClass := false
	for i := 0; i < len(body); i++ {
		rest := body[i:]
		var err error
		switch {
		case rest[0] == '\\' && len(rest) > 1:
			err = checkEscape(rest[1:])
			i++
		case inClass:
			inClass = rest[0] != ']'
			if posixClass.MatchString(rest) {
				err = errors.New("a [[:class:]] is read differently by the page; write the class out, like [a-z]")
			}
		case rest[0] == '[':
			inClass = true
			i += classStart(rest) - 1
			if i+1 < len(body) && body[i+1] == ']' {
				err = errors.New(`a class that starts with ] is read differently by the page; write it as \]`)
			}
		case strings.HasPrefix(rest, "(?") && !strings.HasPrefix(rest, "(?:") && !strings.HasPrefix(rest, "(?<"):
			err = errFlags
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func classStart(rest string) int {
	if strings.HasPrefix(rest, "[^") {
		return 2
	}
	return 1
}

func checkEscape(rest string) error {
	c := rest[0]
	switch {
	case strings.IndexByte("AzQECpPa", c) >= 0, c >= '0' && c <= '9':
		return fmt.Errorf(`\%c is read differently by the page; leave it out`, c)
	case strings.HasPrefix(rest, "x{"):
		return errors.New(`\x{...} is read differently by the page; write \xNN`)
	}
	return nil
}
