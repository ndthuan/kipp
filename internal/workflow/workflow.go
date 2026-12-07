// Package workflow reads the workflow commands a build prints, in the
// syntax of GitHub Actions: a line ::name key=value,...::message. The page
// that draws a log reads them by the same rules, held by the vectors in
// testdata/commands.json, so the server and the page never disagree on
// which lines are commands.
package workflow

import (
	"strings"
)

// MaxLine is the longest line, in bytes, that is read as a command; a
// longer one is plain text.
const MaxLine = 64 << 10

// Command is one workflow command: its name, its keys and its message,
// with their escapes decoded.
type Command struct {
	Name    string            `json:"name"`
	Props   map[string]string `json:"props"`
	Message string            `json:"message"`
}

// Parse reads line as a command. A line that does not start with ::, has
// no :: after the name and its keys, or has a key with no = is none.
func Parse(line string) (Command, bool) {
	rest, ok := strings.CutPrefix(line, "::")
	if !ok || len(line) > MaxLine {
		return Command{}, false
	}
	head, message, ok := strings.Cut(rest, "::")
	if !ok {
		return Command{}, false
	}
	name, keys, _ := strings.Cut(head, " ")
	if name == "" {
		return Command{}, false
	}
	props, ok := parseProps(keys)
	if !ok {
		return Command{}, false
	}
	return Command{Name: name, Props: props, Message: unescape(message, false)}, true
}

func parseProps(keys string) (map[string]string, bool) {
	props := map[string]string{}
	if keys == "" {
		return props, true
	}
	for pair := range strings.SplitSeq(keys, ",") {
		k, v, ok := strings.Cut(pair, "=")
		if !ok || k == "" {
			return nil, false
		}
		props[k] = unescape(v, true)
	}
	return props, true
}

func unescape(s string, value bool) string {
	if !strings.Contains(s, "%") {
		return s
	}
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+3 <= len(s) {
			if r, ok := escaped(s[i+1:i+3], value); ok {
				out.WriteByte(r)
				i += 2
				continue
			}
		}
		out.WriteByte(s[i])
	}
	return out.String()
}

func escaped(code string, value bool) (byte, bool) {
	switch code {
	case "25":
		return '%', true
	case "0D":
		return '\r', true
	case "0A":
		return '\n', true
	case "3A":
		return ':', value
	case "2C":
		return ',', value
	}
	return 0, false
}

// Stream reads the lines of one log in order and keeps what a
// ::stop-commands:: line starts: until a line that is the token alone
// between ::, no line is a command.
type Stream struct {
	stop string
}

// Next reports the command line is, or false for plain text.
func (s *Stream) Next(line string) (Command, bool) {
	if s.stop != "" {
		if line == "::"+s.stop+"::" {
			s.stop = ""
		}
		return Command{}, false
	}
	c, ok := Parse(line)
	if !ok {
		return Command{}, false
	}
	if c.Name == "stop-commands" {
		if c.Message == "" {
			return Command{}, false
		}
		s.stop = c.Message
	}
	return c, true
}
