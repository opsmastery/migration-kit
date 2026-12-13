// Command mockdd serves a mock Datadog API on loopback over https, holding
// a synthetic estate (default testdata/datadog/estate): monitors,
// dashboards, SLOs and monitor events. opsmk extract and opsmk parity
// alerts run against it with --api-url and --ca-file, so the whole flow can
// be tried without a Datadog account. It is a test tool, not part of the
// opsmk release. Metric queries return no series.
//
//	go run ./lab/mockdd -dir .mockdd
//	export DATADOG_API_KEY=mockdd-api-key-not-a-secret DATADOG_APP_KEY=mockdd-app-key-not-a-secret
//	opsmk extract --api-url https://127.0.0.1:8443 --ca-file .mockdd/ca.pem -o snapshot.json
//
// Ported from the internal omk prototype's mock lab (Datadog part only).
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
		fmt.Fprintln(os.Stderr, "mockdd:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("mockdd", flag.ContinueOnError)
	dir := fs.String("estate", filepath.Join("testdata", "datadog", "estate"), "estate folder to serve")
	out := fs.String("dir", ".mockdd", "folder for ca.pem")
	addr := fs.String("addr", "127.0.0.1:8443", "address to listen on (loopback only)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := loopback(*addr); err != nil {
		return err
	}
	e, err := loadEstate(*dir)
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
		Handler:           e.handler(),
		TLSConfig:         &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12},
		ReadHeaderTimeout: 10 * time.Second,
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	fmt.Printf("mockdd: %d monitors, %d dashboards, %d SLOs, %d events on https://%s\n", len(e.monitors), len(e.dashIDs), len(e.slos), len(e.events), ln.Addr())
	fmt.Printf("  export DATADOG_API_KEY=%s DATADOG_APP_KEY=%s\n", APIKey, AppKey)
	fmt.Printf("  opsmk extract --api-url https://%s --ca-file %s -o snapshot.json\n", ln.Addr(), ca)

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
		return fmt.Errorf("%s: mockdd listens on loopback only", addr)
	}
	return nil
}

// selfSigned makes a throwaway certificate for 127.0.0.1, ::1 and
// localhost, valid for a day. It is its own CA: the PEM is what --ca-file
// takes.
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
		Subject:               pkix.Name{CommonName: "mockdd"},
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
