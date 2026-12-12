package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// Rotate addresses only when connecting directly to the validated CDN host.
// The HTTP Host and HTTPS server name remain the original hostname.
type replayEdges struct {
	host       string
	candidates []netip.Addr
	mu         sync.Mutex
	tried      map[netip.Addr]bool
}

func (e *replayEdges) remember(ip netip.Addr) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.tried == nil {
		e.tried = make(map[netip.Addr]bool)
	}
	e.tried[ip.Unmap()] = true
}

var carrierNAT = netip.MustParsePrefix("100.64.0.0/10")

func (e *replayEdges) next() netip.Addr {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, ip := range e.candidates {
		ip = ip.Unmap()
		if ip.IsGlobalUnicast() && !ip.IsPrivate() && !carrierNAT.Contains(ip) && !e.tried[ip] {
			return ip
		}
	}
	return netip.Addr{}
}

func (e *replayEdges) client(base *http.Client, req *http.Request, retry bool) (*http.Client, *http.Request) {
	t, ok := base.Transport.(*http.Transport)
	if !ok || !allowedCDN(req.URL) || !strings.EqualFold(req.URL.Hostname(), e.host) {
		return base, req
	}
	if t.Proxy != nil {
		proxy, err := t.Proxy(req)
		if proxy != nil || err != nil {
			return base, req
		}
	}
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) {
			if remote, ok := info.Conn.RemoteAddr().(*net.TCPAddr); ok {
				e.remember(remote.AddrPort().Addr())
			}
		},
	}))
	if !retry {
		return base, req
	}
	if len(e.candidates) == 0 {
		lookup, cancel := context.WithTimeout(req.Context(), 3*time.Second)
		e.candidates, _ = net.DefaultResolver.LookupNetIP(lookup, "ip", e.host)
		cancel()
	}
	ip := e.next()
	if !ip.IsValid() {
		return base, req
	}
	e.remember(ip)
	alternate := t.Clone()
	alternate.DisableKeepAlives = true
	dial := alternate.DialContext
	if dial == nil {
		dial = (&net.Dialer{Timeout: 15 * time.Second}).DialContext
	}
	alternate.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err == nil && strings.EqualFold(host, e.host) {
			address = net.JoinHostPort(ip.String(), port)
		}
		return dial(ctx, network, address)
	}
	client := *base
	client.Transport = alternate
	return &client, req
}
