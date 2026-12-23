package cli

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/spf13/pflag"

	"github.com/opsmastery/migration-kit/internal/source/datadog"
)

// ddConn holds the flags that change how opsmk reaches the Datadog API:
// a different API base URL (a proxy in front of Datadog) and extra CA
// certificates to trust (a TLS-inspecting proxy, or a local test server).
type ddConn struct {
	apiURL string
	caFile string
}

func (c *ddConn) addFlags(fl *pflag.FlagSet) {
	fl.StringVar(&c.apiURL, "api-url", "", "API base URL instead of the vendor's own, such as a proxy in front of Datadog or Dynatrace (https only)")
	fl.StringVar(&c.caFile, "ca-file", "", "PEM file of extra CA certificates to trust, such as a TLS-inspecting proxy's")
}

// base returns the API base URL: --api-url when given, else the site's.
func (c *ddConn) base(site string) (string, error) {
	if c.apiURL == "" {
		return datadog.BaseURL(site)
	}
	return checkAPIURL(c.apiURL)
}

// checkAPIURL accepts an absolute https URL with a host and no user
// information, query or fragment. The API keys are sent to it, so plain
// http is refused.
func checkAPIURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("--api-url %q: %w", raw, err)
	}
	switch {
	case u.Scheme != "https":
		return "", fmt.Errorf("--api-url %q: https only (the API keys are sent to it)", raw)
	case u.Host == "":
		return "", fmt.Errorf("--api-url %q: no host", raw)
	case u.User != nil:
		return "", fmt.Errorf("--api-url %q: user information is not allowed", raw)
	case u.RawQuery != "" || u.Fragment != "":
		return "", fmt.Errorf("--api-url %q: query and fragment are not allowed", raw)
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// httpClient returns nil (the caller's default client) without --ca-file,
// or a client that trusts the system roots plus the file's certificates.
// Like the defaults, it never follows a redirect: Go would forward the
// DD-API-KEY header to the redirect target.
func (c *ddConn) httpClient() (*http.Client, error) {
	if c.caFile == "" {
		return nil, nil
	}
	pem, err := os.ReadFile(c.caFile)
	if err != nil {
		return nil, fmt.Errorf("--ca-file: %w", err)
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("--ca-file %s: no PEM certificates found", c.caFile)
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	return &http.Client{Timeout: 60 * time.Second, Transport: tr, CheckRedirect: datadog.NoRedirect}, nil
}
