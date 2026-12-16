package parity

import (
	"crypto/hmac"
	"crypto/sha256"
	"net/http"
	"os"
)

type httpRequest = http.Request

func hmacSHA256(key, msg []byte) []byte {
	m := hmac.New(sha256.New, key)
	m.Write(msg)
	return m.Sum(nil)
}

func makeShortDir() (string, error) { return os.MkdirTemp("/tmp", "pd") }

func removeAll(dir string) { os.RemoveAll(dir) }
