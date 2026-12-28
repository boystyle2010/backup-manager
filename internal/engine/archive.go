package engine

import (
	"archive/tar"
	"bufio"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/klauspost/compress/gzip"
	"github.com/klauspost/compress/zstd"

	"github.com/boystyle2010/backup-manager/internal/crypt"
)

// ---- which files are left out of a backup ----

var excludedDirs = map[string]bool{".stversions": true, "__pycache__": true, ".cache": true, "index-v2": true, "index-v0.14.0.db": true}

func isIgnoredFile(name string) bool {
	if strings.Contains(name, "sync-conflict") || strings.Contains(name, ".corrupt") {
		return true
	}
	if strings.HasPrefix(name, ".syncthing.") || strings.HasPrefix(name, "~syncthing~") {
		return true
	}
	for _, suf := range []string{".old", ".db-wal", ".db-shm", ".log.1", ".log.fault"} {
		if strings.HasSuffix(name, suf) {
			return true
		}
	}
	return false
}

func isExcludedDir(name string) bool { return excludedDirs[name] || strings.HasPrefix(name, "index-v") }

// fnmatch is Python's fnmatch.fnmatch on POSIX: "*" also matches "/".
func fnmatch(name, pat string) bool {
	// path.Match stops "*" at "/", so match segment-insensitive by replacing "/" with a byte no
	// pattern uses, in both strings.
	const sep = "\x00"
	ok, err := path.Match(strings.ReplaceAll(pat, "/", sep), strings.ReplaceAll(name, "/", sep))
	return err == nil && ok
}

// PathExcluded: rel = path inside the mount ("cache/x.jpg"). A pattern matches the whole relative path
// or any one name, e.g. "cache", "*.log", "transcodes/*", "data/thumbs".
func PathExcluded(rel string, patterns []string) bool {
	if len(patterns) == 0 || rel == "" || rel == "." {
		return false
	}
	parts := strings.Split(rel, "/")
	for _, pat := range patterns {
		if fnmatch(rel, pat) {
			return true
		}
		if !strings.Contains(pat, "/") {
			for _, p := range parts {
				if fnmatch(p, pat) {
					return true
				}
			}
		} else {
			for i := 1; i < len(parts); i++ {
				if fnmatch(strings.Join(parts[:i], "/"), pat) {
					return true
				}
			}
		}
	}
	return false
}

// ---- writing ----

type archiveWriter struct {
	f    *os.File
	bw   *bufio.Writer
	comp io.WriteCloser
	tw   *tar.Writer
}

func newArchiveWriter(p string, useZstd bool) (*archiveWriter, error) {
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	a := &archiveWriter{f: f, bw: bufio.NewWriterSize(f, 1<<20)}
	if useZstd {
		a.comp, err = zstd.NewWriter(a.bw, zstd.WithEncoderLevel(zstd.SpeedDefault))
	} else {
		a.comp, err = gzip.NewWriterLevel(a.bw, gzip.DefaultCompression)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	a.tw = tar.NewWriter(a.comp)
	return a, nil
}

func (a *archiveWriter) Close() error {
	err := a.tw.Close()
	if e := a.comp.Close(); err == nil {
		err = e
	}
	if e := a.bw.Flush(); err == nil {
		err = e
	}
	if e := a.f.Sync(); err == nil {
		err = e
	}
	if e := a.f.Close(); err == nil {
		err = e
	}
	return err
}

func (a *archiveWriter) abort() { a.f.Close() }

// tarSource walks one mount into the archive with the same rules as the Python server.
type tarSource struct {
	tw       *tar.Writer
	excludes []string
	skipDir  string          // BACKUP_ROOT: never archived
	at       map[string]bool // bounds of the mount being walked: only an empty folder is written
	onEntry  func(size int64) error
	check    func() error // cancelled? also asked while a large file is copied
}

// checkedReader stops a long copy as soon as the task is cancelled (docker stop, Cancel button).
type checkedReader struct {
	r     io.Reader
	check func() error
}

func (c checkedReader) Read(p []byte) (int, error) {
	if c.check != nil {
		if err := c.check(); err != nil {
			return 0, err
		}
	}
	return c.r.Read(p)
}

func header(full, arc string, fi fs.FileInfo) (*tar.Header, error) {
	link := ""
	if fi.Mode()&fs.ModeSymlink != 0 {
		l, err := os.Readlink(full)
		if err != nil {
			return nil, err
		}
		link = l
	}
	h, err := tar.FileInfoHeader(fi, link)
	if err != nil {
		return nil, err
	}
	h.Name = arc
	if fi.IsDir() {
		h.Name += "/"
	}
	h.Uname, h.Gname = "", ""
	h.Format = tar.FormatPAX
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		h.Uid, h.Gid = int(st.Uid), int(st.Gid)
	}
	return h, nil
}

