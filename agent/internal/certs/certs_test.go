package certs

import (
	"crypto/tls"
	"crypto/x509"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func leaf(t *testing.T, dir string) *x509.Certificate {
	t.Helper()
	pair, err := tls.LoadX509KeyPair(filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem"))
	if err != nil {
		t.Fatal(err)
	}
	return pair.Leaf
}

func TestCertify(t *testing.T) {
	now := time.Now()
	a := &Authority{Dir: filepath.Join(t.TempDir(), "ca"), Now: func() time.Time { return now }}
	dir := filepath.Join(t.TempDir(), "x", "tls")
	if err := a.Certify(dir, "192.168.43.1"); err != nil {
		t.Fatal(err)
	}
	first := leaf(t, dir)
	text, err := a.PEM()
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(text)
	for _, name := range []string{"192.168.43.1", "127.0.0.1", "localhost"} {
		if _, err := first.Verify(x509.VerifyOptions{Roots: roots, DNSName: name}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, f := range []string{filepath.Join(a.Dir, "key.pem"), filepath.Join(dir, "key.pem")} {
		if info, _ := os.Stat(f); info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v", f, info.Mode())
		}
	}
	serial := func() string { return leaf(t, dir).SerialNumber.String() }
	a.Certify(dir, "192.168.43.1")
	if serial() != first.SerialNumber.String() {
		t.Error("a good certificate stays")
	}
	a.Certify(dir, "10.1.2.3")
	if leaf(t, dir).VerifyHostname("10.1.2.3") != nil {
		t.Error("a new address needs a new certificate")
	}
	before := serial()
	now = now.Add(380 * day)
	a.Certify(dir, "10.1.2.3")
	if serial() == before {
		t.Error("an old certificate is renewed")
	}
	if again, _ := a.PEM(); string(again) != string(text) {
		t.Error("the authority must stay: devices trust it")
	}
	for _, bad := range []string{"8.8.8.8", "example.com", "::1"} {
		if a.Certify(dir, bad) == nil {
			t.Errorf("%s should be refused", bad)
		}
	}
}

func TestADamagedAuthorityIsNotReplaced(t *testing.T) {
	a := &Authority{Dir: t.TempDir(), Now: time.Now}
	a.PEM()
	os.WriteFile(filepath.Join(a.Dir, "key.pem"), []byte("x"), 0o600)
	if _, err := a.PEM(); err == nil {
		t.Fatal("expected an error")
	}
}

func TestTheAuthorityCannotVouchForOtherSites(t *testing.T) {
	a := &Authority{Dir: t.TempDir(), Now: time.Now}
	ca, signer, err := a.load()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	a.Certify(dir, "")
	pair, _ := tls.LoadX509KeyPair(filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem"))
	fake := &x509.Certificate{SerialNumber: ca.SerialNumber, NotBefore: ca.NotBefore, NotAfter: time.Now().Add(day), DNSNames: []string{"example.com"}}
	der, err := x509.CreateCertificate(nil, fake, ca, pair.Leaf.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	if _, err := cert.Verify(x509.VerifyOptions{Roots: roots, DNSName: "example.com"}); err == nil {
		t.Fatal("must not be trusted")
	}
}
