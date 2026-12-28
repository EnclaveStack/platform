package cli

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/enclavestack/platform/internal/copies"
	"github.com/enclavestack/platform/pkg/api"
	"github.com/enclavestack/platform/pkg/client"
)

// Dumps in the engine's own format, for a database that EnclaveStack doesn't run (CLI-75, CLI-76).

func (a *app) dbDumpCmd() *cobra.Command {
	var file string
	cmd := &cobra.Command{
		Use: "dump NAME", Short: "Write a database's data to a file its own tools can read (PostgreSQL: pg_restore)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error { return a.dumpDB(cmd.Context(), args[0], file) },
	}
	cmd.Flags().StringVarP(&file, "file", "f", "", "the file to write, or - for standard output")
	_ = cmd.MarkFlagRequired("file")
	return cmd
}

func (a *app) dumpDB(ctx context.Context, name, file string) (err error) {
	c, r, err := a.resolve(ctx, api.KindDatabase, name)
	if err != nil {
		return err
	}
	p, err := c.GetProject(ctx, r.Project)
	if err != nil {
		return err
	}
	off, err := a.databasesOn(ctx, c, p)
	if err != nil {
		return err
	}
	defer func() { err = cmp.Or(err, off()) }()
	out := a.io.Out
	if file != "-" {
		// Under another name until it is whole, and readable only by this user.
		f, err := os.CreateTemp(filepath.Dir(file), filepath.Base(file)+".*.partial")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name()) //nolint:errcheck // renamed when it is whole
		defer f.Close()
		out = f
	}
	body, err := c.Export(ctx, r.ID, api.CopyRules{})
	if err != nil {
		return err
	}
	defer body.Close()
	cr, err := copies.NewReader(body)
	if err != nil {
		return err
	}
	foot, err := cr.Data(out)
	if err != nil {
		return fmt.Errorf("%w. See why with: enclave events database %s", err, name)
	}
	if f, ok := out.(*os.File); ok && file != "-" {
		if err := errors.Join(f.Sync(), f.Close()); err != nil {
			return err
		}
		if err := os.Rename(f.Name(), file); err != nil {
			return err
		}
	}
	fmt.Fprintf(a.io.Err, "%s: %s written, %d parts\n", name, api.ByteSize(foot.Size), len(foot.Contents))
	return nil
}

// databasesOn pauses a stopped project, so its databases run while nothing else does. off stops it again.
func (a *app) databasesOn(ctx context.Context, c *client.Client, p api.Project) (off func() error, err error) {
	if p.State != api.ProjectStopped {
		return func() error { return nil }, nil
	}
	e, s := &envs{app: a}, &site{environment: &environment{Name: p.Name, Project: p.Name}, c: c}
	off = func() error { return e.setState(context.WithoutCancel(ctx), s, api.ProjectStopped) }
	if err := e.setState(ctx, s, api.ProjectPaused); err != nil {
		return nil, errors.Join(err, off())
	}
	return off, nil
}

func (a *app) dbLoadCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use: "load NAME FILE", Short: "Replace a database's data with a dump made by its own tools (PostgreSQL: pg_dump --format=custom)", Args: cobra.ExactArgs(2),
		Long: "Replaces a database's data with a dump from anywhere, such as Amazon RDS. The project must be stopped and not live.\n" +
			"If the dump can't be loaded without an error, the data that was there comes back.\n\n" +
			"  pg_dump --format=custom --no-owner --no-acl -f main.dump \"$DATABASE_URL\"\n  enclave db load main main.dump",
		RunE: func(cmd *cobra.Command, args []string) error { return a.loadDB(cmd.Context(), args[0], args[1], yes) },
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "don't ask")
	return cmd
}

func (a *app) loadDB(ctx context.Context, name, file string, yes bool) (err error) {
	c, r, err := a.resolve(ctx, api.KindDatabase, name)
	if err != nil {
		return err
	}
	spec, _, err := api.NormalizeSpec(r.Kind, r.Spec)
	if err != nil {
		return err
	}
	db, _ := spec.(api.DatabaseSpec)
	f, err := os.Open(file) //nolint:gosec // the file the user names
	if err != nil {
		return err
	}
	defer f.Close()
	in := bufio.NewReader(f)
	if start, _ := in.Peek(256); len(start) == 0 {
		return usagef("%s is empty", file)
	} else if db.Engine == api.EnginePostgres && bytes.HasPrefix(bytes.TrimSpace(start), []byte("--")) {
		return usagef("%s is a plain SQL dump. Make it with: pg_dump --format=custom --no-owner --no-acl", file)
	}
	if err := a.confirm(fmt.Sprintf("Replace all data of the database %s in the project %s with %s?", name, r.Project, filepath.Base(file)), yes); err != nil {
		return err
	}
	p, err := c.GetProject(ctx, r.Project)
	if err != nil {
		return err
	}
	if !p.Live { // a live one is refused, and needn't be touched for that
		off, oerr := a.databasesOn(ctx, c, p)
		if oerr != nil {
			return oerr
		}
		defer func() { err = cmp.Or(err, off()) }()
	}
	pr, pw := io.Pipe()
	go func() {
		h := copies.Header{Kind: api.KindDatabase, Engine: db.Engine, Version: db.Version}
		_ = pw.CloseWithError(copies.Write(pw, h, func(w io.Writer) ([]api.CopyPart, []string, error) {
			_, err := io.Copy(w, in)
			return nil, nil, err // what is in it isn't known, so the server can't compare it
		}))
	}()
	_, err = c.Import(ctx, r.ID, r.Name, filepath.Base(file), pr)
	_ = pr.CloseWithError(errors.New("the server stopped reading"))
	if err != nil {
		return err
	}
	done, err := c.WaitReady(ctx, r.ID, time.Second, nil)
	if err != nil {
		return err
	}
	if why, failed := done.Outputs[api.OutputCopyFailed].(string); failed {
		return errors.New(why)
	}
	fmt.Fprintf(a.io.Err, "%s: loaded %s\n", name, file)
	return nil
}
