// Package httpx provides the shared, pooled HTTP client used across the bot.
package httpx

import (
	"net"
	"net/http"
	"time"
)

// Transport is shared by every client so connections are pooled and reused.
// The default transport only keeps 2 idle conns per host, which makes bursts
// (Gemini, downloads, TTS) pay a fresh TLS handshake on most requests.
var Transport = &http.Transport{
	Proxy: http.ProxyFromEnvironment,
	DialContext: (&net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}).DialContext,
	MaxIdleConns:          100,
	MaxIdleConnsPerHost:   32,
	IdleConnTimeout:       90 * time.Second,
	TLSHandshakeTimeout:   10 * time.Second,
	ExpectContinueTimeout: 1 * time.Second,
}

// Client returns an HTTP client with the given timeout sharing the pool.
func Client(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: Transport}
}
