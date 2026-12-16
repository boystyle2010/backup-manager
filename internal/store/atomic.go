// Package store holds the small file helpers every other package uses to keep
// BACKUP_ROOT compatible with the Python server: private (0600) files written atomically.
package store

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// WritePrivate writes data to path through "<path>.tmp" + rename, mode 0600
// (same as _write_private in app/auth.py).
func WritePrivate(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	_ = os.Chmod(path, 0o600)
	return nil
}

// WriteJSON marshals v and writes it with WritePrivate.
func WriteJSON(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return WritePrivate(path, b)
}

// ReadJSON decodes the file at path into v. A missing or broken file is an error;
// callers treat it as "empty", like the Python code does.
func ReadJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}
