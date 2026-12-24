// Package crypt encrypts backup archives: AES-256-GCM in 1 MiB chunks ("CBMENC1"), the same format as
// app/archive_crypto.py, and reads the openssl "enc -aes-256-cbc -pbkdf2" files of older backups.
//
//	header  = "CBMENC1\n" | log2N (1) | r (1) | p (1) | salt (16) | nonce prefix (7) | chunk size (4, BE)
//	chunk i = AES-256-GCM(key, nonce = prefix | i (4, BE) | last (1), plaintext, aad = header)
//
// key = scrypt(password, salt, 2^log2N, r, p, 32). The last chunk (possibly empty) is flagged, so a cut,
// reordered or extended file does not decrypt.
package crypt

import (
	"bufio"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"

	"golang.org/x/crypto/scrypt"
)

const (
	Magic     = "CBMENC1\n"
	HeaderLen = len(Magic) + 3 + 16 + 7 + 4
	Chunk     = 1 << 20
	tagLen    = 16
	log2N     = 15
	paramR    = 8
	paramP    = 1
)

var (
	ErrWrongPassword = errors.New("wrong password")
	ErrDamaged       = errors.New("file damaged or modified")
	ErrNotCBMENC     = errors.New("not a CBMENC1 file")
)

// scryptParams are the (log2N, r, p) tuples Encrypt has written. Append a row when those constants
// change. Decrypt rejects every other tuple before scrypt.Key: the old wide range could allocate gigabytes.
var scryptParams = [][3]int{{log2N, paramR, paramP}}

func scryptAllowed(n, r, p int) bool {
	for _, row := range scryptParams {
		if n == row[0] && r == row[1] && p == row[2] {
			return true
		}
	}
	return false
}

func newGCM(password string, salt []byte, n, r, p int) (cipher.AEAD, error) {
	key, err := scrypt.Key([]byte(password), salt, 1<<n, r, p, 32)
	if err != nil {
		return nil, err
	}
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

func nonce(prefix []byte, i uint32, last bool) []byte {
	n := make([]byte, 12)
	copy(n, prefix)
	binary.BigEndian.PutUint32(n[7:11], i)
	if last {
		n[11] = 1
	}
	return n
}

// Encrypt reads src to the end and writes the CBMENC1 stream to dst. check (optional) runs per chunk.
func Encrypt(dst io.Writer, src io.Reader, password string, check func() error) error {
	if password == "" {
		return errors.New("no password")
	}
	header := make([]byte, 0, HeaderLen)
	header = append(header, Magic...)
	header = append(header, log2N, paramR, paramP)
	rnd := make([]byte, 16+7)
	if _, err := rand.Read(rnd); err != nil {
		return err
	}
	header = append(header, rnd...)
	header = binary.BigEndian.AppendUint32(header, Chunk)
	salt, prefix := rnd[:16], rnd[16:]
	g, err := newGCM(password, salt, log2N, paramR, paramP)
	if err != nil {
		return err
	}
	if _, err := dst.Write(header); err != nil {
		return err
	}
	br := bufio.NewReaderSize(src, Chunk)
	buf := make([]byte, Chunk)
	out := make([]byte, 0, Chunk+tagLen)
	for i := uint32(0); ; i++ {
		if check != nil {
			if err := check(); err != nil {
				return err
			}
		}
		n, err := io.ReadFull(br, buf)
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return err
		}
		last := n < Chunk
		if !last { // a full chunk is the last one when nothing follows
			if _, perr := br.Peek(1); perr == io.EOF {
				last = true
			} else if perr != nil {
				return perr
			}
		}
		out = g.Seal(out[:0], nonce(prefix, i, last), buf[:n], header)
		if _, err := dst.Write(out); err != nil {
			return err
		}
		if last {
			return nil
		}
		if i == 0xFFFFFFFF {
			return errors.New("file too large")
		}
	}
}

// Decrypt writes the plaintext of a CBMENC1 stream. ErrWrongPassword / ErrDamaged on failure.
func Decrypt(dst io.Writer, src io.Reader, password string, check func() error) error {
	br := bufio.NewReaderSize(src, Chunk+tagLen+1)
	header := make([]byte, HeaderLen)
	if _, err := io.ReadFull(br, header); err != nil || !bytes.HasPrefix(header, []byte(Magic)) {
		return ErrNotCBMENC
	}
	n, r, p := int(header[8]), int(header[9]), int(header[10])
	salt, prefix := header[11:27], header[27:34]
	chunk := int(binary.BigEndian.Uint32(header[34:38]))
	if !scryptAllowed(n, r, p) || chunk < 1024 || chunk > 16<<20 {
		return errors.New("unsupported parameters")
	}
	g, err := newGCM(password, salt, n, r, p)
	if err != nil {
		return err
	}
	size := chunk + tagLen
	buf := make([]byte, size)
	out := make([]byte, 0, chunk)
	for i := uint32(0); ; i++ {
		if check != nil {
			if err := check(); err != nil {
				return err
			}
		}
		m, err := io.ReadFull(br, buf)
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return err
		}
		last := m < size
		if !last {
			if _, perr := br.Peek(1); perr == io.EOF {
				last = true
			}
		}
		if m < tagLen {
			return ErrDamaged
		}
		out, err = g.Open(out[:0], nonce(prefix, i, last), buf[:m], header)
		if err != nil {
			if i == 0 {
				if _, e2 := g.Open(nil, nonce(prefix, 0, !last), buf[:m], header); e2 == nil {
					return ErrDamaged // right password, file cut or extended
				}
				return ErrWrongPassword
			}
			return ErrDamaged
		}
		if _, err := dst.Write(out); err != nil {
			return err
		}
		if last {
			return nil
		}
	}
}

// IsCBMENC tells whether the data starts with the CBMENC1 magic.
func IsCBMENC(head []byte) bool { return bytes.HasPrefix(head, []byte(Magic)) }
