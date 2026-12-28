package backup

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func seal(t *testing.T, plain, pass string) []byte {
	t.Helper()
	var b bytes.Buffer
	w, err := Encrypt(&b, pass)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(w, plain); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestEncryptedBackupsOpenOnlyWithTheirPassphrase(t *testing.T) {
	const pass = "correct horse battery"
	plain := strings.Repeat("rows=1000 ", 20000) // more than one of age's chunks
	sealed := seal(t, plain, pass+"\n")          // a file's last line break isn't part of it
	if bytes.Contains(sealed, []byte("rows=1000")) || !bytes.HasPrefix(sealed, []byte("age-encryption.org/v1")) {
		t.Error("not an age file")
	}
	r, err := Decrypt(bytes.NewReader(sealed), pass)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(r); err != nil || string(got) != plain {
		t.Errorf("opened %d bytes, %v", len(got), err)
	}
	for _, wrong := range []string{"", "another passphrase"} {
		if _, err := Decrypt(bytes.NewReader(sealed), wrong); !errors.Is(err, ErrWrongPassphrase) {
			t.Errorf("%q: %v", wrong, err)
		}
	}
	if _, err := Decrypt(strings.NewReader("PGDMP plain dump"), pass); err == nil || errors.Is(err, ErrWrongPassphrase) {
		t.Errorf("a file that isn't encrypted: %v", err)
	}
	// Changed or cut short: reading fails instead of giving a part.
	changed := bytes.Clone(sealed)
	changed[len(changed)-20] ^= 1
	for name, b := range map[string][]byte{"changed": changed, "cut short": sealed[:len(sealed)-1000]} {
		if r, err := Decrypt(bytes.NewReader(b), pass); err == nil {
			if _, err := io.ReadAll(r); err == nil {
				t.Errorf("%s: read without an error", name)
			}
		}
	}
	if _, err := Encrypt(io.Discard, "elevenchars\n"); err == nil {
		t.Error("a passphrase of 11 characters was accepted")
	}
}

// Every extension a backup can have is recognised, or its old backups would stay forever.
func TestRetentionKnowsEveryExtension(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 25, 3, 0, 0, 0, time.UTC)
	for _, ext := range []string{"pgdump", "rdb", "sql", "archive.gz", "zip", "tar.gz"} {
		for _, end := range []string{"", EncryptedExt} {
			m, tg := NewMemoryOpener(), Target{Endpoint: "mem://", Bucket: "b"}
			s, _ := m.Open(ctx, tg)
			for i := range 3 {
				id := "run_" + strings.Repeat(string(rune('a'+i)), 16)
				key := Key("p", "src", now.Add(-time.Duration(i)*time.Hour), id, ext) + end
				if RunIDOf(key) != id {
					t.Errorf("%s isn't recognised", key)
				}
				m.Put(tg, key, []byte("x"))
			}
			if gone, err := Retain(ctx, s, "p", "src", 1, 0, now, nil); err != nil || len(gone) != 2 {
				t.Errorf("%s%s: removed %v, %v", ext, end, gone, err)
			}
		}
	}
}
