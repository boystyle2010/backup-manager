package safety

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"sync"

	"github.com/boystyle2010/backup-manager/internal/store"
)

var keyRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ErrKeysDamaged means .manifest_keys exists but is not a list of signing keys.
// The file is not overwritten: a missing file is a first run (new key, old signatures die),
// a damaged file is not. Import (AddKeys) is the repair path.
var ErrKeysDamaged = errors.New("keys_damaged")

// Signer signs the security-relevant manifest fields with HMAC-SHA256. Keys live in
// BACKUP_ROOT/.manifest_keys (first = signing key); more come from imported recovery keys.
type Signer struct {
	path    string
	mu      sync.Mutex
	damaged bool
}

func NewSigner(path string) (*Signer, error) {
	s := &Signer{path: path}
	_, missing, damaged := s.read()
	if damaged {
		s.damaged = true
		return s, nil
	}
	if !missing {
		return s, nil
	}
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return nil, err
	}
	if err := s.write([]string{hex.EncodeToString(k)}); err != nil {
		return nil, err
	}
	return s, nil
}

// Damaged is latched until a recovery-key import rewrites a valid key list.
func (s *Signer) Damaged() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.damaged {
		return true
	}
	_, _, damaged := s.read()
	if damaged {
		s.damaged = true
	}
	return s.damaged
}

// read classifies the key file. Only ENOENT is missing (first run). An empty list, bad JSON,
// a non-regular file or a key that is not 64 hex chars is damaged — never "no keys, mint one".
func (s *Signer) read() (keys []string, missing, damaged bool) {
	fi, err := os.Lstat(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true, false
		}
		return nil, false, true
	}
	if !fi.Mode().IsRegular() {
		return nil, false, true
	}
	b, err := os.ReadFile(s.path)
	if err != nil {
		return nil, false, true
	}
	var raw []any
	if json.Unmarshal(b, &raw) != nil || raw == nil || len(raw) == 0 {
		return nil, false, true
	}
	out := make([]string, 0, len(raw))
	for _, k := range raw {
		str, ok := k.(string)
		if !ok || !keyRe.MatchString(str) {
			return nil, false, true
		}
		out = append(out, str)
	}
	return out, false, false
}

func (s *Signer) Keys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.damaged {
		return nil
	}
	keys, _, damaged := s.read()
	if damaged {
		s.damaged = true
		return nil
	}
	return keys
}

func (s *Signer) write(keys []string) error {
	b, _ := json.Marshal(keys)
	return store.WritePrivate(s.path, b)
}

func validKeys(keys any) []string {
	list, _ := keys.([]any)
	var out []string
	seen := map[string]bool{}
	for _, k := range list {
		str, ok := k.(string)
		if !ok || !keyRe.MatchString(str) || seen[str] {
			continue
		}
		seen[str] = true
		out = append(out, str)
	}
	return out
}

// AddKeys appends valid keys that are not known yet (from a recovery key).
// A damaged file is replaced by the imported keys — that is the repair, and it does not run when
// the import contains no valid key.
func (s *Signer) AddKeys(keys any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	incoming := validKeys(keys)
	if s.damaged {
		if len(incoming) == 0 {
			return ErrKeysDamaged
		}
		if err := s.write(incoming); err != nil {
			return err
		}
		s.damaged = false
		return nil
	}
	cur, _, damaged := s.read()
	if damaged {
		s.damaged = true
		if len(incoming) == 0 {
			return ErrKeysDamaged
		}
		if err := s.write(incoming); err != nil {
			return err
		}
		s.damaged = false
		return nil
	}
	for _, str := range incoming {
		known := false
		for _, c := range cur {
			if c == str {
				known = true
				break
			}
		}
		if !known {
			cur = append(cur, str)
		}
	}
	if len(cur) == 0 {
		return nil
	}
	return s.write(cur)
}

var signedFields = []string{"app_name", "version_id", "archive_file", "encrypted", "sha256", "spec_sha256", "mounts_map"}

func payload(m map[string]any) []byte {
	f := map[string]any{}
	for _, k := range signedFields {
		f[k] = m[k]
	}
	return CanonicalJSON(f)
}

func mac(keyHex string, p []byte) string {
	k, _ := hex.DecodeString(keyHex)
	h := hmac.New(sha256.New, k)
	h.Write(p)
	return hex.EncodeToString(h.Sum(nil))
}

// Sign returns the hex signature of a manifest with the first key. A damaged key file signs nothing.
func (s *Signer) Sign(m map[string]any) string {
	keys := s.Keys()
	if len(keys) == 0 {
		return ""
	}
	return mac(keys[0], payload(m))
}

// Verify checks "sig" against every known key. Damaged keys never verify.
func (s *Signer) Verify(m map[string]any) bool {
	if s.Damaged() {
		return false
	}
	sig, ok := m["sig"].(string)
	if !ok {
		return false
	}
	p := payload(m)
	for _, k := range s.Keys() {
		if hmac.Equal([]byte(mac(k, p)), []byte(sig)) {
			return true
		}
	}
	return false
}
