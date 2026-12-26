package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/enclavestack/platform/internal/backup"
	"github.com/enclavestack/platform/internal/machines"
	"github.com/enclavestack/platform/internal/server"
	"github.com/enclavestack/platform/pkg/api"
)

// PassphraseEnv is where the passphrase of a backup can come from; it is never a flag, which other people
// on the computer can see (L2-017 CPB-04).
const PassphraseEnv = "ENCLAVE_BACKUP_PASSPHRASE"

type restoreFrom struct {
	dataDir, file, passphraseFile string
	s3                            api.S3Destination
	prefix, key                   string
}

// serverRestoreCmd brings a control plane back from its backup, on a new machine (CPB-04).
func (a *app) serverRestoreCmd() *cobra.Command {
	var from restoreFrom
	cmd := &cobra.Command{
		Use: "restore (--file PATH | --s3-endpoint URL --s3-bucket NAME)", Short: "Bring a control plane back from its backup, on a new machine", Args: cobra.NoArgs,
		Long: "Bring a control plane back from its backup into an empty data directory, then start it with enclave server.\n\n" +
			"The passphrase comes from " + PassphraseEnv + ", --passphrase-file or a prompt. S3 keys come from\n" +
			"AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY.\n\n" +
			"Its apps are started again on this machine. Its databases, caches and volumes start empty: restore\n" +
			"each from its own backup. Never run the old machine and this one at the same time.",
		RunE: func(cmd *cobra.Command, _ []string) error { return a.restoreControlPlane(cmd.Context(), from) },
	}
	f := cmd.Flags()
	f.StringVar(&from.dataDir, "data-dir", server.DefaultDataDir(), "where to put the control plane; it must not hold one")
	f.StringVar(&from.file, "file", "", "a backup file on this computer")
	f.StringVar(&from.s3.Endpoint, "s3-endpoint", "", "or in S3: endpoint, e.g. https://s3.eu-central-1.amazonaws.com")
	f.StringVar(&from.s3.Bucket, "s3-bucket", "", "S3 bucket")
	f.StringVar(&from.s3.Region, "s3-region", "", "S3 region (default: the one in an Amazon endpoint)")
	f.StringVar(&from.prefix, "s3-prefix", api.BackupPrefixDefault, "the backup's object key prefix")
	f.StringVar(&from.key, "s3-key", "", "the object to restore (default: the newest backup of a control plane under the prefix)")
	f.StringVar(&from.passphraseFile, "passphrase-file", "", "read the passphrase from this file")
	return cmd
}

func (a *app) restoreControlPlane(ctx context.Context, from restoreFrom) error {
	inS3 := from.s3.Endpoint != "" || from.s3.Bucket != ""
	if (from.file == "") == !inS3 {
		return usagef("choose --file, or --s3-endpoint and --s3-bucket")
	}
	if inS3 && (from.s3.Endpoint == "" || from.s3.Bucket == "") {
		return usagef("S3 needs both --s3-endpoint and --s3-bucket")
	}
	if err := machines.EmptyDataDir(from.dataDir); err != nil {
		return err
	}
	src, what, err := a.openBackup(ctx, from, inS3)
	if err != nil {
		return err
	}
	defer src.Close()
	pass, err := a.passphrase(from.passphraseFile)
	if err != nil {
		return err
	}
	plain, err := backup.Decrypt(src, pass)
	if err != nil {
		return err
	}
	out, err := machines.RestoreControlPlane(ctx, plain, from.dataDir, time.Now())
	if err != nil {
		return fmt.Errorf("restore %s: %w", what, err)
	}
	fmt.Fprintf(a.io.Out, "Restored the control plane as it was %s (EnclaveStack %s) into %s.\n", out.TakenAt.Local().Format(time.DateTime), out.Version, from.dataDir)
	fmt.Fprintf(a.io.Out, "Next:\n  1. Make sure the old machine can't come back.\n  2. Start it here: enclave server --data-dir %s\n"+
		"  3. Databases, caches and volumes start empty. Restore each from its own backup: enclave backup runs NAME, then enclave backup restore NAME --run ID --replace\n", from.dataDir)
	return nil
}

func (a *app) openBackup(ctx context.Context, from restoreFrom, inS3 bool) (io.ReadCloser, string, error) {
	if !inS3 {
		f, err := os.Open(from.file)
		return f, from.file, err
	}
	id, secret := a.io.Getenv("AWS_ACCESS_KEY_ID"), a.io.Getenv("AWS_SECRET_ACCESS_KEY")
	if id == "" || secret == "" {
		return nil, "", errors.New("set AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY to keys that can read the bucket")
	}
	target := backup.Target{Endpoint: from.s3.Endpoint, Region: from.s3.EndpointRegion(), Bucket: from.s3.Bucket, AccessKey: id, SecretKey: secret}
	st, err := backup.S3Opener{}.Open(ctx, target)
	if err != nil {
		return nil, "", err
	}
	key := from.key
	if key == "" {
		folder := strings.Trim(from.prefix, "/") + "/" + api.ControlPlaneSource + "/"
		objects, err := st.List(ctx, folder)
		if err != nil {
			return nil, "", err
		}
		objects = slices.DeleteFunc(objects, func(o backup.Object) bool {
			return backup.RunIDOf(o.Key) == "" || !strings.HasSuffix(o.Key, backup.EncryptedExt)
		})
		if len(objects) == 0 {
			return nil, "", fmt.Errorf("there's no backup of a control plane in %s under %s", target.Describe(), folder)
		}
		key = slices.MaxFunc(objects, func(x, y backup.Object) int { return strings.Compare(x.Key, y.Key) }).Key // keys sort by time
	}
	fmt.Fprintf(a.io.Err, "Restoring %s from %s.\n", key, target.Describe())
	r, err := st.Get(ctx, key)
	return r, key, err
}

func (a *app) passphrase(file string) (string, error) {
	if file != "" {
		b, err := os.ReadFile(file)
		return string(b), err
	}
	if p := a.io.Getenv(PassphraseEnv); p != "" {
		return p, nil
	}
	return a.promptSecret("Passphrase of the backup: ")
}
