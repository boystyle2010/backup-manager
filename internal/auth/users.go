// Package auth ports app/auth.py: account, sessions, two-step verification, API tokens,
// Home OS tickets and the login rate limit. Files in BACKUP_ROOT keep the Python format, so an
// update from the Python image keeps the account, the signed-in devices, 2FA and tokens.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/scrypt"

	"github.com/boystyle2010/backup-manager/internal/store"
)

const SessionCookie = "cbm_sess"

// Options are the parts of the configuration auth needs.
type Options struct {
	DataDir        string
	LockSeconds    int // LOGIN_LOCK_SECONDS (default 300)
	AdminUser      string
	AdminPass      string
	Disabled       bool
	TrustedProxies string
	ProxyHeader    string // TRUSTED_PROXY_HEADER: the one header a trusted proxy sets
}

type Store struct {
	dir      string
	envUser  string
	envPass  string
	disabled bool
	secret   string
	trusted  []netMatcher
	// proxyHeader: canonical name, "" = trust no header
	proxyHeader string

	mu       sync.Mutex
	sessions map[string]*Session // lazily loaded from .sessions.json
	flushed  time.Time
	nonces   map[string]int64 // Home OS ticket nonces -> exp
	fails    map[string][]time.Time
	gfails   []time.Time
	guard    *guardFile
	lockFor  time.Duration

	// authDamaged latches a bad .auth.json. It is not s.mu: CreateFirstAccount holds s.mu and calls Mode.
	// The latch is ignored while ADMIN_PASS or AUTH_DISABLED is set: those modes do not read the file,
	// so a corrupt file must not lock the break-glass login (and must not become setup either).
	authDamaged     atomic.Bool
	authDamageNoted atomic.Bool
	gateMu          sync.Mutex
	gates           map[string]*ipGate
	hashSlots       chan struct{} // at most 2 concurrent scrypts

	// OnEvent(kind, ip, info) is called after "ip_locked" / "ip_blocked" (history, notification).
	OnEvent func(kind, ip string, info map[string]any)
}

func New(o Options) (*Store, error) {
	if err := os.MkdirAll(o.DataDir, 0o755); err != nil {
		return nil, err
	}
	s := &Store{
		dir: o.DataDir, envUser: o.AdminUser, envPass: o.AdminPass, disabled: o.Disabled,
		nonces: map[string]int64{}, fails: map[string][]time.Time{},
		trusted: parseNetworks(o.TrustedProxies), lockFor: 300 * time.Second,
		gates: map[string]*ipGate{}, hashSlots: make(chan struct{}, 2),
	}
	s.proxyHeader = proxyHeader(o.ProxyHeader, s.trusted)
	if o.LockSeconds > 0 {
		s.lockFor = time.Duration(o.LockSeconds) * time.Second
	}
	if s.envUser == "" {
		s.envUser = "admin"
	}
	sec, err := s.loadSecret()
	if err != nil {
		return nil, err
	}
	s.secret = sec
	if s.disabled {
		log.Print("[SECURITY WARNING] AUTH_DISABLED=true: the web UI and API are open to anyone who can reach this port.")
	}
	return s, nil
}

func (s *Store) path(name string) string { return filepath.Join(s.dir, name) }

