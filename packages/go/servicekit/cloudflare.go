// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package servicekit

import (
	"fmt"
	"net"
	"slices"
	"strings"

	"github.com/labstack/echo/v5"
)

// Embedded official Cloudflare origin IP ranges, mirrored from
// https://www.cloudflare.com/ips-v4 and https://www.cloudflare.com/ips-v6.
// Update these lists when Cloudflare publishes changes; tests pin a few
// representative entries and the override API allows per-deployment lists.
var embeddedCloudflareCIDRs = [...]string{
	// IPv4
	"173.245.48.0/20",
	"103.21.244.0/22",
	"103.22.200.0/22",
	"103.31.4.0/22",
	"141.101.64.0/18",
	"108.162.192.0/18",
	"190.93.240.0/20",
	"188.114.96.0/20",
	"197.234.240.0/22",
	"198.41.128.0/17",
	"162.158.0.0/15",
	"104.16.0.0/13",
	"104.24.0.0/14",
	"172.64.0.0/13",
	"131.0.72.0/22",
	// IPv6
	"2400:cb00::/32",
	"2606:4700::/32",
	"2803:f800::/32",
	"2405:b500::/32",
	"2405:8100::/32",
	"2a06:98c0::/29",
	"2c0f:f248::/32",
}

// CloudflareCIDRs returns a copy of the embedded official Cloudflare IP
// ranges (IPv4 and IPv6).
func CloudflareCIDRs() []string {
	return slices.Clone(embeddedCloudflareCIDRs[:])
}

// ParseCloudflareCIDRs parses an explicit override list of Cloudflare CIDRs.
// When cidrs is empty the embedded official ranges are parsed instead.
func ParseCloudflareCIDRs(cidrs []string) ([]*net.IPNet, error) {
	list := cidrs
	if len(list) == 0 {
		list = embeddedCloudflareCIDRs[:]
	}
	nets := make([]*net.IPNet, 0, len(list))
	for _, entry := range list {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		_, ipNet, err := net.ParseCIDR(entry)
		if err != nil {
			return nil, fmt.Errorf("invalid Cloudflare CIDR %q", entry)
		}
		nets = append(nets, ipNet)
	}
	if len(nets) == 0 {
		return nil, fmt.Errorf("no Cloudflare CIDRs configured")
	}
	return nets, nil
}

// CloudflareOnly returns middleware that rejects requests whose resolved
// client IP (see RealIP) is not inside the Cloudflare ranges. When no cidrs
// are supplied the embedded official Cloudflare IPv4/IPv6 ranges are used;
// otherwise the supplied list replaces them.
//
// The check runs on the resolved client IP, so keep the direct Cloudflare edge
// address as the first untrusted hop from the right of the forwarding chain.
// Requests are rejected with a 403 cloudflare_only error envelope.
func CloudflareOnly(cidrs ...string) (echo.MiddlewareFunc, error) {
	nets, err := ParseCloudflareCIDRs(cidrs)
	if err != nil {
		return nil, err
	}
	return cloudflareOnlyMiddleware(nets), nil
}

func cloudflareOnlyMiddleware(nets []*net.IPNet) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			ip := net.ParseIP(RealIP(c))
			if ip == nil || !ipInNets(ip, nets) {
				return Forbidden("cloudflare_only", "request must originate from Cloudflare")
			}
			return next(c)
		}
	}
}
