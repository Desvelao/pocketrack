package certs

import (
	"bytes"
	"crypto/x509"
	"testing"
	"time"
)

func TestIdentityStaysAndIsForThisPhoneOnly(t *testing.T) {
	dir, now := t.TempDir(), time.Now()
	clock := func() time.Time { return now }
	pair, text, err := Identity(dir, clock)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(text) {
		t.Fatal("no certificate")
	}
	if _, err := pair.Leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: "127.0.0.1"}); err != nil {
		t.Fatal(err)
	}
	if _, again, err := Identity(dir, clock); err != nil || !bytes.Equal(again, text) {
		t.Fatal("the certificate that the app knows must stay", err)
	}
	now = now.Add(caLife)
	if _, newer, err := Identity(dir, clock); err != nil || bytes.Equal(newer, text) {
		t.Fatal("an old certificate is replaced", err)
	}
}
