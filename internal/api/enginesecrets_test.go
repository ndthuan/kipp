package api

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"testing"

	"github.com/ndthuan/kipp/internal/config"
	"github.com/ndthuan/kipp/internal/store"
)

func testTLSKey(t *testing.T) []byte {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(t, err)
	der, err := x509.MarshalPKCS8PrivateKey(k)
	must(t, err)
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

func (e *env) engineReadingItsKeyFrom(t *testing.T, secret string) *person {
	t.Helper()
	ctx := context.Background()
	root := e.root(t)
	must(t, e.api.svc.SetSecretOf(ctx, root.u, root.sess, SecretInput{Name: secret, Kind: config.SecretFile, Data: testTLSKey(t)}))
	must(t, e.st.AddEngine(ctx, store.Engine{Name: "mac", Kind: "docker", URL: "tcp://192.0.2.1:2376", Labels: []string{"linux"}, Max: 1, Enabled: true,
		TLSCA: "/etc/kipp/ca.pem", TLSCert: "/etc/kipp/cert.pem", TLSKey: "secret:" + secret}))
	return root
}

func TestASecretAnEngineReadsIsNotDeletedAndTheRefusalNamesTheEngineAndTheFile(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	root := e.engineReadingItsKeyFrom(t, "DOCKER_KEY")
	err := e.api.svc.DeleteSecret(ctx, root.u, root.sess, "DOCKER_KEY")
	is(t, "the delete", err, ErrConflict)
	contains(t, err.Error(), "engine mac reads its tls key from")
	if _, err := e.st.Secret(ctx, "DOCKER_KEY"); err != nil {
		t.Fatalf("the secret went all the same: %v", err)
	}
	eq(t, "audit", e.lastAudit(t), "root secret.set DOCKER_KEY: new file")
	must(t, e.st.DeleteEngine(ctx, "mac"))
	must(t, e.api.svc.DeleteSecret(ctx, root.u, root.sess, "DOCKER_KEY"))
}

func TestASecretAnEngineReadsIsSetAgainOnlyAsTheFileTheEngineNeeds(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	root := e.engineReadingItsKeyFrom(t, "DOCKER_KEY")
	before, err := e.st.Secret(ctx, "DOCKER_KEY")
	must(t, err)
	for what, in := range map[string]SecretInput{
		"another kind":       {Name: "DOCKER_KEY", Kind: config.SecretText, Value: "an obvious test secret value"},
		"a file not the key": {Name: "DOCKER_KEY", Kind: config.SecretFile, Data: []byte("an obvious test file that is no key")},
	} {
		err := e.api.svc.SetSecretOf(ctx, root.u, root.sess, in)
		is(t, what, err, ErrBadInput)
		contains(t, err.Error(), "engine mac reads its tls key from")
	}
	after, err := e.st.Secret(ctx, "DOCKER_KEY")
	must(t, err)
	eq(t, "the stored secret", string(after), string(before))
	must(t, e.api.svc.SetSecretOf(ctx, root.u, root.sess, SecretInput{Name: "DOCKER_KEY", Kind: config.SecretFile, Data: testTLSKey(t)}))
	eq(t, "audit", e.lastAudit(t), "root secret.set DOCKER_KEY: replaced file")
	must(t, e.api.svc.SetSecretOf(ctx, root.u, root.sess, SecretInput{Name: "OTHER", Kind: config.SecretText, Value: "an obvious test secret value"}))
}
