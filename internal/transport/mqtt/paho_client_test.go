package mqtt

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
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWaitTokenReturnsTokenError(t *testing.T) {
	tokenErr := errors.New("mqtt write failed")
	token := newFakeToken(tokenErr)

	if err := waitToken(context.Background(), token); !errors.Is(err, tokenErr) {
		t.Fatalf("waitToken() = %v, want %v", err, tokenErr)
	}
}

func TestWaitTokenReturnsNilForCompletedToken(t *testing.T) {
	token := newFakeToken(nil)

	if err := waitToken(context.Background(), token); err != nil {
		t.Fatalf("waitToken() = %v, want nil", err)
	}
}

func TestWaitTokenReturnsContextErrorWhenTokenDoesNotComplete(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	token := &fakeToken{done: make(chan struct{})}

	if err := waitToken(ctx, token); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waitToken() = %v, want %v", err, context.DeadlineExceeded)
	}
}

func TestNewPahoClientOptionsIncludesAuthAndTLS(t *testing.T) {
	tlsConfig := &tls.Config{ServerName: "broker.example"}
	opts := newPahoClientOptions("ssl://broker.example:8883", "client-1", PahoClientOptions{
		Username:  "user",
		Password:  "secret",
		TLSConfig: tlsConfig,
	})

	if opts.Username != "user" || opts.Password != "secret" {
		t.Fatalf("auth options = %q/%q, want configured credentials", opts.Username, opts.Password)
	}
	if opts.TLSConfig != tlsConfig {
		t.Fatalf("TLSConfig = %p, want %p", opts.TLSConfig, tlsConfig)
	}
}

func TestLoadTLSConfigLoadsCAFile(t *testing.T) {
	dir := t.TempDir()
	caFile := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(caFile, testCAPEM(t), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadTLSConfig(TLSFiles{
		CAFile:     caFile,
		ServerName: "broker.example",
	})
	if err != nil {
		t.Fatalf("LoadTLSConfig() = %v, want nil", err)
	}
	if cfg.MinVersion != tls.VersionTLS12 || cfg.RootCAs == nil || cfg.ServerName != "broker.example" {
		t.Fatalf("TLS config = %+v, want TLS 1.2+, root CA, and server name", cfg)
	}
}

type fakeToken struct {
	done chan struct{}
	err  error
}

func newFakeToken(err error) *fakeToken {
	done := make(chan struct{})
	close(done)
	return &fakeToken{done: done, err: err}
}

func (t *fakeToken) Wait() bool {
	<-t.done
	return true
}

func (t *fakeToken) WaitTimeout(timeout time.Duration) bool {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-t.done:
		return true
	case <-timer.C:
		return false
	}
}

func (t *fakeToken) Done() <-chan struct{} {
	return t.done
}

func (t *fakeToken) Error() error {
	return t.err
}

func testCAPEM(t *testing.T) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{Organization: []string{"Diorama Test CA"}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}
