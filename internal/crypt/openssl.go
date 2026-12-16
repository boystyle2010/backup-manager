package crypt

import (
	"bufio"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"errors"
	"io"

	"golang.org/x/crypto/pbkdf2"
)

// DecryptOpenSSL reads files made by `openssl enc -aes-256-cbc -salt -pbkdf2` (older backups):
// "Salted__" | salt (8) | AES-256-CBC, key + IV = PBKDF2-HMAC-SHA256(password, salt, 10000, 48), PKCS#7.
// A wrong password shows up as bad padding (ErrWrongPassword); there is no MAC in this format.
func DecryptOpenSSL(dst io.Writer, src io.Reader, password string, check func() error) error {
	br := bufio.NewReaderSize(src, 1<<20)
	head := make([]byte, 16)
	if _, err := io.ReadFull(br, head); err != nil || string(head[:8]) != "Salted__" {
		return errors.New("not an openssl file")
	}
	kiv := pbkdf2.Key([]byte(password), head[8:], 10000, 48, sha256.New)
	b, _ := aes.NewCipher(kiv[:32])
	cbc := cipher.NewCBCDecrypter(b, kiv[32:])
	buf := make([]byte, 1<<20)
	var pending []byte // last block, held back until we know it is the last one
	for {
		if check != nil {
			if err := check(); err != nil {
				return err
			}
		}
		n, err := io.ReadFull(br, buf)
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return err
		}
		if n%aes.BlockSize != 0 {
			return ErrDamaged
		}
		if n > 0 {
			cbc.CryptBlocks(buf[:n], buf[:n])
			// write the block held back last round, hold back the new last block (it carries the padding)
			if _, werr := dst.Write(pending); werr != nil {
				return werr
			}
			if _, werr := dst.Write(buf[:n-aes.BlockSize]); werr != nil {
				return werr
			}
			pending = append(pending[:0], buf[n-aes.BlockSize:n]...)
		}
		if n < len(buf) {
			break
		}
	}
	if len(pending) != aes.BlockSize {
		return ErrDamaged
	}
	pad := int(pending[aes.BlockSize-1])
	if pad < 1 || pad > aes.BlockSize || !bytes.Equal(pending[aes.BlockSize-pad:], bytes.Repeat([]byte{byte(pad)}, pad)) {
		return ErrWrongPassword
	}
	_, err := dst.Write(pending[:aes.BlockSize-pad])
	return err
}

// DecryptAny picks the format from the first bytes (CBMENC1 or openssl "Salted__").
func DecryptAny(dst io.Writer, src io.Reader, password string, check func() error) error {
	br := bufio.NewReaderSize(src, 1<<20)
	head, _ := br.Peek(8)
	if IsCBMENC(head) {
		return Decrypt(dst, br, password, check)
	}
	return DecryptOpenSSL(dst, br, password, check)
}
