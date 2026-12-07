package config

import (
	"bytes"
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// FormParam is a param as a row of the job form: Options is the param's
// options joined with commas.
type FormParam struct {
	Name, Type, Default, Options, Description string
}

// FormEnv is an entry of the job's env as a row of the job form.
type FormEnv struct {
	Name, Value string
}

type formBlock interface {
	name() string
	read(root *yaml.Node, f *Form)
	set(data []byte, f Form) ([]byte, error)
}

type blockOf[T comparable] struct {
	key   string
	field func(*Form) (*[]T, *bool)
	rows  func(*yaml.Node) ([]T, bool)
	clean func([]T) []T
	check func([]T) error
	node  func(old *yaml.Node, rows []T) *yaml.Node
}

var blocks = []formBlock{
	blockOf[FormParam]{key: "params", field: func(f *Form) (*[]FormParam, *bool) { return &f.Params, &f.EditParams },
		rows: paramRows, clean: canonParams, check: checkParamRows, node: anew(paramsNode)},
	blockOf[FormEnv]{key: "env", field: func(f *Form) (*[]FormEnv, *bool) { return &f.Env, &f.EditEnv },
		rows: envRows, clean: dropEmptyEnv, check: checkEnvRows, node: anew(envNode)},
	blockOf[string]{key: "secrets", field: func(f *Form) (*[]string, *bool) { return &f.Secrets, &f.EditSecrets },
		rows: scalars, clean: dropEmpty, check: func(names []string) error { return checkNames("secret", names) }, node: anew(flowStrings)},
	blockOf[FormStage]{key: "stages", field: func(f *Form) (*[]FormStage, *bool) { return &f.Stages, &f.EditStages },
		rows: stageRows, clean: cleanStages, check: checkStageRows, node: stagesNode},
}

func anew[T any](node func([]T) *yaml.Node) func(*yaml.Node, []T) *yaml.Node {
	return func(_ *yaml.Node, rows []T) *yaml.Node { return node(rows) }
}

func (b blockOf[T]) name() string { return b.key }

func (b blockOf[T]) read(root *yaml.Node, f *Form) {
	rows, edit := b.field(f)
	*edit = true
	if _, value := entry(root, b.key); value != nil {
		*rows, *edit = b.rows(value)
	}
}

func (b blockOf[T]) set(data []byte, f Form) ([]byte, error) {
	sent, edit := b.field(&f)
	if !*edit {
		return data, nil
	}
	posted := b.clean(*sent)
	if err := b.check(posted); err != nil {
		return nil, err
	}
	root, err := rootOf(data)
	if err != nil {
		return nil, err
	}
	key, value := entry(root, b.key)
	var now []T
	if value != nil {
		var ok bool
		if now, ok = b.rows(value); !ok {
			return nil, notLineByLine(b.key)
		}
	}
	if slices.Equal(now, posted) {
		return data, nil
	}
	lines := linesOf(data)
	text, err := blockText(b.key, b.node(value, posted), indentOf(value))
	if err != nil {
		return nil, err
	}
	if key == nil {
		return bytes.Join(slices.Insert(lines, beforeStages(lines, root), text...), nil), nil
	}
	start, end := blockSpan(lines, root, key)
	return bytes.Join(slices.Replace(lines, start, end, text...), nil), nil
}

func blockText(key string, value *yaml.Node, indent int) ([][]byte, error) {
	if len(value.Content) == 0 {
		return nil, nil
	}
	uncomment(value)
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(indent)
	err := enc.Encode(&yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, value}})
	if err == nil {
		err = enc.Close()
	}
	if err != nil {
		return nil, err
	}
	return linesOf(buf.Bytes()), nil
}

func indentOf(value *yaml.Node) int {
	if value != nil && value.Kind == yaml.MappingNode && value.Style&yaml.FlowStyle == 0 && len(value.Content) > 0 && value.Content[0].Column > 1 {
		return value.Content[0].Column - 1
	}
	return 2
}

func blockSpan(lines [][]byte, root, key *yaml.Node) (start, end int) {
	start, end = key.Line-1, len(lines)
	for i := 0; i+2 < len(root.Content); i += 2 {
		if root.Content[i] == key {
			end = root.Content[i+2].Line - 1
		}
	}
	for end > start+1 {
		line := lines[end-1]
		if len(bytes.TrimSpace(line)) != 0 && line[0] != '#' {
			break
		}
		end--
	}
	return start, end
}

// FormComments names the blocks of the job form (params, env, secrets,
// stages) whose text holds a comment, which a change of the block loses.
func FormComments(data []byte) map[string]bool {
	root, err := rootOf(data)
	if err != nil {
		return nil
	}
	out := map[string]bool{}
	for _, b := range blocks {
		if key, value := entry(root, b.name()); key != nil && (key.LineComment != "" || commented(value)) {
			out[b.name()] = true
		}
	}
	return out
}

func uncomment(n *yaml.Node) {
	n.HeadComment, n.LineComment, n.FootComment = "", "", ""
	for _, c := range n.Content {
		uncomment(c)
	}
}

func commented(n *yaml.Node) bool {
	if n.HeadComment != "" || n.LineComment != "" || n.FootComment != "" {
		return true
	}
	return slices.ContainsFunc(n.Content, commented)
}

func scalar(n *yaml.Node) (string, bool) {
	if n == nil {
		return "", true
	}
	if n.Kind != yaml.ScalarNode || strings.ContainsAny(n.Value, "\r\n") {
		return "", false
	}
	if n.Tag == "!!null" {
		return "", true
	}
	return n.Value, true
}

