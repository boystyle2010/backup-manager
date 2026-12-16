package auth

import (
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"github.com/boystyle2010/backup-manager/internal/store"
)

// Token is one API token (.api_tokens.json, stored as sha256).
type Token struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Scope    string `json:"scope"`
	Prefix   string `json:"prefix"`
	Hash     string `json:"hash"`
	Created  int64  `json:"created"`
	LastUsed *int64 `json:"last_used"`
}

// TokenView is a Token without its hash.
type TokenView struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Scope    string `json:"scope"`
	Prefix   string `json:"prefix"`
	Created  int64  `json:"created"`
	LastUsed *int64 `json:"last_used"`
}

var ErrTooManyTokens = errors.New("too_many_tokens")

func (s *Store) tokens() []Token {
	var t []Token
	_ = store.ReadJSON(s.path(".api_tokens.json"), &t)
	return t
}

func (s *Store) ListTokens() []TokenView {
	out := []TokenView{}
	for _, t := range s.tokens() {
		out = append(out, TokenView{t.ID, t.Name, t.Scope, t.Prefix, t.Created, t.LastUsed})
	}
	return out
}

// CreateToken returns the raw token (shown once). Max 20.
func (s *Store) CreateToken(name, scope string) (string, error) {
	raw := "cbm_" + base64.RawURLEncoding.EncodeToString(randBytes(32))
	s.mu.Lock()
	defer s.mu.Unlock()
	toks := s.tokens()
	if len(toks) >= 20 {
		return "", ErrTooManyTokens
	}
	toks = append(toks, Token{ID: randHex(6), Name: truncRunes(name, 40), Scope: scope, Prefix: raw[:10],
		Hash: sha256Hex(raw), Created: time.Now().Unix()})
	return raw, store.WriteJSON(s.path(".api_tokens.json"), toks)
}

func (s *Store) RevokeToken(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Token{}
	for _, t := range s.tokens() {
		if t.ID != id {
			out = append(out, t)
		}
	}
	_ = store.WriteJSON(s.path(".api_tokens.json"), out)
}

// VerifyToken returns the token for a raw "cbm_…" value, or nil.
func (s *Store) VerifyToken(raw string) *Token {
	if !strings.HasPrefix(raw, "cbm_") || len(raw) > 100 || s.Mode() == "setup" {
		return nil
	}
	h := sha256Hex(raw)
	s.mu.Lock()
	defer s.mu.Unlock()
	toks := s.tokens()
	for i := range toks {
		if subtle.ConstantTimeCompare([]byte(toks[i].Hash), []byte(h)) == 1 {
			now := time.Now().Unix()
			if toks[i].LastUsed == nil || now-*toks[i].LastUsed > 300 {
				toks[i].LastUsed = &now
				_ = store.WriteJSON(s.path(".api_tokens.json"), toks)
			}
			t := toks[i]
			return &t
		}
	}
	return nil
}
