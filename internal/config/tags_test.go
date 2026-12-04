package config

import (
	"strings"
	"testing"
)

func webhookTags(t *testing.T, tags string) *Webhook {
	t.Helper()
	j, err := ParseJob("rel.yml", []byte("name: rel\ntriggers:\n  webhook:\n    repo: o/r\n    tags: "+tags+"\nstages:\n  s: {run: true}\n"))
	if err != nil {
		t.Fatal(err)
	}
	return j.Triggers.Webhook
}

func TestAWebhooksTagListIsItsIncludeAndTheMappingMatchesTheSame(t *testing.T) {
	list := webhookTags(t, `["v*", "release/*"]`)
	mapping := webhookTags(t, `{include: ["v*", "release/*"]}`)
	for tag, want := range map[string]bool{"v1.2.0": true, "release/2026": true, "release/a/b": false, "1.2.0": false} {
		if list.WatchesTag(tag) != want || mapping.WatchesTag(tag) != want {
			t.Errorf("tag %s: list %v, mapping %v, want %v", tag, list.WatchesTag(tag), mapping.WatchesTag(tag), want)
		}
	}
	if list.Watches("main") || mapping.Watches("main") {
		t.Error("a webhook with tags alone watches a branch")
	}
}

func TestATagBuildsWhenAnIncludeMatchesAndNoExcludeDoes(t *testing.T) {
	cases := map[string]struct {
		tags string
		want map[string]bool
	}{
		"include only": {`{include: ["v*"]}`, map[string]bool{"v1": true, "v1-rc1": true, "nightly": false}},
		"exclude only": {`{exclude: ["*-rc*"]}`, map[string]bool{"v1": true, "nightly": true, "v1-rc1": false}},
		"both, exclude wins": {`{include: ["v*"], exclude: ["*-rc*", "v0.*"]}`,
			map[string]bool{"v1": true, "v1-rc1": false, "v0.9": false, "nightly": false}},
		"every tag":  {`true`, map[string]bool{"v1": true, "anything": true}},
		"no tag":     {`false`, map[string]bool{"v1": false}},
		"empty list": {`[]`, map[string]bool{"v1": false}},
	}
	for name, c := range cases {
		w := webhookTags(t, c.tags)
		for tag, want := range c.want {
			if got := w.WatchesTag(tag); got != want {
				t.Errorf("%s: tag %s built %v, want %v", name, tag, got, want)
			}
		}
	}
}

func TestATagFilterThatCannotBeReadIsRefused(t *testing.T) {
	for _, tags := range []string{`["v["]`, `{include: ["v["]}`, `{exclude: ["["]}`, `{include: []}`, `{only: ["v*"]}`, `yes please`, `{include: "v*"}`, `[[v]]`} {
		_, err := ParseJob("rel.yml", []byte("name: rel\ntriggers:\n  webhook:\n    repo: o/r\n    tags: "+tags+"\nstages:\n  s: {run: true}\n"))
		if err == nil {
			t.Errorf("tags: %s was taken", tags)
		}
	}
	_, err := ParseJob("site.yml", []byte("name: site\nmultibranch: {repo: acme/site, tags: {exclude: [\"v[\"]}}\n"))
	if err == nil || !strings.Contains(err.Error(), "multibranch.tags") || !strings.Contains(err.Error(), "v[") {
		t.Fatalf("a bad multibranch tag pattern: %v", err)
	}
	_, err = ParseJob("acme.yml", []byte("name: acme\nowner: {login: acme, token: GH, tags: {include: [\"[\"]}}\n"))
	if err == nil || !strings.Contains(err.Error(), "owner.tags") {
		t.Fatalf("a bad owner tag pattern: %v", err)
	}
}

