package certs

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"net"
	"os"
	"path/filepath"
	"time"
)

// Identity returns the certificate with which the agent proves to the app that it is the agent, and makes it if it is
// not there. The app learns it through Termux, which other apps cannot do, and accepts no other. So another app that
// takes the port gets nothing: no token and no password. It has nothing to do with the authority for devices.
func Identity(dir string, now func() time.Time) (tls.Certificate, []byte, error) {
	cert, key := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	pair, err := tls.LoadX509KeyPair(cert, key)
	if err != nil || !now().Add(renewal).Before(pair.Leaf.NotAfter) {
		if err := makeIdentity(dir, now); err != nil {
			return tls.Certificate{}, nil, err
		}
		if pair, err = tls.LoadX509KeyPair(cert, key); err != nil {
			return tls.Certificate{}, nil, err
		}
	}
	text, err := os.ReadFile(cert)
	return pair, text, err
}

func makeIdentity(dir string, now func() time.Time) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	own := &x509.Certificate{Subject: pkix.Name{CommonName: "Agent of this phone"}, NotAfter: now().Add(caLife),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}}
	return (&Authority{Now: now}).write(dir, "cert.pem", own, own, key, key)
}