func (s *Store) loadSecret() (string, error) {
	f := s.path(".session_secret")
	if _, err := os.Stat(f); os.IsNotExist(err) {
		if err := store.WritePrivate(f, []byte(randHex(32))); err != nil {
			return "", err
		}
	}
	b, err := os.ReadFile(f)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

// ---------- mode / account ----------

type account struct {
	User    string      `json:"user"`
	Salt    string      `json:"salt"`
	Hash    string      `json:"hash"`
	Ver     json.Number `json:"ver,omitempty"`
	Created int64       `json:"created,omitempty"`
}

// Mode is "disabled", "env", "stored", "setup" or "damaged".
// ADMIN_PASS (env) and AUTH_DISABLED do not consult .auth.json, so a damaged file does not change
// those modes and cannot fall through to setup. Without them, only a missing file is setup; anything
// else latches "damaged" until restart.
func (s *Store) Mode() string {
	if s.disabled {
		return "disabled"
	}
	if s.envPass != "" {
		return "env"
	}
	s.refreshAuth()
	if s.authDamaged.Load() {
		return "damaged"
	}
	if s.stored() != nil {
		return "stored"
	}
	return "setup"
}

// Damaged reports the .auth.json latch when that file is the account.
// ADMIN_PASS and AUTH_DISABLED ignore it (the file is not the credential) and log once.
func (s *Store) Damaged() bool {
	if s.disabled || s.envPass != "" {
		s.noteIgnoredAuthDamage()
		return false
	}
	s.refreshAuth()
	return s.authDamaged.Load()
}

func (s *Store) noteIgnoredAuthDamage() {
	s.refreshAuth()
	if !s.authDamaged.Load() || !s.authDamageNoted.CompareAndSwap(false, true) {
		return
	}
	why := "ADMIN_PASS"
	if s.disabled {
		why = "AUTH_DISABLED"
	}
	log.Printf("[auth] .auth.json is damaged and ignored because %s is set. Login does not use that file. Fix or delete it before turning that off, or the next start will lock the app.", why)
}

// refreshAuth latches anything except a missing file or a real account object.
// Only ENOENT is "no account" (setup). {}, truncated JSON, a directory, a symlink or a wrong type is damaged.
func (s *Store) refreshAuth() {
	if s.authDamaged.Load() {
		return
	}
	p := s.path(".auth.json")
	fi, err := os.Lstat(p)
	if err != nil {
		if os.IsNotExist(err) {
			return
		}
		s.authDamaged.Store(true)
		return
	}
	if !fi.Mode().IsRegular() {
		s.authDamaged.Store(true)
		return
	}
	b, err := os.ReadFile(p)
	if err != nil {
		s.authDamaged.Store(true)
		return
	}
	var raw map[string]any
	if json.Unmarshal(b, &raw) != nil || len(raw) == 0 {
		s.authDamaged.Store(true)
		return
	}
	user, uOK := raw["user"].(string)
	hash, hOK := raw["hash"].(string)
	salt, sOK := raw["salt"].(string)
	if !uOK || !hOK || !sOK || user == "" || hash == "" || salt == "" {
		s.authDamaged.Store(true)
	}
}

func (s *Store) stored() *account {
	s.refreshAuth()
	if s.authDamaged.Load() {
		return nil
	}
	var a account
	if store.ReadJSON(s.path(".auth.json"), &a) != nil || a.User == "" || a.Hash == "" || a.Salt == "" {
		return nil
	}
	return &a
}

func (s *Store) Username() string {
	if s.Mode() == "stored" {
		if a := s.stored(); a != nil {
			return a.User
		}
	}
	return s.envUser
}

// fingerprint changes whenever the credentials change, which ends every old session.
func (s *Store) fingerprint() string {
	switch s.Mode() {
	case "env":
		return sha256Hex(fmt.Sprintf("env:%s:%s", s.envUser, s.envPass))
	case "stored":
		a := s.stored()
		ver := a.Ver.String()
		if ver == "" {
			ver = "0"
		}
		return sha256Hex(fmt.Sprintf("stored:%s:%s:%s", a.User, a.Hash, ver))
	}
	return "none"
}

func (s *Store) CheckPassword(username, password string) bool {
	u := []byte(strings.ToLower(strings.TrimSpace(username)))
	switch s.Mode() {
	case "env":
		uok := subtle.ConstantTimeCompare(u, []byte(strings.ToLower(s.envUser))) == 1
		pok := subtle.ConstantTimeCompare([]byte(password), []byte(s.envPass)) == 1
		return uok && pok
	case "stored":
		a := s.stored()
		if a == nil {
			return false
		}
		uok := subtle.ConstantTimeCompare(u, []byte(strings.ToLower(a.User))) == 1
		h, err := hashPassword(password, a.Salt)
		pok := err == nil && subtle.ConstantTimeCompare([]byte(h), []byte(a.Hash)) == 1
		return uok && pok
	}
	return false
}

// CreateFirstAccount only succeeds while no account exists. The password is hashed outside s.mu.
func (s *Store) CreateFirstAccount(username, password string) bool {
	if s.Mode() != "setup" {
		return false
	}
	salt := randHex(16)
	h, err := hashPassword(password, salt)
	if err != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Mode() != "setup" {
		return false
	}
	return s.writeAccount(username, salt, h, 1) == nil
}

func (s *Store) ChangePassword(newPassword string) error {
	salt := randHex(16)
	h, err := hashPassword(newPassword, salt)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.stored()
	if a == nil {
		return fmt.Errorf("Password is managed by ADMIN_PASS in docker-compose")
	}
	ver, _ := a.Ver.Int64()
	if a.Ver == "" {
		ver = 1
	}
	if err := s.writeAccount(a.User, salt, h, ver+1); err != nil {
		return err
	}
	s.sessions = map[string]*Session{}
	return s.saveSessions()
}

func (s *Store) writeAccount(username, salt, hash string, ver int64) error {
	if s.authDamaged.Load() {
		return fmt.Errorf("auth file damaged")
	}
	return store.WriteJSON(s.path(".auth.json"), account{
		User: strings.TrimSpace(username), Salt: salt, Hash: hash,
		Ver: json.Number(fmt.Sprint(ver)), Created: time.Now().Unix(),
	})
}

// ValidateNewCredentials returns an error code for the UI ("bad_username", "weak_password") or "".
func ValidateNewCredentials(username, password string) string {
	n := utf8.RuneCountInString(username)
	if n == 0 || n > 64 {
		return "bad_username"
	}
	for _, c := range username {
		if !(unicode.IsLetter(c) || unicode.IsDigit(c) || strings.ContainsRune("._-@", c)) {
			return "bad_username"
		}
	}
	if p := utf8.RuneCountInString(password); p < 8 || p > 256 {
		return "weak_password"
	}
	return ""
}

// hashPassword = hashlib.scrypt(pw, salt=bytes.fromhex(salt), n=2**14, r=8, p=1, dklen=32).hex()
func hashPassword(password, saltHex string) (string, error) {
	salt, err := hex.DecodeString(saltHex)
	if err != nil {
		return "", err
	}
	k, err := scrypt.Key([]byte(password), salt, 1<<14, 8, 1, 32)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(k), nil
}

// ---------- small helpers ----------

func randBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

func randHex(n int) string { return hex.EncodeToString(randBytes(n)) }

func sha256Hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// truncRunes cuts s to at most n characters (Python s[:n]).
func truncRunes(s string, n int) string {
	i := 0
	for pos := range s {
		if i == n {
			return s[:pos]
		}
		i++
	}
	return s
}