func TestAMultibranchOrOwnerJobBuildsEveryTagUnlessToldOtherwise(t *testing.T) {
	for file, body := range map[string]string{"site.yml": "name: site\nmultibranch: {repo: acme/site}\n", "acme.yml": "name: acme\nowner: {login: acme, token: GH}\n"} {
		j, err := ParseJob(file, []byte(body))
		if err != nil {
			t.Fatal(err)
		}
		m := j.Multibranch
		if j.Owner != nil {
			m = &j.Owner.Settings
		}
		if !m.Builds(KindTag) || !m.Tags.Matches("v1.2.0") || !m.Tags.Matches("anything") {
			t.Errorf("%s: tags %+v do not build every tag", j.Name, m.Tags)
		}
	}
	off, err := ParseJob("site.yml", []byte("name: site\nmultibranch: {repo: acme/site, tags: false}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if off.Multibranch.Builds(KindTag) || off.Multibranch.Tags.Matches("v1") {
		t.Error("tags: false still builds tags")
	}
	some, err := ParseJob("acme.yml", []byte("name: acme\nowner: {login: acme, token: GH, tags: {include: [\"v*\"], exclude: [\"*-rc*\"]}}\n"))
	if err != nil {
		t.Fatal(err)
	}
	node := some.Node(RepoRecord{Owner: "acme", Key: "site", Repo: "acme/site", State: RepoLive})
	if !node.Multibranch.Tags.Matches("v2") || node.Multibranch.Tags.Matches("v2-rc1") || node.Multibranch.Tags.Matches("nightly") {
		t.Errorf("a repo of the owner job has tags %+v", node.Multibranch.Tags)
	}
}

func TestABranchNamedTagsNeverTakesTheTagsChildsKey(t *testing.T) {
	if key := ChildKey("tags", func(string) bool { return false }); key == TagsKey {
		t.Fatalf("branch tags has key %q", key)
	}
}

func tagsChildOf(t *testing.T, file, body string) *Job {
	t.Helper()
	j, err := ParseJob(file, []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if j.Owner != nil {
		j = j.Node(RepoRecord{Owner: "acme", Key: "site", Repo: "acme/site", State: RepoLive})
	}
	return j.Child(ChildRecord{Parent: j.Name, Key: TagsKey, Kind: KindTag, State: ChildLive})
}

func TestTagsKeepOfAMultibranchOrOwnerJobIsTheRuleOfItsTagsChildAlone(t *testing.T) {
	for file, body := range map[string]string{
		"site.yml": "name: site\nkeep: {builds: 50, days: 30}\nmultibranch: {repo: acme/site, tags: {include: [\"v*\"], keep: {builds: 2, days: 1, artifacts_days: 0}}}\n",
		"acme.yml": "name: acme\nkeep: {builds: 50, days: 30}\nowner: {login: acme, token: GH, tags: {include: [\"v*\"], keep: {builds: 2, days: 1, artifacts_days: 0}}}\n",
	} {
		c := tagsChildOf(t, file, body)
		k := c.TagKeep()
		if k == nil || k.Builds != 2 || k.Days == nil || *k.Days != 1 || k.ArtifactsDays == nil || *k.ArtifactsDays != 0 {
			t.Fatalf("%s: the tags' child has tags.keep %+v", file, k)
		}
		if !c.Multibranch.Tags.Matches("v1") || c.Multibranch.Tags.Matches("nightly") {
			t.Errorf("%s: keep beside include changed which tags build", file)
		}
		branch := *c
		branch.Origin = &ChildRecord{Key: "main", Kind: KindBranch, Branch: "main"}
		if branch.TagKeep() != nil {
			t.Errorf("%s: a branch's child has a tags.keep", file)
		}
	}
	plain := tagsChildOf(t, "site.yml", "name: site\nmultibranch: {repo: acme/site, tags: [\"v*\"]}\n")
	if plain.TagKeep() != nil {
		t.Fatalf("a job with no tags.keep has %+v", plain.TagKeep())
	}
	noDays := tagsChildOf(t, "site.yml", "name: site\nmultibranch: {repo: acme/site, tags: {keep: {builds: 3, artifacts_days: 7}}}\n")
	if k := noDays.TagKeep(); k == nil || k.Days != nil || *k.ArtifactsDays != 7 || !noDays.Multibranch.Tags.Matches("anything") {
		t.Fatalf("tags: {keep: ...} alone: %+v, filter %+v", k, noDays.Multibranch.Tags)
	}
}

func TestATagsKeepThatCannotHoldIsRefused(t *testing.T) {
	for keep, want := range map[string]string{
		`{builds: 0, days: 1}`:                     "builds",
		`{days: 1}`:                                "builds",
		`{builds: 2, days: -1}`:                    "days",
		`{builds: 2}`:                              "days or artifacts_days",
		`{builds: 2, artifacts_days: -1}`:          "artifacts_days",
		`{builds: 2, days: 3, artifacts_days: 3}`:  "artifacts_days",
		`{builds: 2, days: 1, months: 1}`:          "months",
		`{builds: two, days: 1}`:                   "builds",
		`[2, 1]`:                                   "tags.keep",
		`{builds: 2, days: 1, artifacts_days: []}`: "artifacts_days",
	} {
		_, err := ParseJob("site.yml", []byte("name: site\nmultibranch: {repo: acme/site, tags: {keep: "+keep+"}}\n"))
		if err == nil || !strings.Contains(err.Error(), "tags") || !strings.Contains(err.Error(), want) {
			t.Errorf("tags.keep %s: %v, want an error naming %s", keep, err, want)
		}
	}
	_, err := ParseJob("acme.yml", []byte("name: acme\nowner: {login: acme, token: GH, tags: {keep: {builds: 0, days: 1}}}\n"))
	if err == nil || !strings.Contains(err.Error(), "owner.tags.keep") {
		t.Fatalf("an owner job's bad tags.keep: %v", err)
	}
	_, err = ParseJob("rel.yml", []byte("name: rel\ntriggers:\n  webhook:\n    repo: o/r\n    tags: {include: [\"v*\"], keep: {builds: 2, days: 1}}\nstages:\n  s: {run: true}\n"))
	if err == nil || !strings.Contains(err.Error(), "triggers.webhook.tags.keep") {
		t.Fatalf("a job's webhook took tags.keep: %v", err)
	}
}

func TestATagsKeepReadsAsTheLineThatSetsIt(t *testing.T) {
	one, zero := 1, 0
	for want, k := range map[string]TagKeep{
		"tags.keep: {builds: 2, days: 1}":                    {Builds: 2, Days: &one},
		"tags.keep: {builds: 3, artifacts_days: 0}":          {Builds: 3, ArtifactsDays: &zero},
		"tags.keep: {builds: 1, days: 1, artifacts_days: 0}": {Builds: 1, Days: &one, ArtifactsDays: &zero},
	} {
		if got := k.String(); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
