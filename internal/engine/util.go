package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/boystyle2010/backup-manager/internal/crypt"
)

// pyFloat prints a float like Python's str(): 5.0, 3.45, 10.0.
func pyFloat(f float64) string {
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.ContainsAny(s, ".eE") {
		s += ".0"
	}
	return s
}

func roundN(f float64, n int) float64 {
	p := math.Pow(10, float64(n))
	return math.RoundToEven(f*p) / p
}

const gib = 1 << 30

// sha256File hashes a file, checking for cancel between chunks.
func sha256File(p string, check func() error) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, 8<<20)
	for {
		if check != nil {
			if err := check(); err != nil {
				return "", err
			}
		}
		n, err := f.Read(buf)
		h.Write(buf[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func encryptFile(src, dst, password string, check func() error) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	err = crypt.Encrypt(out, in, password, check)
	if e := out.Sync(); err == nil {
		err = e
	}
	if e := out.Close(); err == nil {
		err = e
	}
	if err != nil {
		os.Remove(dst)
	}
	return err
}
