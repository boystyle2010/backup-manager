package auth

import (
	"log"
	"net"
	"net/http"
	"strings"
	"time"
)

type netMatcher = *net.IPNet

func parseNetworks(raw string) []netMatcher {
	var out []netMatcher
	for _, part := range strings.Split(strings.ReplaceAll(raw, ";", ","), ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !strings.Contains(part, "/") {
			if ip := net.ParseIP(part); ip != nil {
				bits := 32
				if ip.To4() == nil {
					bits = 128
				}
				out = append(out, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
				continue
			}
		}
		_, n, err := net.ParseCIDR(part)
		if err != nil {
			log.Printf("[auth] ignoring invalid TRUSTED_PROXIES entry: %s", part)
			continue
		}
		out = append(out, n)
	}
	return out
}

func ipIn(ip string, nets []netMatcher) bool {
	a := net.ParseIP(ip)
	if a == nil {
		return false
	}
	for _, n := range nets {
		if n.Contains(a) {
			return true
		}
	}
	return false
}

// ClientIP trusts CF-Connecting-IP / X-Real-IP / X-Forwarded-For only from TRUSTED_PROXIES.
func (s *Store) ClientIP(peer string, h http.Header) string {
	if peer != "" && ipIn(peer, s.trusted) {
		fwd := h.Get("Cf-Connecting-Ip")
		if fwd == "" {
			fwd = h.Get("X-Real-Ip")
		}
		if fwd == "" {
			fwd = strings.Split(h.Get("X-Forwarded-For"), ",")[0]
		}
		if fwd = strings.TrimSpace(fwd); fwd != "" {
			return fwd
		}
	}
	if peer == "" {
		return "unknown"
	}
	return peer
}

const failWindow = 5 * time.Minute

// IsLocked: 10 failures / 5 min per IP, or 100 / 5 min overall.
func (s *Store) IsLocked(ip string) bool {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gfails = recent(s.gfails, now)
	r := recent(s.fails[ip], now)
	if len(r) > 0 {
		s.fails[ip] = r
	} else {
		delete(s.fails, ip)
	}
	if len(s.fails) > 5000 { // bounded memory
		s.fails = map[string][]time.Time{}
	}
	return len(r) >= 10 || len(s.gfails) >= 100
}

func recent(ts []time.Time, now time.Time) []time.Time {
	out := ts[:0:0]
	for _, t := range ts {
		if now.Sub(t) < failWindow {
			out = append(out, t)
		}
	}
	return out
}

func (s *Store) RecordFail(ip string) {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fails[ip] = append(s.fails[ip], now)
	s.gfails = append(s.gfails, now)
}

func (s *Store) ClearFails(ip string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.fails, ip)
}
