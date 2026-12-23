package main

import (
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"

	"github.com/oboo/moho/internal/i18n"
)

// directWhenProxyIsDown is the transport of the app's own downloads:
// subscriptions and rule sets. They go through the system's proxy, as a
// browser's do. When that proxy cannot be connected to at all, a browser
// stops there. bowel goes on without it: the usual case is the port an
// earlier proxy app left in the system's settings with nothing listening
// on it, and bowel cannot take that app's place before its subscription
// has come down. A proxy that answers decides, whatever it answers.
func directWhenProxyIsDown(proxied *http.Transport) http.RoundTripper {
	// Work on copies: the shared netproxy transport must not be changed for
	// other clients in the process.
	proxied = proxied.Clone()
	direct := proxied.Clone()
	direct.Proxy = nil
	// Cloudflare (and some other large sites) can stall a Go HTTP/2
	// handshake on networks where HTTP/1.1 over TLS works at once. Our own
	// API calls are tiny and few, so pin both paths to HTTP/1.1.
	noHTTP2(proxied)
	noHTTP2(direct)
	return &proxyOrDirect{proxied, direct}
}

func noHTTP2(t *http.Transport) *http.Transport {
	t.ForceAttemptHTTP2 = false
	t.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
	// With TLSNextProto set, Go no longer adds ALPN to the ClientHello.
	// Some mobile carriers and Cloudflare edges close such a TLS
	// connection before answering, which surfaces as a bare "EOF".
	// Advertise HTTP/1.1 explicitly so the handshake still looks like a
	// normal HTTP/1.1 client.
	cfg := &tls.Config{}
	if t.TLSClientConfig != nil {
		cfg = t.TLSClientConfig.Clone()
	}
	cfg.NextProtos = []string{"http/1.1"}
	t.TLSClientConfig = cfg
	return t
}

type proxyOrDirect struct{ proxied, direct *http.Transport }

func (t *proxyOrDirect) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.proxied.RoundTrip(req)
	// The transport's name for a failure to connect to the proxy itself.
	var op *net.OpError
	proxyDown := errors.As(err, &op) && op.Op == "proxyconnect"
	if err == nil || !proxyDown && !errors.Is(err, io.EOF) {
		return resp, err
	}
	if req.Body != nil && req.Body != http.NoBody { // may be half read
		return nil, err
	}
	resp, derr := t.direct.RoundTrip(req)
	if derr != nil {
		addr := ""
		if u, _ := t.proxied.Proxy(req); u != nil {
			addr = u.Host
		}
		return nil, fmt.Errorf(i18n.T("系统代理 %s 连不上，直连也失败: %w", "The system proxy %s can't be reached, and connecting directly failed too: %w"), addr, derr)
	}
	return resp, nil
}
