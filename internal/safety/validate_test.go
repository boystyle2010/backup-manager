package safety

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCanonicalJSONMatchesPython(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not installed")
	}
	src := `{"app_name":"hà nội","b":[1,2.5,true,null,"a\"b\\c\n\u0001\u007f😀/<>&"],"mounts_map":[{"arcname":"mount_0","source":"/DATA/Thư mục"}],"z":{"y":1,"x":"é"}}`
	var v any
	d := json.NewDecoder(strings.NewReader(src))
	d.UseNumber()
	if err := d.Decode(&v); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(py, "-c", "import json,sys; sys.stdout.write(json.dumps(json.loads(sys.argv[1]), sort_keys=True, separators=(',', ':')))", src).Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := CanonicalJSON(v); !bytes.Equal(got, out) {
		t.Fatalf("\n go: %s\n py: %s", got, out)
	}
}

func TestSignerAndRecoveryKey(t *testing.T) {
	dir := t.TempDir()
	s, err := NewSigner(filepath.Join(dir, ".manifest_keys"))
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]any{"app_name": "a", "version_id": "v", "archive_file": "appdata.tar.gz", "encrypted": false,
		"sha256": "x", "spec_sha256": "y", "mounts_map": []any{}}
	m["sig"] = s.Sign(m)
	if !s.Verify(m) {
		t.Fatal("own signature rejected")
	}
	m["encrypted"] = true
	if s.Verify(m) {
		t.Fatal("changed manifest accepted")
	}
	key, err := EncryptRecoveryKey(map[string]any{"manifest_keys": s.Keys()}, "pass phrase")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecryptRecoveryKey(key, "nope nope"); err == nil || err.Error() != "wrong passphrase" {
		t.Fatalf("wrong passphrase: %v", err)
	}
	data, err := DecryptRecoveryKey(key, "pass phrase")
	if err != nil || len(data["manifest_keys"].([]any)) != 1 {
		t.Fatalf("%v %v", data, err)
	}
}

func TestDamagedKeysAreNotRotated(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, ".manifest_keys")
	orig := []byte(`{"no":"keys"}`)
	if err := os.WriteFile(p, orig, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := NewSigner(p)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Damaged() {
		t.Fatal("want damaged")
	}
	if s.Sign(map[string]any{"app_name": "a"}) != "" || s.Verify(map[string]any{"sig": "00"}) {
		t.Fatal("damaged signer still signed")
	}
	b, err := os.ReadFile(p)
	if err != nil || string(b) != string(orig) {
		t.Fatalf("key file overwritten: %s", b)
	}
	if err := s.AddKeys([]any{"abcd"}); !errors.Is(err, ErrKeysDamaged) {
		t.Fatal(err)
	}
	good := strings.Repeat("ab", 32)
	if err := s.AddKeys([]any{good}); err != nil {
		t.Fatal(err)
	}
	if s.Damaged() || len(s.Keys()) != 1 || s.Keys()[0] != good {
		t.Fatalf("import did not repair: damaged=%v keys=%v", s.Damaged(), s.Keys())
	}
}

func TestAppSettings(t *testing.T) {
	a, auto, err := SanitizeAppSettings(map[string]any{"excludes": []any{" /cache/ ", "", "*.log"}, "retention_count": 3.0, "auto": false})
	if err != nil || !auto == false || len(a.Excludes) != 2 || a.Excludes[0] != "cache" || a.RetentionCount != 3 {
		t.Fatalf("%+v %v %v", a, auto, err)
	}
	for _, bad := range []map[string]any{
		{"excludes": []any{"../x"}}, {"excludes": []any{"a/../b"}}, {"pre_cmd": 5.0}, {"retention_count": 101.0}, {"auto": "yes"},
	} {
		if _, _, err := SanitizeAppSettings(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}
