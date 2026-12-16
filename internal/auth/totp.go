package auth

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/boystyle2010/backup-manager/internal/store"
)

// Two-step verification (RFC 6238, SHA-1, 6 digits, 30 s) with 8 one-time recovery codes.
// .totp.json: {enabled, secret, last_step, since, recovery:[sha256]} or {pending, pending_at}.
type totpFile struct {
	Enabled   bool     `json:"enabled,omitempty"`
	Secret    string   `json:"secret,omitempty"`
	LastStep  int64    `json:"last_step,omitempty"`
	Since     *int64   `json:"since,omitempty"`
	Recovery  []string `json:"recovery,omitempty"`
	Pending   string   `json:"pending,omitempty"`
	PendingAt int64    `json:"pending_at,omitempty"`
}

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

func (s *Store) totp() totpFile {
	var t totpFile
	_ = store.ReadJSON(s.path(".totp.json"), &t)
	return t
}

func (s *Store) TOTPEnabled() bool {
	t := s.totp()
	return t.Enabled && t.Secret != ""
}

// TOTPBegin creates a pending secret; it becomes active only after TOTPConfirm.
func (s *Store) TOTPBegin() string {
	secret := b32.EncodeToString(randBytes(20))
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.totp()
	t.Pending, t.PendingAt = secret, time.Now().Unix()
	_ = store.WriteJSON(s.path(".totp.json"), t)
	return secret
}

// TOTPConfirm activates the pending secret and returns 8 recovery codes, or nil.
func (s *Store) TOTPConfirm(code string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.totp()
	if t.Pending == "" || time.Now().Unix()-t.PendingAt > 1800 {
		return nil
	}
	step, ok := totpMatch(t.Pending, code)
	if !ok {
		return nil
	}
	codes := make([]string, 8)
	hashes := make([]string, 8)
	for i := range codes {
		codes[i] = randHex(2) + "-" + randHex(2)
		hashes[i] = sha256Hex(codes[i])
	}
	since := time.Now().Unix()
	_ = store.WriteJSON(s.path(".totp.json"), totpFile{
		Enabled: true, Secret: t.Pending, LastStep: step, Since: &since, Recovery: hashes,
	})
	return codes
}

// TOTPVerify checks a 6-digit code (±30 s, each usable once) or a recovery code (used up).
func (s *Store) TOTPVerify(code string) bool {
	code = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(code), " ", ""))
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.totp()
	if !t.Enabled {
		return true
	}
	if len(code) == 9 && strings.Contains(code, "-") {
		h := sha256Hex(code)
		for i, r := range t.Recovery {
			if r == h {
				t.Recovery = append(t.Recovery[:i:i], t.Recovery[i+1:]...)
				_ = s.writeTOTP(t)
				return true
			}
		}
		return false
	}
	step, ok := totpMatch(t.Secret, code)
	if !ok || step <= t.LastStep {
		return false
	}
	t.LastStep = step
	_ = s.writeTOTP(t)
	return true
}

// writeTOTP keeps "recovery": [] when every code is used (recovery_left = 0, like Python).
func (s *Store) writeTOTP(t totpFile) error {
	if t.Recovery == nil {
		t.Recovery = []string{}
	}
	return store.WriteJSON(s.path(".totp.json"), t)
}

// TOTPStatus is {enabled, since, recovery_left}.
func (s *Store) TOTPStatus() map[string]any {
	t := s.totp()
	var since any
	if t.Since != nil {
		since = *t.Since
	}
	return map[string]any{"enabled": s.TOTPEnabled(), "since": since, "recovery_left": len(t.Recovery)}
}

func (s *Store) TOTPDisable() {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = os.Remove(s.path(".totp.json"))
}

// TOTPCode is the RFC 6238 code of secret (base32, no padding) at a 30 s step.
func TOTPCode(secret string, step int64) (string, error) {
	key, err := b32.DecodeString(strings.TrimRight(secret, "="))
	if err != nil {
		return "", err
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step))
	m := hmac.New(sha1.New, key)
	m.Write(msg[:])
	d := m.Sum(nil)
	off := d[len(d)-1] & 0x0f
	v := binary.BigEndian.Uint32(d[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", v%1_000_000), nil
}

// totpMatch returns the matching step (current, -1, +1).
func totpMatch(secret, code string) (int64, bool) {
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	if secret == "" || len(code) != 6 || strings.Trim(code, "0123456789") != "" {
		return 0, false
	}
	now := time.Now().Unix() / 30
	for _, step := range []int64{now, now - 1, now + 1} {
		c, err := TOTPCode(secret, step)
		if err == nil && hmac.Equal([]byte(c), []byte(code)) {
			return step, true
		}
	}
	return 0, false
}
