// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package servicekit

import (
	"fmt"
	"net"
	"net/http"
	"strings"

	"github.com/labstack/echo/v5"
)

// ParseCIDRs parses a comma- or whitespace-separated list of CIDR ranges. An
// empty list returns nil without error.
func ParseCIDRs(list string) ([]*net.IPNet, error) {
	fields := strings.FieldsFunc(list, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
	if len(fields) == 0 {
		return nil, nil
	}
	nets := make([]*net.IPNet, 0, len(fields))
	for _, field := range fields {
		_, ipNet, err := net.ParseCIDR(field)
		if err != nil {
			return nil, fmt.Errorf("invalid CIDR %q", field)
		}
		nets = append(nets, ipNet)
	}
	return nets, nil
}

// ResolveClientIP determines the client IP for a request using a chain of
// trusted proxy CIDRs.
//
// If the direct peer is not trusted, its address is returned and all
// forwarding headers are ignored. If the peer is trusted, X-Forwarded-For is
// walked from right to left skipping trusted proxies; the first untrusted
// address is the client. When X-Forwarded-For is absent, X-Real-IP is honored
// because the peer is trusted. Malformed forwarding values fall back to the
// direct peer.
func ResolveClientIP(r *http.Request, trusted []*net.IPNet) string {
	if r == nil {
		return ""
	}
	peer := parseIPToken(r.RemoteAddr)
	if peer == nil {
		return ""
	}
	if !ipInNets(peer, trusted) {
		return peer.String()
	}

	if r.Header != nil {
		var chain []string
		for _, header := range r.Header.Values("X-Forwarded-For") {
			for _, part := range strings.Split(header, ",") {
				if p := strings.TrimSpace(part); p != "" {
					chain = append(chain, p)
				}
			}
		}
		if len(chain) > 0 {
			for i := len(chain) - 1; i >= 0; i-- {
				ip := parseIPToken(chain[i])
				if ip == nil {
					// A trusted proxy emitted a value we cannot parse. Trust
					// nothing further than the directly connected peer.
					return peer.String()
				}
				if !ipInNets(ip, trusted) {
					return ip.String()
				}
				if i == 0 {
					// Every hop is a trusted proxy; return the leftmost entry.
					return ip.String()
				}
			}
		}
		if xr := strings.TrimSpace(r.Header.Get("X-Real-IP")); xr != "" {
			if ip := parseIPToken(xr); ip != nil {
				return ip.String()
			}
		}
	}
	return peer.String()
}

// RealIPMiddleware resolves the client IP with ResolveClientIP and stores it
// on the Echo context for RealIP, access logs, rate limiting and gates.
func RealIPMiddleware(trusted []*net.IPNet) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			ip := ResolveClientIP(c.Request(), trusted)
			c.Set(ctxKeyRealIP, ip)
			return next(c)
		}
	}
}

// RealIP returns the client IP resolved by RealIPMiddleware. When the
// middleware did not run it falls back to the direct peer address without
// trusting any forwarding header.
func RealIP(c *echo.Context) string {
	if c == nil {
		return ""
	}
	if ip, ok := c.Get(ctxKeyRealIP).(string); ok && ip != "" {
		return ip
	}
	if r := c.Request(); r != nil {
		return ResolveClientIP(r, nil)
	}
	return ""
}

func parseIPToken(s string) net.IP {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	if ip := net.ParseIP(s); ip != nil {
		return ip
	}
	if host, _, err := net.SplitHostPort(s); err == nil {
		if ip := net.ParseIP(strings.TrimSpace(host)); ip != nil {
			return ip
		}
	}
	return nil
}

func ipInNets(ip net.IP, nets []*net.IPNet) bool {
	if ip == nil {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	for _, n := range nets {
		if n != nil && n.Contains(ip) {
			return true
		}
	}
	return false
}
