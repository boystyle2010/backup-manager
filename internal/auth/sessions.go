package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/boystyle2010/backup-manager/internal/store"
)

// Session is one signed-in device (.sessions.json: {sid: {created, exp, last_seen, ip, ua}}).
type Session struct {
	Created  int64  `json:"created"`
	Exp      int64  `json:"exp"`
	LastSeen int64  `json:"last_seen"`
	IP       string `json:"ip"`
	UA       string `json:"ua"`
}

// SessionView is a Session with its id, as listed in Settings -> Security.
type SessionView struct {
	ID string `json:"id"`
	Session
}

// The cookie is signed (key = server secret + credential fingerprint) and must name a session
// that still exists in .sessions.json, so one device can be signed out.
func (s *Store) key() []byte {
	k := sha256.Sum256([]byte(s.secret + ":" + s.fingerprint()))
	return k[:]
}

func (s *Store) loadSessions() map[string]*Session {
	if s.sessions == nil {
		m := map[string]*Session{}
		if store.ReadJSON(s.path(".sessions.json"), &m) != nil || m == nil {
			m = map[string]*Session{}
		}
		for k, v := range m {
			if v == nil {
				delete(m, k)
			}
		}
		s.sessions = m
	}
	return s.sessions
}

func (s *Store) saveSessions() error {
	m := s.sessions
	if m == nil {
		m = map[string]*Session{}
	}
	s.flushed = time.Now()
	return store.WriteJSON(s.path(".sessions.json"), m)
}

// CreateSession registers a device and returns the cookie value.
func (s *Store) CreateSession(ttl time.Duration, ip, ua string) string {
	now := time.Now().Unix()
	exp := now + int64(ttl/time.Second)
	sid := randHex(12)
	s.mu.Lock()
	sess := s.loadSessions()
	for k, v := range sess {
		if v.Exp < now {
			delete(sess, k)
		}
	}
	if len(sess) >= 50 { // bounded: drop the oldest
		keys := make([]string, 0, len(sess))
		for k := range sess {
			keys = append(keys, k)
		}
		sort.SliceStable(keys, func(i, j int) bool { return sess[keys[i]].LastSeen < sess[keys[j]].LastSeen })
		for _, k := range keys[:len(sess)-49] {
			delete(sess, k)
		}
	}
	sess[sid] = &Session{Created: now, Exp: exp, LastSeen: now, IP: truncRunes(ip, 64), UA: truncRunes(ua, 200)}
	_ = s.saveSessions()
	s.mu.Unlock()
	payload := base64.URLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%d|%s", s.Username(), exp, sid)))
	return payload + "." + s.sign(payload)
}

func (s *Store) sign(payload string) string {
	m := hmac.New(sha256.New, s.key())
	m.Write([]byte(payload))
	return hex.EncodeToString(m.Sum(nil))
}

// VerifySession returns the session id, "" when the cookie is not valid, "disabled" when auth is off.
func (s *Store) VerifySession(token, ip string) string {
	mode := s.Mode()
	if mode == "disabled" {
		return "disabled"
	}
	if mode == "setup" || token == "" || !strings.Contains(token, ".") || len(token) > 512 {
		return ""
	}
	i := strings.LastIndex(token, ".")
	payload, sig := token[:i], token[i+1:]
	if !hmac.Equal([]byte(sig), []byte(s.sign(payload))) {
		return ""
	}
	raw, err := base64.URLEncoding.DecodeString(payload)
	if err != nil {
		return ""
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) < 3 {
		return ""
	}
	n := len(parts)
	user, expStr, sid := strings.Join(parts[:n-2], "|"), parts[n-2], parts[n-1]
	exp, err := strconv.ParseInt(strings.TrimSpace(expStr), 10, 64)
	now := time.Now()
	if err != nil || !hmac.Equal([]byte(user), []byte(s.Username())) || exp <= now.Unix() {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	info := s.loadSessions()[sid]
	if info == nil {
		return ""
	}
	if now.Unix()-info.LastSeen > 60 {
		info.LastSeen = now.Unix()
		if ip != "" {
			info.IP = truncRunes(ip, 64)
		}
		if now.Sub(s.flushed) > 300*time.Second {
			_ = s.saveSessions()
		}
	}
	return sid
}

// ListSessions returns the live sessions, most recently seen first.
func (s *Store) ListSessions() []SessionView {
	now := time.Now().Unix()
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []SessionView{}
	for k, v := range s.loadSessions() {
		if v.Exp > now {
			out = append(out, SessionView{ID: k, Session: *v})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].LastSeen > out[j].LastSeen })
	return out
}

func (s *Store) RevokeSession(sid string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess := s.loadSessions()
	if _, ok := sess[sid]; ok {
		delete(sess, sid)
		_ = s.saveSessions()
	}
}

func (s *Store) RevokeAllSessions(keep string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess := s.loadSessions()
	for k := range sess {
		if k != keep {
			delete(sess, k)
		}
	}
	_ = s.saveSessions()
}
