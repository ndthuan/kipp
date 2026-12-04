package docker

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"

	"golang.org/x/crypto/ssh"
)

// Material is a file an engine is reached with beyond its URL.
type Material string

// The materials of an engine: the ssh key of an ssh:// engine, and the CA,
// client certificate and client key of a tcp:// one.
const (
	SSHKey  Material = "ssh key"
	TLSCA   Material = "tls ca"
	TLSCert Material = "tls cert"
	TLSKey  Material = "tls key"
)

// CheckMaterial says why data cannot be the material m, or nil.
func CheckMaterial(m Material, data []byte) error {
	switch m {
	case SSHKey:
		if _, err := ssh.ParsePrivateKey(data); err != nil {
			return fmt.Errorf("the ssh key is not an ssh private key without a passphrase: %w", err)
		}
	case TLSCA:
		if !x509.NewCertPool().AppendCertsFromPEM(data) {
			return errors.New("the tls ca is not a PEM certificate")
		}
	case TLSCert:
		if _, err := firstCertificate(data); err != nil {
			return fmt.Errorf("the tls cert is not a PEM certificate: %w", err)
		}
	case TLSKey:
		if err := privateKey(data); err != nil {
			return fmt.Errorf("the tls key is not a PEM private key: %w", err)
		}
	default:
		return fmt.Errorf("no engine material called %q", m)
	}
	return nil
}

// CheckPair says why cert and key, both PEM, are not one client
// certificate and its key, or nil.
func CheckPair(cert, key []byte) error {
	if _, err := tls.X509KeyPair(cert, key); err != nil {
		return fmt.Errorf("the client certificate and key are not a pair: %w", err)
	}
	return nil
}

func firstCertificate(data []byte) (*x509.Certificate, error) {
	for {
		var b *pem.Block
		b, data = pem.Decode(data)
		if b == nil {
			return nil, errors.New("no CERTIFICATE block")
		}
		if b.Type == "CERTIFICATE" {
			return x509.ParseCertificate(b.Bytes)
		}
	}
}

func privateKey(data []byte) error {
	for {
		var b *pem.Block
		b, data = pem.Decode(data)
		if b == nil {
			return errors.New("no PRIVATE KEY block")
		}
		if _, err := x509.ParsePKCS8PrivateKey(b.Bytes); err == nil {
			return nil
		}
		if _, err := x509.ParsePKCS1PrivateKey(b.Bytes); err == nil {
			return nil
		}
		if _, err := x509.ParseECPrivateKey(b.Bytes); err == nil {
			return nil
		}
	}
}

func (o Options) read(name string) ([]byte, error) {
	if o.Read != nil {
		return o.Read(name)
	}
	return os.ReadFile(name)
}
