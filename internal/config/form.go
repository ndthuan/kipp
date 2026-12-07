package config

import (
	"bytes"
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Form is what the job form shows of a job file, each value as the text
// writes it rather than as a job reads it: 1h stays 1h, and a key the text
// leaves out is empty. EditParams, EditEnv, EditSecrets and EditStages
// say the form holds that block: one whose values a row cannot show (a
// value of more than one line, an option holding a comma) is shown read
// only and left as the text writes it.
type Form struct {
	Description string
	Group       string
	Disabled    bool
	Cron        string
	Timeout     string
	Concurrency string
	Params      []FormParam
	Env         []FormEnv
	Secrets     []string
	Stages      []FormStage
	EditParams  bool
	EditEnv     bool
	EditSecrets bool
	EditStages  bool
}

type lineField struct {
	key, under string
	after      []string
}

var (
	nameField        = lineField{key: "name"}
	descriptionField = lineField{key: "description", after: []string{"name"}}
	groupField       = lineField{key: "group", after: []string{"name", "description"}}
	disabledField    = lineField{key: "disabled", after: []string{"name", "description", "group"}}
	cronField        = lineField{key: "cron", under: "triggers"}
	timeoutField     = lineField{key: "timeout"}
	concurrencyField = lineField{key: "concurrency"}
)

func (f lineField) path() string {
	if f.under != "" {
		return f.under + "." + f.key
	}
	return f.key
}

func refused(format string, args ...any) error {
	return &Errors{Items: []error{fmt.Errorf(format, args...)}}
}

func notLineByLine(field string) error {
	return refused("the job file cannot be changed line by line: change %s in YAML", field)
}

// FormOf reads the fields of the job form from a job file's text. It
// refuses with *Errors a text whose fields the form cannot change line by
// line: a top level that is not a block mapping, or a value not on its
// key's line.
func FormOf(data []byte) (Form, error) {
	var f Form
	root, err := rootOf(data)
	if err != nil {
		return f, err
	}
	for _, r := range []struct {
		field lineField
		to    *string
	}{
		{descriptionField, &f.Description}, {groupField, &f.Group}, {cronField, &f.Cron},
		{timeoutField, &f.Timeout}, {concurrencyField, &f.Concurrency},
	} {
		if *r.to, err = r.field.read(data, root); err != nil {
			return f, err
		}
	}
	f.Disabled, err = disabledOf(data, root)
	for _, b := range blocks {
		b.read(root, &f)
	}
	return f, err
}

// WithForm is a job file's text with the fields of the form set. A field
// whose value is the one the text writes is left as it is; a changed one
// changes only its own line, an empty one removes its key, and a key the
// text lacks is added where the job file's reference puts it. A block the
// form holds (params, env, secrets, stages) that changed is written again in place
// of its old lines, which loses a comment inside it.
func WithForm(data []byte, f Form) ([]byte, error) {
	steps := []func([]byte) ([]byte, error){
		func(b []byte) ([]byte, error) { return descriptionField.set(b, f.Description) },
		func(b []byte) ([]byte, error) { return groupField.set(b, f.Group) },
		func(b []byte) ([]byte, error) { return WithDisabled(b, f.Disabled) },
		func(b []byte) ([]byte, error) { return cronField.set(b, f.Cron) },
		func(b []byte) ([]byte, error) { return timeoutField.set(b, f.Timeout) },
		func(b []byte) ([]byte, error) { return concurrencyField.set(b, f.Concurrency) },
	}
	for _, b := range blocks {
		steps = append(steps, func(data []byte) ([]byte, error) { return b.set(data, f) })
	}
	for _, step := range steps {
		var err error
		if data, err = step(data); err != nil {
			return nil, err
		}
	}
	return data, nil
}

// WithName is a job file's text with its name set, on the line of the
// name it has: a job made from a form starts from a text that names one.
func WithName(data []byte, name string) ([]byte, error) {
	if name == "" {
		return nil, refused("the job has no name")
	}
	root, err := rootOf(data)
	if err != nil {
		return nil, err
	}
	if key, _ := entry(root, "name"); key == nil {
		return nil, notLineByLine("name")
	}
	return nameField.set(data, name)
}

// WithDisabled is a job file's text with its disabled key set to on,
// changing that one line and nothing else of the text: disabling a job adds
// disabled: true after its name, enabling it removes the line.
func WithDisabled(data []byte, on bool) ([]byte, error) {
	root, err := rootOf(data)
	if err != nil {
		return nil, err
	}
	now, err := disabledOf(data, root)
	switch {
	case err != nil:
		return nil, err
	case now == on:
		return data, nil
	case on:
		return disabledField.write(data, root, "true", "!!bool")
	default:
		return disabledField.write(data, root, "", "")
	}
}

func disabledOf(data []byte, root *yaml.Node) (bool, error) {
	_, _, value, err := disabledField.find(data, root)
	if err != nil || value == nil {
		return false, err
	}
	var on bool
	if err := value.Decode(&on); err != nil {
		return false, refused("disabled: %v", err)
	}
	return on, nil
}

func rootOf(data []byte) (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, &Errors{Items: []error{err}}
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode || doc.Content[0].Style&yaml.FlowStyle != 0 || doc.Content[0].Column != 1 {
		return nil, refused("the job file cannot be changed line by line: its top level is not a block mapping")
	}
	return doc.Content[0], nil
}

func entry(m *yaml.Node, name string) (key, value *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == name {
			return m.Content[i], m.Content[i+1]
		}
	}
	return nil, nil
}

