package auth

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/boystyle2010/backup-manager/internal/store"
)

// Sign-in from Home OS: the user creates a link code "hos_…" here and pastes it into Home OS.
// Home OS opens /api/auth/homeos?ticket=… with
//   v1.<b64url JSON {iss:"homeos", user, iat, exp, nonce}>.<b64url HMAC-SHA256(code, "v1." + JSON part)>
// valid at most 120 s, each nonce once. .homeos_link.json: {code, created, last_used}.

func (s *Store) homeos() map[string]any {
	m := map[string]any{}
	if store.ReadJSON(s.path(".homeos_link.json"), &m) != nil || m == nil {
		return map[string]any{}
	}
	return m
}

func (s *Store) HomeOSStatus() map[string]any {
	d := s.homeos()
	code, _ := d["code"].(string)
	return map[string]any{"enabled": code != "", "created": d["created"], "last_used": d["last_used"]}
}

func (s *Store) HomeOSCreate() string {
	code := "hos_" + base64.RawURLEncoding.EncodeToString(randBytes(32))
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = store.WriteJSON(s.path(".homeos_link.json"), map[string]any{"code": code, "created": time.Now().Unix(), "last_used": nil})
	s.nonces = map[string]int64{}
	return code
}

func (s *Store) HomeOSRemove() {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = os.Remove(s.path(".homeos_link.json"))
}

func b64urlLoose(v string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(v, "="))
}

// intClaim accepts only a JSON integer (Python isinstance(x, int)).
func intClaim(v any) (int64, bool) {
	n, ok := v.(json.Number)
	if !ok || strings.ContainsAny(string(n), ".eE") {
		return 0, false
	}
	i, err := n.Int64()
	return i, err == nil
}

func (s *Store) HomeOSVerify(ticket string) bool {
	d := s.homeos()
	code, _ := d["code"].(string)
	if code == "" || len(ticket) > 2048 {
		return false
	}
	parts := strings.Split(ticket, ".")
	if len(parts) != 3 || parts[0] != "v1" {
		return false
	}
	m := hmac.New(sha256.New, []byte(code))
	m.Write([]byte("v1." + parts[1]))
	want := m.Sum(nil)
	got, err1 := b64urlLoose(parts[2])
	body, err2 := b64urlLoose(parts[1])
	if err1 != nil || err2 != nil || !hmac.Equal(want, got) {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var claims map[string]any
	if dec.Decode(&claims) != nil || claims == nil {
		return false
	}
	now := time.Now().Unix()
	iat, ok1 := intClaim(claims["iat"])
	exp, ok2 := intClaim(claims["exp"])
	nonce, ok3 := claims["nonce"].(string)
	if claims["iss"] != "homeos" || !ok1 || !ok2 || !ok3 {
		return false
	}
	if n := utf8.RuneCountInString(nonce); n < 16 || n > 128 {
		return false
	}
	if exp < now || iat > now+30 || exp-iat > 120 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for n, e := range s.nonces {
		if e < now {
			delete(s.nonces, n)
		}
	}
	if _, seen := s.nonces[nonce]; seen {
		return false // replayed
	}
	s.nonces[nonce] = exp
	d["last_used"] = now
	_ = store.WriteJSON(s.path(".homeos_link.json"), d)
	return true
}
