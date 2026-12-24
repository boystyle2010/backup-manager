package auth

import (
	"context"
	"log"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/boystyle2010/backup-manager/internal/store"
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

// proxyHeader is the one header TRUSTED_PROXY_HEADER names, or "" (none is trusted).
// X-Forwarded-For and Forwarded are refused: proxies append to them, so they carry client input.
func proxyHeader(raw string, proxies []netMatcher) string {
	name := http.CanonicalHeaderKey(strings.TrimSpace(raw))
	switch {
	case name == "":
		if len(proxies) > 0 {
			log.Print("[auth] TRUSTED_PROXIES is set but TRUSTED_PROXY_HEADER is not: no client IP header is trusted, every client behind the proxy shares its login lock")
		}
	case name == "X-Forwarded-For" || name == "Forwarded":
		log.Printf("[auth] TRUSTED_PROXY_HEADER=%s is not supported (use a single-IP header such as X-Real-IP): no header is trusted", name)
		return ""
	case len(proxies) == 0:
		log.Print("[auth] TRUSTED_PROXY_HEADER is ignored: TRUSTED_PROXIES is empty")
	}
	return name
}

// ClientIP is the TCP peer, or the IP in the TRUSTED_PROXY_HEADER header when the peer is in
// TRUSTED_PROXIES. Only that one header is read: a second one would be a header the proxy passes on
// from the client. It must be there once and hold one IP, otherwise the peer counts.
func (s *Store) ClientIP(peer string, h http.Header) string {
	if s.proxyHeader != "" && ipIn(peer, s.trusted) {
		if v := h.Values(s.proxyHeader); len(v) == 1 {
			if ip := net.ParseIP(strings.TrimSpace(v[0])); ip != nil {
				return ip.String()
			}
		}
	}
	if peer == "" {
		return "unknown"
	}
	return peer
}

// SharedIP: ip is the address of a reverse proxy, so it stands for everybody behind it and must never be
// blocked for good. Either the peer is in TRUSTED_PROXIES, or nothing is configured and a private
// address sends forwarding headers. (A LAN client can add such a header itself; it is then still
// locked after every 3 failures.)
func (s *Store) SharedIP(ip, peer string, h http.Header) bool {
	if ip != peer {
		return false
	}
	if ipIn(peer, s.trusted) {
		return true
	}
	a := net.ParseIP(peer)
	if a == nil || !(a.IsPrivate() || a.IsLoopback()) {
		return false
	}
	for _, k := range []string{"X-Forwarded-For", "X-Real-Ip", "Forwarded", "Cf-Connecting-Ip", "Via"} {
		if h.Get(k) != "" {
			return true
		}
	}
	return false
}

// ipGate is one IP's mutex. n is how many Hold calls are using it; the map entry goes away at 0.
type ipGate struct {
	mu sync.Mutex
	n  int
}

// Hold locks this IP from the moment the lock is checked until RecordFail / ClearFails.
// Release before any artificial delay (the 500ms fail sleep), or the next attempt waits on the sleep.
// The mutex is not re-entrant: do not call Hold again for the same IP before release.
func (s *Store) Hold(ip string) (release func()) {
	s.gateMu.Lock()
	if s.gates == nil {
		s.gates = map[string]*ipGate{}
	}
	g := s.gates[ip]
	if g == nil {
		g = &ipGate{}
		s.gates[ip] = g
	}
	g.n++
	s.gateMu.Unlock()
	g.mu.Lock()
	return func() {
		g.mu.Unlock()
		s.gateMu.Lock()
		g.n--
		if g.n == 0 {
			delete(s.gates, ip)
		}
		s.gateMu.Unlock()
	}
}

// AcquireHash takes one of two scrypt slots. The caller must already know the IP is not locked
// (Hold is held, LockState was checked). Wait at most 10s, or until ctx ends. On failure the
// caller releases the IP gate and answers 429. Do not call this while holding s.mu.
func (s *Store) AcquireHash(ctx context.Context) (release func(), ok bool) {
	if ctx == nil {
		ctx = context.Background()
	}
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	select {
	case s.hashSlots <- struct{}{}:
		return func() { <-s.hashSlots }, true
	case <-timer.C:
		return nil, false
	case <-ctx.Done():
		return nil, false
	}
}

// ---------- access guard (failed sign-ins), same rules and file as app/auth.py ----------
// 3 failures lock the IP for LockSeconds. 3 more within 24 h after that lock block an unknown IP for
// good (until unblocked in Settings -> Security). An IP that has signed in before ("known") or that the
// admin trusts is only ever locked, never blocked. The overall brake (100 failures from all IPs in
// 5 min) only applies to unknown IPs. State: .access_guard.json.

const (
	lockFails    = 3
	strikeMemory = 24 * time.Hour
	globalFails  = 100
	maxKnown     = 200
	maxBlocked   = 2000 // the oldest block is lifted first; the overall brake lets through about 16 new ones per 5 min
)

type strike struct {
	Count int   `json:"count"`
	At    int64 `json:"at"`
	Until int64 `json:"until"`
}

type blockInfo struct {
	Since  int64  `json:"since"`
	Reason string `json:"reason"`
}

type guardFile struct {
	Blocked map[string]blockInfo `json:"blocked"`
	Known   map[string]int64     `json:"known"`
	Strikes map[string]strike    `json:"strikes"`
}

// BlockedIP is one entry of Settings -> Security -> Blocked IPs (Until set = locked for a while).
type BlockedIP struct {
	IP     string `json:"ip"`
	Since  int64  `json:"since"`
	Reason string `json:"reason"`
	Until  *int64 `json:"until"`
}

func (s *Store) g() *guardFile {
	if s.guard == nil {
		var g guardFile
		_ = store.ReadJSON(s.path(".access_guard.json"), &g)
		if g.Blocked == nil {
			g.Blocked = map[string]blockInfo{}
		}
		if g.Known == nil {
			g.Known = map[string]int64{}
		}
		if g.Strikes == nil {
			g.Strikes = map[string]strike{}
		}
		s.guard = &g
	}
	return s.guard
}

func (s *Store) saveGuard() { _ = store.WriteJSON(s.path(".access_guard.json"), s.g()) }

// LockState is "blocked" (for good), "locked" (for a while) or "".
func (s *Store) LockState(ip string) string {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.g()
	if _, ok := g.Blocked[ip]; ok && !ipIn(ip, s.trusted) { // a proxy blocked by an older version is let go
		return "blocked"
	}
	if st, ok := g.Strikes[ip]; ok && st.Until > now.Unix() {
		return "locked"
	}
	s.gfails = recent(s.gfails, now, 5*time.Minute)
	if _, known := g.Known[ip]; !known && len(s.gfails) >= globalFails {
		return "locked"
	}
	return ""
}

func (s *Store) IsLocked(ip string) bool { return s.LockState(ip) != "" }

func recent(ts []time.Time, now time.Time, window time.Duration) []time.Time {
	out := ts[:0:0]
	for _, t := range ts {
		if now.Sub(t) < window {
			out = append(out, t)
		}
	}
	return out
}

// RecordFail counts a failure; what is "login", "totp", "password" or "homeos".
func (s *Store) RecordFail(ip, what string) { s.recordFail(ip, what, false) }

// RecordSharedFail is RecordFail for an address that stands for many clients (SharedIP): locked, never blocked.
func (s *Store) RecordSharedFail(ip, what string) { s.recordFail(ip, what, true) }

func (s *Store) recordFail(ip, what string, shared bool) {
	now := time.Now()
	var kind string
	var info map[string]any
	s.mu.Lock()
	g := s.g()
	s.gfails = append(s.gfails, now)
	fails := append(recent(s.fails[ip], now, 15*time.Minute), now)
	if len(s.fails) > 5000 { // bounded memory
		s.fails = map[string][]time.Time{}
	}
	if len(fails) < lockFails {
		s.fails[ip] = fails
		s.mu.Unlock()
		return
	}
	delete(s.fails, ip)
	st := g.Strikes[ip]
	count := 1
	if now.Sub(time.Unix(st.At, 0)) < strikeMemory {
		count = st.Count + 1
	}
	_, known := g.Known[ip]
	if count >= 2 && !known && !shared && ip != "unknown" {
		g.Blocked[ip] = blockInfo{Since: now.Unix(), Reason: what}
		trimBlocked(g, ip)
		delete(g.Strikes, ip)
		kind, info = "ip_blocked", map[string]any{"reason": what}
	} else {
		g.Strikes[ip] = strike{Count: count, At: now.Unix(), Until: now.Add(s.lockFor).Unix()}
		kind, info = "ip_locked", map[string]any{"reason": what, "seconds": int(s.lockFor / time.Second), "known": known}
	}
	if len(g.Strikes) > 1000 { // bounded: drop the oldest
		keys := make([]string, 0, len(g.Strikes))
		for k := range g.Strikes {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return g.Strikes[keys[i]].At < g.Strikes[keys[j]].At })
		for _, k := range keys[:len(keys)-1000] {
			delete(g.Strikes, k)
		}
	}
	s.saveGuard()
	hook := s.OnEvent
	s.mu.Unlock()
	log.Printf("[auth] %s: %s (%s)", kind, ip, what)
	if hook != nil {
		hook(kind, ip, info)
	}
}