func (f lineField) find(data []byte, root *yaml.Node) (parent, key, value *yaml.Node, err error) {
	parent = root
	if f.under != "" {
		pk, pv := entry(root, f.under)
		switch {
		case pk == nil:
			return nil, nil, nil, nil
		case emptyKey(pk, pv):
			return pv, nil, nil, nil
		case pv.Kind != yaml.MappingNode || pv.Style&yaml.FlowStyle != 0:
			return nil, nil, nil, notLineByLine(f.path())
		}
		parent = pv
	}
	key, value = entry(parent, f.key)
	if key != nil && !onItsLine(data, key, value) {
		return nil, nil, nil, notLineByLine(f.path())
	}
	return parent, key, value, nil
}

func emptyKey(key, value *yaml.Node) bool {
	return value.Kind == yaml.ScalarNode && value.Tag == "!!null" && value.Value == "" && value.Line == key.Line
}

func onItsLine(data []byte, key, value *yaml.Node) bool {
	if value.Kind != yaml.ScalarNode || value.Line != key.Line || value.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
		return false
	}
	var alone yaml.Node
	if yaml.Unmarshal(bytes.TrimLeft(lineAt(data, key.Line), " "), &alone) != nil || len(alone.Content) != 1 {
		return false
	}
	m := alone.Content[0]
	return m.Kind == yaml.MappingNode && len(m.Content) == 2 && m.Content[1].Value == value.Value
}

func (f lineField) read(data []byte, root *yaml.Node) (string, error) {
	_, _, value, err := f.find(data, root)
	if err != nil || value == nil {
		return "", err
	}
	return value.Value, nil
}

func (f lineField) set(data []byte, value string) ([]byte, error) {
	if strings.ContainsAny(value, "\r\n") {
		return nil, refused("%s: one line only", f.path())
	}
	root, err := rootOf(data)
	if err != nil {
		return nil, err
	}
	now, err := f.read(data, root)
	if err != nil || now == value {
		return data, err
	}
	return f.write(data, root, value, "!!str")
}

func (f lineField) write(data []byte, root *yaml.Node, value, tag string) ([]byte, error) {
	parent, key, node, err := f.find(data, root)
	if err != nil {
		return nil, err
	}
	lines := linesOf(data)
	if key != nil {
		if value == "" {
			return f.remove(lines, root, parent, key), nil
		}
		line := strings.Repeat(" ", key.Column-1) + scalarLine(f.key, value, tag)
		if node.LineComment != "" {
			line += " " + node.LineComment
		}
		lines[key.Line-1] = []byte(line + "\n")
		return bytes.Join(lines, nil), nil
	}
	if value == "" {
		return data, nil
	}
	line := scalarLine(f.key, value, tag)
	if f.under == "" {
		at, err := f.place(data, root)
		if err != nil {
			return nil, err
		}
		return bytes.Join(slices.Insert(lines, at, []byte(line+"\n")), nil), nil
	}
	if parent == nil {
		at := beforeStages(lines, root)
		return bytes.Join(slices.Insert(lines, at, []byte(f.under+":\n"), []byte("  "+line+"\n")), nil), nil
	}
	pk, _ := entry(root, f.under)
	indent := "  "
	if parent.Kind == yaml.MappingNode && len(parent.Content) > 0 {
		indent = strings.Repeat(" ", parent.Content[0].Column-1)
	}
	return bytes.Join(slices.Insert(lines, pk.Line, []byte(indent+line+"\n")), nil), nil
}

func (f lineField) remove(lines [][]byte, root, parent, key *yaml.Node) []byte {
	lines = slices.Delete(lines, key.Line-1, key.Line)
	if f.under != "" && len(parent.Content) == 2 {
		pk, _ := entry(root, f.under)
		lines = slices.Delete(lines, pk.Line-1, pk.Line)
	}
	return bytes.Join(lines, nil)
}

func (f lineField) place(data []byte, root *yaml.Node) (int, error) {
	if len(f.after) == 0 {
		return beforeStages(linesOf(data), root), nil
	}
	at := 0
	for _, name := range f.after {
		key, value := entry(root, name)
		if key == nil {
			continue
		}
		if !onItsLine(data, key, value) {
			return 0, notLineByLine(f.path())
		}
		at = key.Line
	}
	if at == 0 {
		return 0, notLineByLine(f.path())
	}
	return at, nil
}

func beforeStages(lines [][]byte, root *yaml.Node) int {
	key, _ := entry(root, "stages")
	if key == nil {
		return len(lines)
	}
	at := key.Line - 1
	for at > 0 && bytes.HasPrefix(bytes.TrimLeft(lines[at-1], " "), []byte("#")) {
		at--
	}
	return at
}

func scalarLine(key, value, tag string) string {
	out, _ := yaml.Marshal(&yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		{Kind: yaml.ScalarNode, Tag: tag, Value: value},
	}})
	return strings.TrimSuffix(string(out), "\n")
}

func lineAt(data []byte, n int) []byte {
	lines := linesOf(data)
	if n < 1 || n > len(lines) {
		return nil
	}
	return lines[n-1]
}

func linesOf(data []byte) [][]byte {
	lines := bytes.SplitAfter(data, []byte("\n"))
	if n := len(lines); n > 0 && len(lines[n-1]) == 0 {
		lines = lines[:n-1]
	}
	if last := len(lines) - 1; last >= 0 && !bytes.HasSuffix(lines[last], []byte("\n")) {
		lines[last] = append(slices.Clip(lines[last]), '\n')
	}
	return lines
}