func scalars(n *yaml.Node) ([]string, bool) {
	if n == nil || n.Kind == yaml.ScalarNode && n.Tag == "!!null" {
		return nil, true
	}
	if n.Kind != yaml.SequenceNode {
		return nil, false
	}
	out := make([]string, 0, len(n.Content))
	for _, item := range n.Content {
		v, ok := scalar(item)
		if !ok || item.Tag == "!!null" {
			return nil, false
		}
		out = append(out, v)
	}
	return out, true
}

func mappingOf(n *yaml.Node) ([]*yaml.Node, bool) {
	switch {
	case n.Kind == yaml.ScalarNode && n.Tag == "!!null":
		return nil, true
	case n.Kind != yaml.MappingNode:
		return nil, false
	}
	return n.Content, true
}

func paramRows(n *yaml.Node) ([]FormParam, bool) {
	pairs, ok := mappingOf(n)
	var rows []FormParam
	for i := 0; ok && i+1 < len(pairs); i += 2 {
		var row FormParam
		row, ok = paramRow(pairs[i], pairs[i+1])
		rows = append(rows, row)
	}
	return canonParams(rows), ok
}

func paramRow(key, value *yaml.Node) (FormParam, bool) {
	row := FormParam{Name: key.Value}
	fields, ok := mappingOf(value)
	ok = ok && key.Kind == yaml.ScalarNode
	for i := 0; ok && i+1 < len(fields); i += 2 {
		v := fields[i+1]
		switch fields[i].Value {
		case "type":
			row.Type, ok = scalar(v)
		case "default":
			row.Default, ok = scalar(v)
		case "description":
			row.Description, ok = scalar(v)
		case "options":
			var options []string
			options, ok = scalars(v)
			ok = ok && !slices.ContainsFunc(options, func(o string) bool { return strings.Contains(o, ",") })
			row.Options = strings.Join(options, ", ")
		default:
			ok = false
		}
	}
	return row, ok
}

func canonParams(rows []FormParam) []FormParam {
	var out []FormParam
	for _, p := range rows {
		p = FormParam{Name: strings.TrimSpace(p.Name), Type: strings.TrimSpace(p.Type), Default: p.Default,
			Options: strings.Join(splitList(p.Options), ", "), Description: p.Description}
		if p == (FormParam{Type: p.Type}) {
			continue
		}
		if p.Type == "" {
			p.Type = "string"
		}
		if p.Type == "bool" && p.Default == "" {
			p.Default = "false"
		}
		out = append(out, p)
	}
	return out
}

func splitList(s string) []string {
	var out []string
	for part := range strings.SplitSeq(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func checkParamRows(rows []FormParam) error {
	names := make([]string, 0, len(rows))
	for _, p := range rows {
		if strings.ContainsAny(p.Default+p.Description, "\r\n") {
			return refused("param %s: one line only; a longer one is written in YAML", p.Name)
		}
		names = append(names, p.Name)
	}
	return checkNames("param", names)
}

func checkNames(what string, names []string) error {
	var errs []error
	for i, name := range names {
		switch {
		case name == "":
			errs = append(errs, fmt.Errorf("a %s with no name", what))
		case slices.Index(names, name) < i:
			errs = append(errs, fmt.Errorf("%s %s twice", what, name))
		}
	}
	if len(errs) > 0 {
		return &Errors{Items: errs}
	}
	return nil
}

func paramsNode(rows []FormParam) *yaml.Node {
	m := &yaml.Node{Kind: yaml.MappingNode}
	for _, p := range rows {
		fields := &yaml.Node{Kind: yaml.MappingNode}
		add := func(key string, value *yaml.Node) {
			fields.Content = append(fields.Content, str(key), value)
		}
		if p.Type != "string" {
			add("type", str(p.Type))
		}
		if options := splitList(p.Options); len(options) > 0 {
			add("options", flowStrings(options))
		}
		if p.Default != "" && (p.Type != "bool" || p.Default != "false") {
			add("default", str(p.Default))
		}
		if p.Description != "" {
			add("description", str(p.Description))
		}
		if len(fields.Content) == 0 {
			fields.Style = yaml.FlowStyle
		}
		m.Content = append(m.Content, str(p.Name), fields)
	}
	return m
}

func envRows(n *yaml.Node) ([]FormEnv, bool) {
	pairs, ok := mappingOf(n)
	var rows []FormEnv
	for i := 0; ok && i+1 < len(pairs); i += 2 {
		var value string
		value, ok = scalar(pairs[i+1])
		ok = ok && pairs[i].Kind == yaml.ScalarNode
		rows = append(rows, FormEnv{Name: pairs[i].Value, Value: value})
	}
	return rows, ok
}

func dropEmptyEnv(rows []FormEnv) []FormEnv {
	var out []FormEnv
	for _, e := range rows {
		if e.Name = strings.TrimSpace(e.Name); e != (FormEnv{}) {
			out = append(out, e)
		}
	}
	return out
}

func checkEnvRows(rows []FormEnv) error {
	names := make([]string, 0, len(rows))
	for _, e := range rows {
		if strings.ContainsAny(e.Value, "\r\n") {
			return refused("env %s: one line only; a longer value is written in YAML", e.Name)
		}
		names = append(names, e.Name)
	}
	return checkNames("env entry", names)
}

func envNode(rows []FormEnv) *yaml.Node {
	m := &yaml.Node{Kind: yaml.MappingNode}
	for _, e := range rows {
		m.Content = append(m.Content, str(e.Name), str(e.Value))
	}
	return m
}

func dropEmpty(names []string) []string {
	var out []string
	for _, name := range names {
		if name = strings.TrimSpace(name); name != "" {
			out = append(out, name)
		}
	}
	return out
}

func str(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v} }

func flowStrings(items []string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle}
	for _, item := range items {
		n.Content = append(n.Content, str(item))
	}
	return n
}
