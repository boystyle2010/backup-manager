package safety

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"regexp"
	"sync"

	"github.com/boystyle2010/backup-manager/internal/store"
)

var keyRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Signer signs the security-relevant manifest fields with HMAC-SHA256. Keys live in
// BACKUP_ROOT/.manifest_keys (first = signing key); more come from imported recovery keys.
type Signer struct {
	path string
	mu   sync.Mutex
}

func NewSigner(path string) (*Signer, error) {
	s := &Signer{path: path}
	if len(s.Keys()) == 0 {
		k := make([]byte, 32)
		if _, err := rand.Read(k); err != nil {
			return nil, err
		}
		if err := s.write([]string{hex.EncodeToString(k)}); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (s *Signer) Keys() []string {
	b, err := os.ReadFile(s.path)
	if err != nil {
		return nil
	}
	var raw []any
	if json.Unmarshal(b, &raw) != nil {
		return nil
	}
	var out []string
	for _, k := range raw {
		if str, ok := k.(string); ok && keyRe.MatchString(str) {
			out = append(out, str)
		}
	}
	return out
}

func (s *Signer) write(keys []string) error {
	b, _ := json.Marshal(keys)
	return store.WritePrivate(s.path, b)
}

// AddKeys appends valid keys that are not known yet (from a recovery key).
func (s *Signer) AddKeys(keys any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.Keys()
	list, _ := keys.([]any)
	for _, k := range list {
		str, ok := k.(string)
		if !ok || !keyRe.MatchString(str) {
			continue
		}
		known := false
		for _, c := range cur {
			known = known || c == str
		}
		if !known {
			cur = append(cur, str)
		}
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

// Sign returns the hex signature of a manifest with the first key.
func (s *Signer) Sign(m map[string]any) string {
	keys := s.Keys()
	if len(keys) == 0 {
		return ""
	}
	return mac(keys[0], payload(m))
}

// Verify checks "sig" against every known key.
func (s *Signer) Verify(m map[string]any) bool {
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
