package safety

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"strings"

	"golang.org/x/crypto/scrypt"
)

const keyV2 = "CBMKEY2:"

func recoveryKDF(pass string, salt []byte) ([]byte, error) {
	return scrypt.Key([]byte(pass), salt, 1<<15, 8, 1, 32)
}

// EncryptRecoveryKey: "CBMKEY2:" + base64url(salt16 | nonce12 | AES-256-GCM(json)), key = scrypt(passphrase).
func EncryptRecoveryKey(data map[string]any, passphrase string) (string, error) {
	salt, nonce := make([]byte, 16), make([]byte, 12)
	rand.Read(salt)
	rand.Read(nonce)
	key, err := recoveryKDF(passphrase, salt)
	if err != nil {
		return "", err
	}
	blk, _ := aes.NewCipher(key)
	g, _ := cipher.NewGCM(blk)
	pt, err := json.Marshal(data)
	if err != nil {
		return "", err
	}
	ct := g.Seal(nil, nonce, pt, []byte(keyV2))
	blob := append(append(salt, nonce...), ct...)
	return keyV2 + base64.RawURLEncoding.EncodeToString(blob), nil
}

// DecryptRecoveryKey accepts the v2 format and the old plain base64 "CBMKEY:" format.
func DecryptRecoveryKey(raw, passphrase string) (map[string]any, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) > 2*1024*1024 {
		return nil, verr("recovery key too large")
	}
	var pt []byte
	if strings.HasPrefix(raw, keyV2) {
		b := strings.TrimRight(raw[len(keyV2):], "=")
		blob, err := base64.RawURLEncoding.DecodeString(b)
		if err != nil || len(blob) < 16+12+16 {
			return nil, verr("recovery key damaged")
		}
		key, err := recoveryKDF(passphrase, blob[:16])
		if err != nil {
			return nil, err
		}
		blk, _ := aes.NewCipher(key)
		g, _ := cipher.NewGCM(blk)
		if pt, err = g.Open(nil, blob[16:28], blob[28:], []byte(keyV2)); err != nil {
			return nil, verr("wrong passphrase")
		}
	} else {
		raw = strings.TrimPrefix(raw, "CBMKEY:")
		var err error
		if pt, err = base64.StdEncoding.DecodeString(raw); err != nil {
			return nil, verr("recovery key invalid")
		}
	}
	var data map[string]any
	d := json.NewDecoder(bytes.NewReader(pt))
	if err := d.Decode(&data); err != nil || data == nil {
		return nil, verr("recovery key invalid")
	}
	return data, nil
}
