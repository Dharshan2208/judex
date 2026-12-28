package middleware

import (
	"net/http/httptest"
	"testing"
)

func TestGetClientIPDefaultUntrusted(t *testing.T) {
	tests := []struct {
		name       string
		remoteAddr string
		xff        string
		xri        string
		want       string
	}{
		{name: "ignores_xff_without_trusted_proxies", remoteAddr: "10.0.0.1:1234", xff: "1.2.3.4, 5.6.7.8", want: "10.0.0.1"},
		{name: "ignores_xri_without_trusted_proxies", remoteAddr: "10.0.0.1:1234", xri: "9.8.7.6", want: "10.0.0.1"},
		{name: "remote_addr_host", remoteAddr: "10.0.0.1:1234", want: "10.0.0.1"},
		{name: "raw_remote_addr", remoteAddr: "unix_socket", want: "unix_socket"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/", nil)
			req.RemoteAddr = tt.remoteAddr
			if tt.xff != "" {
				req.Header.Set("X-Forwarded-For", tt.xff)
			}
			if tt.xri != "" {
				req.Header.Set("X-Real-IP", tt.xri)
			}
			if got := getClientIP(req); got != tt.want {
				t.Fatalf("expected %q, got %q", tt.want, got)
			}
		})
	}
}

func TestClientIPWithTrustedProxies(t *testing.T) {
	trusted, err := ParseTrustedProxies("10.0.0.0/8, 127.0.0.1")
	if err != nil {
		t.Fatalf("parse trusted proxies: %v", err)
	}

	tests := []struct {
		name       string
		remoteAddr string
		xff        string
		xri        string
		want       string
	}{
		{
			name:       "untrusted_remote_ignores_headers",
			remoteAddr: "203.0.113.10:5555",
			xff:        "1.2.3.4",
			xri:        "5.6.7.8",
			want:       "203.0.113.10",
		},
		{
			name:       "trusted_proxy_uses_rightmost_untrusted_xff",
			remoteAddr: "10.0.0.1:1234",
			xff:        "1.2.3.4, 5.6.7.8",
			want:       "5.6.7.8",
		},
		{
			name:       "trusted_proxy_strips_multiple_trusted_hops",
			remoteAddr: "10.0.0.1:1234",
			xff:        "1.2.3.4, 10.0.0.2",
			want:       "1.2.3.4",
		},
		{
			name:       "trusted_proxy_falls_back_to_xri",
			remoteAddr: "127.0.0.1:1234",
			xri:        "9.8.7.6",
			want:       "9.8.7.6",
		},
		{
			name:       "trusted_proxy_ipv4_mapped_ipv6",
			remoteAddr: "[::ffff:127.0.0.1]:1234",
			xff:        "198.51.100.2",
			want:       "198.51.100.2",
		},
		{
			name:       "trusted_proxy_invalid_xff_falls_back_to_remote",
			remoteAddr: "10.0.0.1:1234",
			xff:        "not-an-ip",
			want:       "10.0.0.1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/", nil)
			req.RemoteAddr = tt.remoteAddr
			if tt.xff != "" {
				req.Header.Set("X-Forwarded-For", tt.xff)
			}
			if tt.xri != "" {
				req.Header.Set("X-Real-IP", tt.xri)
			}
			if got := clientIP(req, trusted); got != tt.want {
				t.Fatalf("expected %q, got %q", tt.want, got)
			}
		})
	}
}

func TestParseTrustedProxiesErrors(t *testing.T) {
	if _, err := ParseTrustedProxies("10.0.0.0/99"); err == nil {
		t.Fatalf("expected error for invalid CIDR")
	}
	if _, err := ParseTrustedProxies("not-an-ip"); err == nil {
		t.Fatalf("expected error for invalid IP")
	}
	got, err := ParseTrustedProxies(" , ")
	if err != nil || len(got) != 0 {
		t.Fatalf("expected empty slice for blank input, got %v err=%v", got, err)
	}
}
