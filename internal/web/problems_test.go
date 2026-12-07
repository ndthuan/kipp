package web

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/ndthuan/kipp/internal/config"
	"github.com/ndthuan/kipp/internal/store"
)

func TestAStagesLogCarriesItsProblemsForThePageScript(t *testing.T) {
	e := site(t)
	jobs := t.TempDir()
	job := "name: rules\nstages:\n  test:\n    run: 'echo \"--- FAIL: TestX\"'\n    problems:\n      match: ['^--- FAIL:']\n      builtin: false\n  plain: {run: 'echo ok'}\n"
	must(t, os.WriteFile(filepath.Join(jobs, "rules.yml"), []byte(job), 0o600))
	snap, err := config.Load(jobs)
	must(t, err)
	e.d.SetSnapshot(snap)
	c := e.login(t, "admin")
	id := e.build(t, c, "rules", nil)
	eq(t, "status", e.wait(t, id).Status, store.Success)
	_, page := get(t, c, e.srv.URL+e.at(t, id))
	contains(t, page,
		`<pre data-log="/api/v1/builds/1/stages/test/log" data-rules="{&#34;match&#34;:[&#34;^--- FAIL:&#34;],&#34;builtin&#34;:false}" data-matcher="/static/matcher.js?v=`,
		`<span data-slow hidden></span>`,
		`<pre data-log="/api/v1/builds/1/stages/plain/log" tabindex="0">`,
		`<label class="check" data-debug-toggle hidden><input type="checkbox" data-debug> Show debug</label>`,
		`src="/static/loglines.js?v=`, `src="/static/build.js?v=`)
}

func TestAnAddMaskValueReachesNeitherTheDownloadNorTheChunksNorTheStream(t *testing.T) {
	e := site(t)
	jobs := t.TempDir()
	job := "name: masked\nstages:\n  s:\n    run: |\n      echo \"::add-mask::value-to-hide-9\"\n      echo \"after value-to-hide-9\"\n"
	must(t, os.WriteFile(filepath.Join(jobs, "masked.yml"), []byte(job), 0o600))
	snap, err := config.Load(jobs)
	must(t, err)
	e.d.SetSnapshot(snap)
	c := e.login(t, "admin")
	id := e.build(t, c, "masked", nil)
	eq(t, "status", e.wait(t, id).Status, store.Success)
	log := e.srv.URL + "/api/v1/builds/" + strconv.FormatInt(id, 10) + "/stages/s/log"
	for _, u := range []string{log + "?download=true", log + "?download=true&timestamps=true", log + "?offset=0", log + "/events?offset=0", log + "/events?offset=0&timestamps=true"} {
		_, body := get(t, c, u)
		contains(t, body, "::add-mask::***", "after ***")
		lacks(t, body, "value-to-hide-9")
	}
}
