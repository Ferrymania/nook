package service

import (
	"net/http"
	"time"

	"github.com/Ferrymania/nook/internal/helper"
)

// NewExternalHTTPClient builds an HTTP client for third-party APIs. It uses
// environment proxies first, then the local OS proxy configuration.
func NewExternalHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:   timeout,
		Transport: NewExternalTransport(),
	}
}

// NewInternalHTTPClient builds an HTTP client for LAN / Docker-internal
// services such as downloaders and other local tools. These endpoints are
// usually 127.0.0.1, a Docker bridge address or a NAS LAN IP; sending
// them through HTTP_PROXY/SOCKS proxies makes local WebUI logins hang or fail.
func NewInternalHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:   timeout,
		Transport: NewInternalTransport(),
	}
}

func NewExternalTransport() *http.Transport {
	return &http.Transport{
		Proxy:                 helper.ProxyFromEnvironmentOrSystem,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
}

func NewInternalTransport() *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return transport
}
