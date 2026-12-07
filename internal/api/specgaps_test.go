package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ndthuan/kipp/internal/store"
)

func TestEveryOperationThatReadsABodyAnswersOneOverTheLimitWith413(t *testing.T) {
	e := newEnv(t)
	big := `{"yaml": "` + strings.Repeat("a", 2*MaxBody) + `"}`
	for _, op := range [][2]string{
		{"POST", "/api/v1/jobs"},
		{"PUT", "/api/v1/jobs/smoke/definition"},
		{"POST", "/api/v1/admin/job-conflicts/smoke/resolve"},
		{"POST", "/api/v1/admin/quiet/rerun"},
		{"POST", "/api/v1/admin/upgrade"},
		{"POST", "/api/v1/admin/upgrade/rollback"},
		{"POST", "/api/v1/admin/upgrade/dry-run"},
		{"POST", "/api/v1/jobs/smoke/builds"},
	} {
		e.asProblem(t, 413, "too_large", e.admin, op[0], op[1], big)
	}
}

func TestAnArtifactNotModifiedSinceIsA304WithNoBody(t *testing.T) {
	e := newEnv(t)
	id := e.kept(t, "smoke", store.Success, "s", map[string]string{"app.js": "js"})
	path := "/api/v1/builds/" + itoa64(id) + "/stages/s/artifacts/app.js"
	_, h := e.call(t, 200, e.viewer, "GET", path, "")
	modified := h.Get("Last-Modified")
	if modified == "" {
		t.Fatal("the file says no Last-Modified")
	}
	text, _ := e.call(t, http.StatusNotModified, e.viewer, "GET", path, "", "If-Modified-Since", modified)
	eq(t, "body", text, "")
}
