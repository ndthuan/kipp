package docker

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/ndthuan/kipp/internal/engine/docker/dockertest"
)

type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  []byte
}

func newTestCA(t *testing.T) *testCA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test ca"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return &testCA{cert: cert, key: key, pem: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})}
}

func (ca *testCA) issue(t *testing.T, serial int64, usage x509.ExtKeyUsage) (certPEM, keyPEM []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: "127.0.0.1"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{usage}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	kder, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kder})
}

func fromMemory(files map[string][]byte, asked *[]string) func(string) ([]byte, error) {
	return func(name string) ([]byte, error) {
		*asked = append(*asked, name)
		data, ok := files[name]
		if !ok {
			return nil, errors.New(name + ": not there")
		}
		return data, nil
	}
}

func TestATCPEngineIsReachedWithTLSMaterialItsReaderGivesAndNoFileIsRead(t *testing.T) {
	ca := newTestCA(t)
	serverCert, serverKey := ca.issue(t, 2, x509.ExtKeyUsageServerAuth)
	clientCert, clientKey := ca.issue(t, 3, x509.ExtKeyUsageClientAuth)
	pair, err := tls.X509KeyPair(serverCert, serverKey)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca.cert)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.TLS.PeerCertificates) == 0 {
			http.Error(w, "no client certificate", http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`{"Os":"linux","Arch":"amd64","Version":"27.0.0"}`))
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{pair}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool, MinVersion: tls.VersionTLS12}
	srv.StartTLS()
	defer srv.Close()

	var asked []string
	files := map[string][]byte{"secret:CA": ca.pem, "secret:CERT": clientCert, "secret:KEY": clientKey}
	o := Options{TLSCA: "secret:CA", TLSCert: "secret:CERT", TLSKey: "secret:KEY", Read: fromMemory(files, &asked)}
	c, err := Dial(context.Background(), "tcp://"+srv.Listener.Addr().String(), o)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	v, err := c.Version(context.Background())
	if err != nil || v.Os != "linux" {
		t.Fatal(v, err)
	}
	slices.Sort(asked)
	if !slices.Equal(asked, []string{"secret:CA", "secret:CERT", "secret:KEY"}) {
		t.Fatalf("read %v", asked)
	}
}

func TestAnSSHKeyComesFromItsReaderWhenOneIsGiven(t *testing.T) {
	e := dockertest.New(t)
	data := dockertest.SSHKey(t)
	signer, err := ssh.ParsePrivateKey(data)
	if err != nil {
		t.Fatal(err)
	}
	pub := signer.PublicKey()
	srv := newSSHD(t, pub)
	known := knownHostsFile(t, srv.addr, srv.hostKey)
	var asked []string
	o := Options{SSHKey: "secret:BOX_KEY", KnownHosts: known, Read: fromMemory(map[string][]byte{"secret:BOX_KEY": data}, &asked)}
	c, err := Dial(context.Background(), "ssh://builder@"+srv.addr+"?socket="+e.Socket, o)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if _, err := c.Version(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(asked, []string{"secret:BOX_KEY"}) {
		t.Fatalf("read %v", asked)
	}
}

func TestEachKindOfEngineMaterialIsParsedAndOneThatIsNotSaysWhatItShouldBe(t *testing.T) {
	ca := newTestCA(t)
	cert, key := ca.issue(t, 2, x509.ExtKeyUsageClientAuth)
	_, otherKey := ca.issue(t, 3, x509.ExtKeyUsageClientAuth)
	good := map[Material][]byte{SSHKey: dockertest.SSHKey(t), TLSCA: ca.pem, TLSCert: cert, TLSKey: key}
	for m, data := range good {
		if err := CheckMaterial(m, data); err != nil {
			t.Errorf("%s: %v", m, err)
		}
	}
	wrong := map[Material]string{
		SSHKey:  "an ssh private key without a passphrase",
		TLSCA:   "a PEM certificate",
		TLSCert: "a PEM certificate",
		TLSKey:  "a PEM private key",
	}
	for m, want := range wrong {
		if err := CheckMaterial(m, []byte("not a key")); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", m, err, want)
		}
	}
	if err := CheckMaterial(TLSCert, key); err == nil {
		t.Error("a private key passed as a certificate")
	}
	if err := CheckPair(cert, key); err != nil {
		t.Error(err)
	}
	if err := CheckPair(cert, otherKey); err == nil || !strings.Contains(err.Error(), "the client certificate and key are not a pair") {
		t.Error(err)
	}
}
