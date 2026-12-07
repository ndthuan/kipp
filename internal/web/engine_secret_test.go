package web

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/ndthuan/kipp/internal/api"
	"github.com/ndthuan/kipp/internal/config"
	"github.com/ndthuan/kipp/internal/engine/docker/dockertest"
)

func sealedAsIs(d *api.Deps) {
	d.Seal = func(_ string, v []byte) ([]byte, error) { return v, nil }
	d.Open = func(_ string, sealed []byte) ([]byte, error) { return sealed, nil }
}

func TestAnEngineIsAddedWithItsKeyOrTLSFromAFileSecretPickedFromAList(t *testing.T) {
	e := site(t, sealedAsIs)
	ctx := context.Background()
	sshKey := dockertest.SSHKey(t)
	cert, key := dockertest.CertAndKey(t)
	for name, value := range map[string][]byte{"BOX_KEY": sshKey, "CA": cert, "CERT": cert, "KEY": key} {
		must(t, e.st.PutSecretKind(ctx, name, config.SecretFile, "", value, []string{config.ScopeGlobal}))
	}
	must(t, e.st.PutSecretKind(ctx, "NOTE", config.SecretText, "", []byte("a text value"), []string{config.ScopeGlobal}))
	admin := e.login(t, "admin")
	_, page := get(t, admin, e.srv.URL+"/admin/runners")
	contains(t, page, `<datalist id="file-secrets">`, `<option value="secret:BOX_KEY">`, `<option value="secret:KEY">`,
		`name="ssh_key" value="" list="file-secrets"`, `name="tls_ca" value="" list="file-secrets"`,
		`name="tls_cert" value="" list="file-secrets"`, `name="tls_key" value="" list="file-secrets"`)
	lacks(t, page, `"secret:NOTE"`, "A tcp:// engine with TLS is added with kipp engine add")

	e.sudo(t, admin)
	res, page := e.form(t, admin, "/admin/runners/engines", url.Values{"name": {"box"}, "url": {"ssh://builder@192.0.2.1"}, "labels": {"linux"}, "max": {"1"}, "ssh_key": {"secret:NOTE"}})
	eq(t, "a text secret as the key", res.StatusCode, http.StatusBadRequest)
	contains(t, page, "ssh key: secret NOTE is a text secret; an engine reads a file secret", `value="secret:NOTE"`, `role="alert"`)

	res, _ = e.form(t, admin, "/admin/runners/engines", url.Values{"name": {"box"}, "url": {"ssh://builder@192.0.2.1"}, "labels": {"linux"}, "max": {"1"}, "ssh_key": {"secret:BOX_KEY"}})
	eq(t, "an ssh key from a secret", res.StatusCode, http.StatusSeeOther)
	res, _ = e.form(t, admin, "/admin/runners/engines", url.Values{"name": {"tls"}, "url": {"tcp://192.0.2.2:2376"}, "labels": {"linux"}, "max": {"1"},
		"tls_ca": {"secret:CA"}, "tls_cert": {"secret:CERT"}, "tls_key": {"secret:KEY"}})
	eq(t, "tls from secrets", res.StatusCode, http.StatusSeeOther)
	box, err := e.st.Engine(ctx, "box")
	must(t, err)
	tls, err := e.st.Engine(ctx, "tls")
	must(t, err)
	eq(t, "box", box.SSHKey, "secret:BOX_KEY")
	eq(t, "tls", tls.TLSCA+" "+tls.TLSCert+" "+tls.TLSKey, "secret:CA secret:CERT secret:KEY")
	contains(t, e.audit(t), "admin engine.add box ssh://builder@192.0.2.1, labels linux, max 1, enabled, ssh key secret:BOX_KEY")

	_, page = get(t, admin, e.srv.URL+"/admin/runners")
	lacks(t, page+e.audit(t), "PRIVATE KEY", "CERTIFICATE")
}
