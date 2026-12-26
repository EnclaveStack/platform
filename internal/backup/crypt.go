package backup

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"filippo.io/age"

	"github.com/enclavestack/platform/pkg/api"
)

// Encrypted backups (L2-017 CPB-02, CPB-05, ADR-064): one age file per backup, opened with a passphrase.

// EncryptedExt ends the key of an encrypted backup.
const EncryptedExt = ".age"

// scryptWorkFactor makes each guess of a passphrase cost 128 MiB and a fraction of a second.
const scryptWorkFactor = 17

// ErrWrongPassphrase means a backup was made with another passphrase.
var ErrWrongPassphrase = errors.New("the passphrase doesn't open this backup: it was made with another one")

// CleanPassphrase is a passphrase without the line break a file or an editor adds.
func CleanPassphrase(p string) string { return strings.TrimRight(p, "\r\n") }

// Encrypt returns a writer that encrypts into w. Close it to finish the file; w stays open.
func Encrypt(w io.Writer, passphrase string) (io.WriteCloser, error) {
	p := CleanPassphrase(passphrase)
	if len([]rune(p)) < api.BackupPassphraseMin {
		return nil, fmt.Errorf("a passphrase needs %d characters or more", api.BackupPassphraseMin)
	}
	r, err := age.NewScryptRecipient(p)
	if err != nil {
		return nil, err
	}
	r.SetWorkFactor(scryptWorkFactor)
	return age.Encrypt(w, r)
}

// Decrypt returns a reader of what src holds. A wrong passphrase fails here, before anything is read.
func Decrypt(src io.Reader, passphrase string) (io.Reader, error) {
	id, err := age.NewScryptIdentity(CleanPassphrase(passphrase))
	if err != nil {
		return nil, ErrWrongPassphrase // an empty one
	}
	r, err := age.Decrypt(src, id)
	var no *age.NoIdentityMatchError
	switch {
	case errors.As(err, &no):
		return nil, ErrWrongPassphrase
	case err != nil:
		return nil, fmt.Errorf("the backup isn't a readable encrypted file: %w", err)
	}
	return r, nil
}
