package config

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// TagFilter says which pushed tags start builds: a tag matches when some
// Include pattern matches it (every tag when there is no Include) and no
// Exclude pattern does, so that an exclude wins. Off builds no tag. The
// patterns are path.Match's. Keep is the retention rule of a multibranch or
// owner job's tag builds, nil for none.
type TagFilter struct {
	Off              bool
	Include, Exclude []string
	Keep             *TagKeep
}

// TagKeep is the retention rule of the builds of the tags' child: the
// newest Builds ended builds stay whole, and any other loses its artifacts
// once older than ArtifactsDays and is removed once older than Days. A nil
// day count is that rule off. With a TagKeep kipp keeps no tag build
// itself, and the job's keep does not hold for the tags' child.
type TagKeep struct {
	Builds        int
	Days          *int
	ArtifactsDays *int
}

// Matches reports whether a push of tag starts a build.
func (f TagFilter) Matches(tag string) bool {
	if f.Off || matchesAny(f.Exclude, tag) {
		return false
	}
	return len(f.Include) == 0 || matchesAny(f.Include, tag)
}

const tagsShape = "a list of patterns like [\"v*\"], {include: [...], exclude: [...], keep: {...}}, true for every tag or false for none"

// UnmarshalYAML implements yaml.Unmarshaler. tags is a list (its patterns
// are the include, and an empty one builds no tag), a mapping of include,
// exclude and keep, or a boolean: true builds every tag, false none.
func (f *TagFilter) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.ScalarNode:
		on, err := strconv.ParseBool(n.Value)
		if err != nil || n.ShortTag() != "!!bool" {
			return fmt.Errorf("line %d: tags is %s", n.Line, tagsShape)
		}
		*f = TagFilter{Off: !on}
		return nil
	case yaml.SequenceNode:
		list, err := patterns(n)
		if err != nil {
			return err
		}
		*f = TagFilter{Include: list, Off: len(list) == 0}
		return nil
	case yaml.MappingNode:
		return f.fromMapping(n)
	}
	return fmt.Errorf("line %d: tags is %s", n.Line, tagsShape)
}

func (f *TagFilter) fromMapping(n *yaml.Node) error {
	var out TagFilter
	seen := map[string]bool{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		key, value := n.Content[i], n.Content[i+1]
		if seen[key.Value] {
			return fmt.Errorf("line %d: tags has %s twice", key.Line, key.Value)
		}
		seen[key.Value] = true
		var err error
		switch key.Value {
		case "include":
			out.Include, err = patterns(value)
			if err == nil && len(out.Include) == 0 {
				err = fmt.Errorf("line %d: tags.include is empty: leave it out for every tag, or say tags: false for none", key.Line)
			}
		case "exclude":
			out.Exclude, err = patterns(value)
		case "keep":
			out.Keep, err = tagKeep(value)
		default:
			err = fmt.Errorf("line %d: tags takes include, exclude and keep, not %s", key.Line, key.Value)
		}
		if err != nil {
			return err
		}
	}
	*f = out
	return nil
}

const tagKeepShape = "{builds: N, days: D, artifacts_days: A}"

func tagKeep(n *yaml.Node) (*TagKeep, error) {
	if n.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("line %d: tags.keep is %s", n.Line, tagKeepShape)
	}
	k := &TagKeep{Builds: -1}
	seen := map[string]bool{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		key, value := n.Content[i], n.Content[i+1]
		if seen[key.Value] {
			return nil, fmt.Errorf("line %d: tags.keep has %s twice", key.Line, key.Value)
		}
		seen[key.Value] = true
		if value.Kind != yaml.ScalarNode || value.ShortTag() != "!!int" {
			return nil, fmt.Errorf("line %d: tags.keep.%s is a whole number", value.Line, key.Value)
		}
		v, err := strconv.Atoi(value.Value)
		if err != nil {
			return nil, fmt.Errorf("line %d: tags.keep.%s is a whole number", value.Line, key.Value)
		}
		switch key.Value {
		case "builds":
			k.Builds = v
		case "days":
			k.Days = &v
		case "artifacts_days":
			k.ArtifactsDays = &v
		default:
			return nil, fmt.Errorf("line %d: tags.keep takes builds, days and artifacts_days, not %s", key.Line, key.Value)
		}
	}
	return k, nil
}

func patterns(n *yaml.Node) ([]string, error) {
	if n.Kind != yaml.SequenceNode {
		return nil, fmt.Errorf("line %d: a list of tag patterns, like [\"v*\"]", n.Line)
	}
	out := []string{}
	for _, item := range n.Content {
		if item.Kind != yaml.ScalarNode {
			return nil, fmt.Errorf("line %d: a tag pattern is a string, like \"v*\"", item.Line)
		}
		out = append(out, item.Value)
	}
	return out, nil
}

func (f TagFilter) check(where string) error {
	if err := f.Keep.check(where + ".keep"); err != nil {
		return err
	}
	for _, p := range append(slices.Clone(f.Include), f.Exclude...) {
		if _, err := path.Match(p, ""); err != nil || p == "" {
			return fmt.Errorf("%s: %q is not a name or a pattern path.Match reads", where, p)
		}
	}
	return nil
}

func (k *TagKeep) check(where string) error {
	switch {
	case k == nil:
		return nil
	case k.Builds < 1:
		return fmt.Errorf("%s.builds: how many of the newest tag builds always stay, 1 or more", where)
	case k.Days == nil && k.ArtifactsDays == nil:
		return fmt.Errorf("%s: days or artifacts_days, or the rule removes nothing", where)
	case k.Days != nil && *k.Days < 0:
		return fmt.Errorf("%s.days %d: 0 or more", where, *k.Days)
	case k.ArtifactsDays != nil && *k.ArtifactsDays < 0:
		return fmt.Errorf("%s.artifacts_days %d: 0 or more", where, *k.ArtifactsDays)
	case k.Days != nil && k.ArtifactsDays != nil && *k.ArtifactsDays >= *k.Days:
		return fmt.Errorf("%s.artifacts_days %d: under days (%d), or the build goes with its artifacts first", where, *k.ArtifactsDays, *k.Days)
	}
	return nil
}

// String is the rule as the line of a job file that sets it.
func (k TagKeep) String() string {
	parts := []string{"builds: " + strconv.Itoa(k.Builds)}
	if k.Days != nil {
		parts = append(parts, "days: "+strconv.Itoa(*k.Days))
	}
	if k.ArtifactsDays != nil {
		parts = append(parts, "artifacts_days: "+strconv.Itoa(*k.ArtifactsDays))
	}
	return "tags.keep: {" + strings.Join(parts, ", ") + "}"
}
