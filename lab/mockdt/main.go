// Command mockdt serves a mock of the Dynatrace platform API on loopback
// over https, holding the scrubbed answers of a trial tenant (default
// testdata/dynatrace/platform): Davis anomaly detectors, SLOs, and the
// document list with the content of the tenant's own Dashboard and
// Notebook. opsmk extract --source dynatrace runs against it with
// --api-url and --ca-file, so the flow can be tried without a tenant. It
// is a test tool, not part of the opsmk release.
//
//	go run ./lab/mockdt -dir .mockdt
//	export DT_ENVIRONMENT=abc12345 DT_PLATFORM_TOKEN=mockdt-platform-token-not-a-secret
//	opsmk extract --source dynatrace --api-url https://127.0.0.1:8444 --ca-file .mockdt/ca.pem -o snapshot.json
package main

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
	"flag"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "mockdt:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("mockdt", flag.ContinueOnError)
	dir := fs.String("fixtures", filepath.Join("testdata", "dynatrace", "platform"), "fixture folder to serve")
	out := fs.String("dir", ".mockdt", "folder for ca.pem")
	addr := fs.String("addr", "127.0.0.1:8444", "address to listen on (loopback only)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := loopback(*addr); err != nil {
		return err
	}
	t, err := loadTenant(*dir)
	if err != nil {
		return err
	}
	cert, pemBytes, err := selfSigned()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(*out, 0o700); err != nil {
		return err
	}
	ca := filepath.Join(*out, "ca.pem")
	if err := os.WriteFile(ca, pemBytes, 0o600); err != nil {
		return err
	}
	srv := &http.Server{
		Addr:              *addr,
		Handler:           t.handler(),
		TLSConfig:         &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12},
		ReadHeaderTimeout: 10 * time.Second,
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	fmt.Printf("mockdt: %d own documents and %d ready-made on https://%s\n", len(t.content), len(t.readyMade), ln.Addr())
	fmt.Printf("  export DT_ENVIRONMENT=%s DT_PLATFORM_TOKEN=%s\n", Environment, Token)
	fmt.Printf("  opsmk extract --source dynatrace --api-url https://%s --ca-file %s -o snapshot.json\n", ln.Addr(), ca)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	if err := srv.ServeTLS(ln, "", ""); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// loopback refuses any address that is not on this machine.
func loopback(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return fmt.Errorf("%s: mockdt listens on loopback only", addr)
	}
	return nil
}

// selfSigned makes a throwaway certificate for 127.0.0.1, ::1 and
// localhost, valid for a day. It is its own CA: the PEM is what --ca-file
// takes. The same as lab/mockdd's: both are package main, so neither can
// import the other.
func selfSigned() (tls.Certificate, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "mockdt"},
		NotBefore:             now.Add(-time.Minute),
		NotAfter:              now.Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		IPAddresses:           []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback},
		DNSNames:              []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), nil
}
