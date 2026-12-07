package config

import (
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// FormStage is a stage as a fieldset of the job form: Was is its name when
// the form was opened, empty for a new stage, and Needs and RunsOn are
// lists joined with commas.
type FormStage struct {
	Was, Name, Run, Needs, RunsOn string
}

func stageRows(n *yaml.Node) ([]FormStage, bool) {
	pairs, ok := mappingOf(n)
	var rows []FormStage
	for i := 0; ok && i+1 < len(pairs); i += 2 {
		var row FormStage
		row, ok = stageRow(pairs[i], pairs[i+1])
		rows = append(rows, row)
	}
	return rows, ok
}

func stageRow(key, value *yaml.Node) (FormStage, bool) {
	row := FormStage{Was: key.Value, Name: key.Value}
	fields, ok := mappingOf(value)
	ok = ok && key.Kind == yaml.ScalarNode
	for i := 0; ok && i+1 < len(fields); i += 2 {
		v := fields[i+1]
		switch fields[i].Value {
		case "run":
			ok = v.Kind == yaml.ScalarNode
			row.Run = v.Value
		case "needs":
			row.Needs, ok = labelList(v)
		case "runs_on":
			row.RunsOn, ok = labelList(v)
		}
	}
	return row, ok
}

func labelList(n *yaml.Node) (string, bool) {
	if n.Kind == yaml.ScalarNode && n.Tag != "!!null" {
		v, ok := scalar(n)
		return v, ok && !strings.Contains(v, ",")
	}
	items, ok := scalars(n)
	return strings.Join(items, ", "), ok && !slices.ContainsFunc(items, func(s string) bool { return strings.Contains(s, ",") })
}

func cleanStages(rows []FormStage) []FormStage {
	var out []FormStage
	renamed := map[string]string{}
	for _, s := range rows {
		s = FormStage{Was: strings.TrimSpace(s.Was), Name: strings.TrimSpace(s.Name), Run: s.Run,
			Needs: strings.Join(splitList(s.Needs), ", "), RunsOn: strings.Join(splitList(s.RunsOn), ", ")}
		if s == (FormStage{Was: s.Was}) {
			continue
		}
		if s.Was != "" && s.Was != s.Name {
			renamed[s.Was] = s.Name
		}
		out = append(out, s)
	}
	for i, s := range out {
		needs := splitList(s.Needs)
		for j, need := range needs {
			if to, ok := renamed[need]; ok {
				needs[j] = to
			}
		}
		out[i].Needs = strings.Join(needs, ", ")
	}
	return out
}

func checkStageRows(rows []FormStage) error {
	names := make([]string, 0, len(rows))
	for _, s := range rows {
		names = append(names, s.Name)
	}
	return checkNames("stage", names)
}

func stagesNode(old *yaml.Node, rows []FormStage) *yaml.Node {
	m := &yaml.Node{Kind: yaml.MappingNode}
	for _, s := range rows {
		stage := &yaml.Node{Kind: yaml.MappingNode}
		if old != nil && s.Was != "" {
			if _, v := entry(old, s.Was); v != nil && v.Kind == yaml.MappingNode {
				stage = v
			}
		}
		stage.Style &^= yaml.FlowStyle
		setStageField(stage, "run", runNode(stage, s.Run))
		setStageField(stage, "needs", listNode(splitList(s.Needs), false))
		setStageField(stage, "runs_on", listNode(splitList(s.RunsOn), true))
		m.Content = append(m.Content, str(s.Name), stage)
	}
	return m
}

func runNode(stage *yaml.Node, run string) *yaml.Node {
	if _, now := entry(stage, "run"); now != nil && now.Kind == yaml.ScalarNode && now.Value == run {
		return now
	}
	if run == "" {
		return nil
	}
	n := str(run)
	if strings.Contains(run, "\n") {
		n.Style = yaml.LiteralStyle
	}
	return n
}

func listNode(items []string, oneAlone bool) *yaml.Node {
	switch {
	case len(items) == 0:
		return nil
	case oneAlone && len(items) == 1:
		return str(items[0])
	}
	return flowStrings(items)
}

func setStageField(stage *yaml.Node, key string, value *yaml.Node) {
	for i := 0; i+1 < len(stage.Content); i += 2 {
		if stage.Content[i].Value != key {
			continue
		}
		if value == nil {
			stage.Content = slices.Delete(stage.Content, i, i+2)
			return
		}
		if !sameList(stage.Content[i+1], value) {
			stage.Content[i+1] = value
		}
		return
	}
	if value != nil {
		stage.Content = append(stage.Content, str(key), value)
	}
}

func sameList(now, value *yaml.Node) bool {
	if now == value {
		return true
	}
	a, okA := labelList(now)
	b, okB := labelList(value)
	return okA && okB && a == b
}