// add writes one entry (dir, file or symlink). Sockets / devices / FIFOs are left out.
func (t *tarSource) add(full, arc string) error {
	fi, err := os.Lstat(full)
	if err != nil {
		return nil // gone or unreadable: skipped (as Python)
	}
	m := fi.Mode()
	if m&(fs.ModeSocket|fs.ModeDevice|fs.ModeCharDevice|fs.ModeNamedPipe) != 0 {
		return nil
	}
	var f *os.File
	if m.IsRegular() {
		if f, err = os.Open(full); err != nil {
			return nil // permission denied: skipped
		}
		defer f.Close()
	}
	h, err := header(full, arc, fi)
	if err != nil {
		return nil
	}
	if err := t.onEntry(h.Size); err != nil {
		return err
	}
	if err := t.tw.WriteHeader(h); err != nil {
		return err
	}
	if f != nil {
		// exactly the size in the header: a file that grows while it is read is cut there
		n, err := io.CopyN(t.tw, checkedReader{f, t.check}, h.Size)
		if err != nil && err != io.EOF {
			return err
		}
		if n < h.Size { // file shrank while reading: pad so the archive stays valid
			if _, err := io.CopyN(t.tw, zeroReader{}, h.Size-n); err != nil {
				return err
			}
		}
	}
	return nil
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

// addTree archives src (a file, a link or a folder) under the name arc.
func (t *tarSource) addTree(src, arc string) error {
	fi, err := os.Lstat(src)
	if err != nil {
		return nil
	}
	if !fi.IsDir() { // a file mounted on its own was chosen by the user: its name is not filtered
		return t.add(src, arc)
	}
	return t.walk(src, ".", arc)
}

func (t *tarSource) walk(root, rel, arc string) error {
	dir := filepath.Join(root, rel)
	if t.skipDir != "" && strings.TrimRight(dir, "/") == t.skipDir {
		return nil
	}
	cur := arc
	if rel != "." {
		cur = arc + "/" + rel
	}
	if err := t.add(dir, cur); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	var subdirs []string
	for _, en := range entries {
		name := en.Name()
		r := name
		if rel != "." {
			r = rel + "/" + name
		}
		full := filepath.Join(dir, name)
		isDir := en.IsDir()
		isLink := en.Type()&fs.ModeSymlink != 0
		if isLink { // a link to a folder is filtered like a folder (Python's os.walk lists it there)
			if st, err := os.Stat(full); err == nil && st.IsDir() {
				isDir = true
			}
		}
		if isDir {
			if isExcludedDir(name) || PathExcluded(r, t.excludes) {
				continue
			}
			if isLink {
				if err := t.add(full, arc+"/"+r); err != nil {
					return err
				}
				continue
			}
			if t.at[r] {
				if err := t.add(full, arc+"/"+r); err != nil {
					return err
				}
				continue
			}
			subdirs = append(subdirs, r)
			continue
		}
		if t.at[r] || isIgnoredFile(name) || PathExcluded(r, t.excludes) {
			continue
		}
		if err := t.add(full, arc+"/"+r); err != nil {
			return err
		}
	}
	for _, r := range subdirs {
		if err := t.walk(root, r, arc); err != nil {
			return err
		}
	}
	return nil
}

// ---- reading ----

// openArchive returns the plain tar stream of an archive file: decrypted (CBMENC1 or the openssl format
// of older backups) and decompressed (gzip / zstd), all streamed: no decrypted copy is written to disk.
// Decryption errors come back from Read as crypt.ErrWrongPassword / crypt.ErrDamaged.
func openArchive(p string, encrypted bool, password string, check func() error) (io.Reader, func(), error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, nil, err
	}
	var closers []func()
	closers = append(closers, func() { f.Close() })
	var src io.Reader = bufio.NewReaderSize(f, 1<<20)
	if encrypted {
		pr, pw := io.Pipe()
		cipherText := src // the goroutine must keep reading the file, not the pipe set below
		go func() {
			pw.CloseWithError(crypt.DecryptAny(pw, cipherText, password, check))
		}()
		closers = append(closers, func() { pr.Close() })
		src = bufio.NewReaderSize(pr, 1<<20)
	}
	cleanup := func() {
		for i := len(closers) - 1; i >= 0; i-- {
			closers[i]()
		}
	}
	name := strings.TrimSuffix(filepath.Base(p), ".enc")
	var out io.Reader
	switch {
	case strings.HasSuffix(name, ".zst"):
		zr, err := zstd.NewReader(src)
		if err != nil {
			cleanup()
			return nil, nil, err
		}
		closers = append(closers, zr.Close)
		out = zr
	default:
		gr, err := gzip.NewReader(src)
		if err != nil {
			cleanup()
			return nil, nil, decompressErr(err, encrypted)
		}
		closers = append(closers, func() { gr.Close() })
		out = gr
	}
	return checkedReader{out, check}, cleanup, nil
}

// decompressErr: with the legacy (unauthenticated) format a wrong password gives garbage, which the
// decompressor sees first. The crypt error (from the pipe) wins when there is one.
func decompressErr(err error, encrypted bool) error {
	if errors.Is(err, crypt.ErrWrongPassword) || errors.Is(err, crypt.ErrDamaged) {
		return err
	}
	if encrypted && (errors.Is(err, gzip.ErrHeader) || errors.Is(err, zstd.ErrMagicMismatch)) {
		return crypt.ErrWrongPassword
	}
	return err
}
