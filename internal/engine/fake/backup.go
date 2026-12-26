package fake

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/enclavestack/platform/internal/copies"
	"github.com/enclavestack/platform/internal/domain"
	"github.com/enclavestack/platform/internal/engine"
	"github.com/enclavestack/platform/pkg/api"
)

// The fake keeps a database's or cache's "data" as bytes: Dump writes them, Restore replaces them, so
// tests can prove a restore brings back exactly what was backed up.

// SetData sets a resource's data.
func (d *Driver) SetData(resourceID, data string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.data == nil {
		d.data = map[string]string{}
	}
	d.data[resourceID] = data
}

// Data returns a resource's data.
func (d *Driver) Data(resourceID string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.data[resourceID]
}

// Dump implements engine.Driver.
func (d *Driver) Dump(ctx context.Context, in engine.EnsureInput, w io.Writer) (engine.DumpInfo, error) {
	if err := d.Ping(ctx); err != nil {
		return engine.DumpInfo{}, err
	}
	r := in.Resource
	d.mu.Lock()
	f := d.faults[r.Name]
	rt := d.runtimes[r.ID]
	running := rt != nil && rt.running // read under the lock: Ensure rewrites it
	data := d.data[r.ID]
	d.mu.Unlock()
	if f != nil && f.DumpFails {
		return engine.DumpInfo{}, errors.New("pg_dump: connection lost (injected fault)")
	}
	if !running {
		return engine.DumpInfo{}, fmt.Errorf("%s isn't running", r.Name)
	}
	info := engine.DumpInfo{Ext: engine.DumpExt(in.Spec), Engine: "redis (fake)"}
	if s, ok := in.Spec.(api.DatabaseSpec); ok {
		info.Engine = s.Engine + " (fake)"
	}
	if _, err := io.WriteString(w, "FAKEDUMP\n"+data); err != nil {
		return engine.DumpInfo{}, err
	}
	return info, nil
}

// Restore implements engine.Driver.
func (d *Driver) Restore(ctx context.Context, in engine.EnsureInput, src io.Reader) error {
	if _, err := d.Ensure(ctx, in, noReport{}); err != nil {
		return err
	}
	b, err := io.ReadAll(src)
	if err != nil {
		return err
	}
	const header = "FAKEDUMP\n"
	if len(b) < len(header) || string(b[:len(header)]) != header {
		return engine.Permanent(errors.New("pg_restore: input file does not appear to be a valid archive (fake)"))
	}
	d.mu.Lock()
	fail := d.failRestores[in.Resource.ID] > 0
	if fail {
		d.failRestores[in.Resource.ID]--
	}
	d.mu.Unlock()
	if fail {
		return engine.Permanent(errors.New("the engine refused the dump"))
	}
	d.SetData(in.Resource.ID, string(b[len(header):]))
	return nil
}

// Contents implements engine.Driver: one part for each line of the data, "table=rows", with the line as its hash.
func (d *Driver) Contents(ctx context.Context, in engine.EnsureInput) ([]api.CopyPart, error) {
	if err := d.Ping(ctx); err != nil {
		return nil, err
	}
	if in.Resource.Kind == api.KindVolume {
		pr, pw := io.Pipe()
		go func() { _ = pw.CloseWithError(d.SnapshotVolume(ctx, in.Resource, pw)) }()
		parts, err := copies.TarParts(pr)
		_ = pr.CloseWithError(err)
		return parts, err
	}
	return partsOf(d.Data(in.Resource.ID)), nil
}

func partsOf(data string) []api.CopyPart {
	out := []api.CopyPart{}
	for _, line := range strings.Split(data, "\n") {
		if name, n, ok := strings.Cut(line, "="); ok {
			var count int64
			_, _ = fmt.Sscan(n, &count)
			out = append(out, api.CopyPart{Name: name, Count: count, Hash: line})
		}
	}
	return out
}

// FailRestores makes the next n restores of a resource fail after they emptied it.
func (d *Driver) FailRestores(resourceID string, n int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.failRestores == nil {
		d.failRestores = map[string]int{}
	}
	d.failRestores[resourceID] = n
}

// DumpMasked implements engine.Driver: tables left out keep no rows, masked ones say so.
func (d *Driver) DumpMasked(ctx context.Context, in engine.EnsureInput, rules api.CopyRules, w io.Writer) ([]api.CopyPart, error) {
	if err := d.Ping(ctx); err != nil {
		return nil, err
	}
	lines := strings.Split(d.Data(in.Resource.ID), "\n")
	find := func(table string) (int, error) {
		for i, l := range lines {
			if name, _, _ := strings.Cut(l, "="); name == table {
				return i, nil
			}
		}
		return 0, engine.Permanent(fmt.Errorf("there's no table %s", table))
	}
	for _, t := range rules.LeaveOut {
		i, err := find(t)
		if err != nil {
			return nil, err
		}
		lines[i] = t + "=0"
	}
	for c, m := range rules.Mask {
		t := c[:strings.LastIndex(c, ".")]
		i, err := find(t)
		if err != nil {
			return nil, err
		}
		lines[i] += " " + m
	}
	data := strings.Join(lines, "\n")
	_, err := io.WriteString(w, "FAKEDUMP\n"+data)
	return partsOf(data), err
}

// Empty implements engine.Driver.
func (d *Driver) Empty(ctx context.Context, in engine.EnsureInput) error {
	if err := d.Ping(ctx); err != nil {
		return err
	}
	if in.Resource.Kind == api.KindVolume {
		d.mu.Lock()
		defer d.mu.Unlock()
		if files := d.volumeFiles(engine.FilesystemVolume(in.Resource.ID)); files != nil {
			clear(files)
		}
		return nil
	}
	d.SetData(in.Resource.ID, "")
	return nil
}

type noReport struct{}

func (noReport) Step(string, api.StepState) {}

// The data a move copies (ADR-047): the same bytes, framed so a stray stream is refused.
const dataHeader = "FAKEDATA\n"

// StopResource implements engine.Driver: the runtime stays, not running, with its data.
func (d *Driver) StopResource(ctx context.Context, r *domain.Resource) error {
	if err := d.Ping(ctx); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if rt := d.runtimes[r.ID]; rt != nil {
		rt.running = false
	}
	return nil
}

// ExportData implements engine.Driver.
func (d *Driver) ExportData(ctx context.Context, r *domain.Resource, w io.Writer) error {
	if err := d.Ping(ctx); err != nil {
		return err
	}
	_, err := io.WriteString(w, dataHeader+d.Data(r.ID))
	return err
}

// ImportData implements engine.Driver.
func (d *Driver) ImportData(ctx context.Context, r *domain.Resource, src io.Reader) error {
	if err := d.Ping(ctx); err != nil {
		return err
	}
	b, err := io.ReadAll(src)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(string(b), dataHeader) {
		return engine.Permanent(errors.New("the copied data isn't a volume (fake)"))
	}
	d.SetData(r.ID, strings.TrimPrefix(string(b), dataHeader))
	return nil
}