// ClearFails: a successful sign-in forgets the failures and remembers the IP as known.
func (s *Store) ClearFails(ip string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.g()
	delete(s.fails, ip)
	delete(g.Strikes, ip)
	if ip != "" && ip != "unknown" {
		g.Known[ip] = time.Now().Unix()
		trimKnown(g)
	}
	s.saveGuard()
}

// trimBlocked bounds the list (it is rewritten to disk on every change). The new block always stays.
func trimBlocked(g *guardFile, keep string) {
	if len(g.Blocked) <= maxBlocked {
		return
	}
	keys := make([]string, 0, len(g.Blocked))
	for k := range g.Blocked {
		if k != keep {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool { return g.Blocked[keys[i]].Since < g.Blocked[keys[j]].Since })
	for _, k := range keys[:len(g.Blocked)-maxBlocked] {
		delete(g.Blocked, k)
	}
}

func trimKnown(g *guardFile) {
	if len(g.Known) <= maxKnown {
		return
	}
	keys := make([]string, 0, len(g.Known))
	for k := range g.Known {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return g.Known[keys[i]] < g.Known[keys[j]] })
	for _, k := range keys[:len(keys)-maxKnown] {
		delete(g.Known, k)
	}
}

// BlockedList: blocked IPs and IPs locked right now, newest first.
func (s *Store) BlockedList() []BlockedIP {
	now := time.Now().Unix()
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.g()
	out := []BlockedIP{}
	for ip, b := range g.Blocked {
		out = append(out, BlockedIP{IP: ip, Since: b.Since, Reason: b.Reason})
	}
	for ip, st := range g.Strikes {
		if st.Until > now {
			u := st.Until
			out = append(out, BlockedIP{IP: ip, Since: st.At, Until: &u})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Since > out[j].Since })
	return out
}

// Unblock lifts a block / lock; trust also marks the IP as known (someone the admin recognises).
func (s *Store) Unblock(ip string, trust bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.g()
	_, b := g.Blocked[ip]
	_, l := g.Strikes[ip]
	delete(g.Blocked, ip)
	delete(g.Strikes, ip)
	delete(s.fails, ip)
	if trust {
		g.Known[ip] = time.Now().Unix()
		trimKnown(g)
	}
	if b || l || trust {
		s.saveGuard()
	}
	return b || l
}
