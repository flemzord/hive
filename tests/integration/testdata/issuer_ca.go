// This file is compiled into the integration fixture binary via a Go build
// overlay. It is not part of the production server.
package main

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"os"
)

func init() {
	path := os.Getenv("COORD_TEST_OIDC_CA_FILE")
	if path == "" {
		return
	}
	pem, err := os.ReadFile(path)
	if err != nil {
		panic(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		panic("invalid integration issuer certificate")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{RootCAs: roots}
	http.DefaultTransport = transport
}
