package webhook

import (
	"context"
	"testing"

	"github.com/ndthuan/kipp/internal/store"
)

func TestADeliveryToTheNameAJobWasRenamedFromBuildsTheJob(t *testing.T) {
	srv, st := serverOpts(t, Options{
		Secret: func(_ context.Context, name string) (string, error) {
			if name == "GITHUB_WEBHOOK_SMOKE" {
				return "topsecret", nil
			}
			return "", store.ErrNotFound
		},
		Renamed: func(_ context.Context, name string) (string, error) {
			if name == "checks" || name == "plain" {
				return "smoke", nil
			}
			return "", nil
		},
	})
	if code, body := post(t, srv.URL+"/api/v1/hooks/github/checks", "push", sign("topsecret", push), push); code != 202 {
		t.Fatal(code, body)
	}
	bs, err := st.Builds(context.Background(), "smoke", 5)
	must(t, err)
	if len(bs) != 1 {
		t.Fatalf("builds of smoke: %+v", bs)
	}
	if code, body := post(t, srv.URL+"/api/v1/hooks/github/plain", "push", sign("topsecret", push), push); code != 401 {
		t.Fatalf("a job that serves under the old name is not taken for the new one: %d %s", code, body)
	}
}
