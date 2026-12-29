// Package certs makes certificates for the servers of this phone. Each phone has an authority of its own.
package certs

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io/fs"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"agent/internal/store"
)

const (
	day     = 24 * time.Hour
	caLife  = 3650 * day
	life    = 397 * day // browsers refuse longer ones
	renewal = 30 * day
)

// Authority signs certificates. Its key never leaves the folder.
type Authority struct {
	Dir string
	Now func() time.Time
	mu  sync.Mutex
}

// Private says whether an address can only belong to a network such as a hotspot.
func Private(address string) bool {
	ip := net.ParseIP(address)
	return ip != nil && ip.To4() != nil && ip.IsPrivate()
}

func networks() []*net.IPNet {
	var out []*net.IPNet
	for _, n := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "127.0.0.0/8"} {
		_, network, _ := net.ParseCIDR(n)
		out = append(out, network)
	}
	return out
}

// PEM returns the certificate that devices can install.
func (a *Authority) PEM() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, _, err := a.load(); err != nil {
		return nil, err
	}
	return os.ReadFile(filepath.Join(a.Dir, "ca.pem"))
}

func (a *Authority) load() (*x509.Certificate, any, error) {
	pair, err := tls.LoadX509KeyPair(filepath.Join(a.Dir, "ca.pem"), filepath.Join(a.Dir, "key.pem"))
	if err == nil && a.Now().Before(pair.Leaf.NotAfter.Add(-life)) {
		return pair.Leaf, pair.PrivateKey, nil
	}
	// Only a missing or old authority is replaced: devices may trust it.
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, nil, err
	}
	if err := os.MkdirAll(a.Dir, 0o700); err != nil {
		return nil, nil, err
	}
	host := rand.Text()[:6]
	ca := &x509.Certificate{
		Subject: pkix.Name{CommonName: "Phone servers " + host}, NotAfter: a.Now().Add(caLife),
		IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		// Whoever trusts it does not have to fear for other websites, even if the key gets lost.
		PermittedDNSDomainsCritical: true, PermittedDNSDomains: []string{"localhost"}, PermittedIPRanges: networks(),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	if err := a.write(a.Dir, "ca.pem", ca, ca, key, key); err != nil {
		return nil, nil, err
	}
	pair, err = tls.LoadX509KeyPair(filepath.Join(a.Dir, "ca.pem"), filepath.Join(a.Dir, "key.pem"))
	return pair.Leaf, pair.PrivateKey, err
}

func (a *Authority) write(dir, name string, cert, parent *x509.Certificate, key *ecdsa.PrivateKey, signer any) error {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return err
	}
	cert.SerialNumber, cert.NotBefore = serial, a.Now().Add(-day)
	der, err := x509.CreateCertificate(rand.Reader, cert, parent, &key.PublicKey, signer)
	if err != nil {
		return err
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	text := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if err := store.WriteFile(filepath.Join(dir, "key.pem"), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private}), 0o600); err != nil {
		return err
	}
	return store.WriteFile(filepath.Join(dir, name), text, 0o644)
}

// Certify puts cert.pem and key.pem for an address into a folder, unless there are good ones. Without an address they
// are only for this phone.
func (a *Authority) Certify(dir, address string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	ca, signer, err := a.load()
	if err != nil {
		return err
	}
	ips := []net.IP{net.IPv4(127, 0, 0, 1)}
	if address != "" {
		if !Private(address) {
			return errors.New("this is not an address of a private network")
		}
		ips = append(ips, net.ParseIP(address))
	}
	if old, err := tls.LoadX509KeyPair(filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")); err == nil &&
		old.Leaf.CheckSignatureFrom(ca) == nil && a.Now().Add(renewal).Before(old.Leaf.NotAfter) &&
		(address == "" || old.Leaf.VerifyHostname(address) == nil) {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	return a.write(dir, "cert.pem", &x509.Certificate{Subject: pkix.Name{CommonName: "Server on a phone"}, NotAfter: a.Now().Add(life),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true, IPAddresses: ips, DNSNames: []string{"localhost"}}, ca, key, signer)
}
