package httpapi_test

import (
	"bytes"
	"context"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/enclavestack/platform/internal/copies"
	"github.com/enclavestack/platform/internal/testenv"
	"github.com/enclavestack/platform/pkg/api"
	"github.com/enclavestack/platform/pkg/client"
)

// Copies between two servers (L3-002 §19.7, L2-017 ENV-05, ENV-08).

type side struct {
	env *testenv.Env
	c   *client.Client
	t   *testing.T
}

func newSide(t *testing.T) side {
	env := testenv.Start(t)
	c, _ := env.Token(t, "")
	return side{env, c, t}
}

func (s side) make(kind api.Kind, name string, spec any) api.Resource {
	s.t.Helper()
	r, err := s.c.CreateResource(context.Background(), kind, name, spec)
	if err != nil {
		s.t.Fatal(err)
	}
	return testenv.WaitReady(s.t, s.c, r.ID)
}

func (s side) export(id string, rules api.CopyRules) []byte {
	s.t.Helper()
	body, err := s.c.Export(context.Background(), id, rules)
	if err != nil {
		s.t.Fatal(err)
	}
	defer body.Close()
	b, err := io.ReadAll(body)
	if err != nil {
		s.t.Fatal(err)
	}
	return b
}

func (s side) settled(id string) api.Resource {
	s.t.Helper()
	r, err := s.c.WaitReady(context.Background(), id, 10*time.Millisecond, nil)
	if err != nil {
		s.t.Fatal(err)
	}
	return r
}

func (s side) files() []string {
	all, _ := filepath.Glob(filepath.Join(s.env.DataDir, "copies", "*"))
	for i, f := range all {
		_, all[i], _ = strings.Cut(filepath.Base(f), ".")
	}
	return all
}

func (s side) hasEvent(id, typ string) bool {
	s.t.Helper()
	events, err := s.c.Events(context.Background(), id, 50)
	if err != nil {
		s.t.Fatal(err)
	}
	for _, e := range events {
		if e.Type == typ {
			return true
		}
	}
	return false
}

func TestDataIsCopiedBetweenServersCheckedAndUndone(t *testing.T) {
	from, to := newSide(t), newSide(t)
	ctx := context.Background()
	src := from.make(api.KindDatabase, "main", api.DatabaseSpec{Version: "16"})
	dst := to.make(api.KindDatabase, "main", api.DatabaseSpec{Version: "17"})
	from.env.Fake.SetData(src.ID, "users=3\norders=10")
	to.env.Fake.SetData(dst.ID, "users=1\nold=5")
	data := from.export(src.ID, api.CopyRules{})
	put := func(confirm string, b []byte) (api.Resource, error) {
		return to.c.Import(ctx, dst.ID, confirm, "prod", bytes.NewReader(b))
	}

	_, err := put("main", data)
	mustCode(t, err, api.CodeActionNotSupported, "copying into a running project")
	settle(t, to.c, api.DefaultProject, api.ProjectPaused)
	_, err = put("mian", data)
	mustCode(t, err, api.CodeValidationFailed, "another name")
	_, err = put("main", data[:len(data)-10])
	mustCode(t, err, api.CodeValidationFailed, "half a copy")
	_, err = to.c.UndoCopy(ctx, dst.ID)
	mustCode(t, err, api.CodeActionNotSupported, "undo without a copy")
	yes, no := true, false
	if _, err := to.c.UpdateProject(ctx, api.DefaultProject, api.UpdateProject{Live: &yes}); err != nil {
		t.Fatal(err)
	}
	_, err = put("main", data)
	mustCode(t, err, api.CodeProjectLive, "copying into the live project")
	if _, err := to.c.UpdateProject(ctx, api.DefaultProject, api.UpdateProject{Live: &no}); err != nil {
		t.Fatal(err)
	}
	if d := to.env.Fake.Data(dst.ID); d != "users=1\nold=5" || len(to.files()) != 0 {
		t.Fatalf("a refused copy changed something: %q %v", d, to.files())
	}

	if r, err := put("main", data); err != nil || r.Status.Phase != api.PhaseUpdating {
		t.Fatalf("%+v %v", r.Status, err)
	}
	r := to.settled(dst.ID)
	if d := to.env.Fake.Data(dst.ID); d != "users=3\norders=10" {
		t.Errorf("holds %q", d)
	}
	if r.Outputs[api.OutputCopiedFrom] != "prod" || r.Outputs[api.OutputCopiedAt] == nil || r.Outputs[api.OutputPreviousData] == nil || r.Outputs["pendingCopy"] != nil {
		t.Errorf("outputs %v", r.Outputs)
	}
	if f := to.files(); len(f) != 1 || f[0] != "before" {
		t.Errorf("files %v", f)
	}
	if !to.hasEvent(dst.ID, "copied") || !from.hasEvent(src.ID, "exported") {
		t.Error("the events don't say so")
	}
	if info, err := os.Stat(filepath.Join(to.env.DataDir, "copies", dst.ID+".before")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the file with the old data: %v %v", info, err)
	}
	// It is still known after the next reconcile.
	settle(t, to.c, api.DefaultProject, api.ProjectStopped)
	settle(t, to.c, api.DefaultProject, api.ProjectPaused)
	if r = to.settled(dst.ID); r.Outputs[api.OutputCopiedFrom] != "prod" {
		t.Errorf("forgotten: %v", r.Outputs)
	}

	if _, err := to.c.UndoCopy(ctx, dst.ID); err != nil {
		t.Fatal(err)
	}
	r = to.settled(dst.ID)
	if d := to.env.Fake.Data(dst.ID); d != "users=1\nold=5" || r.Outputs[api.OutputCopiedFrom] != nil || r.Outputs[api.OutputPreviousData] != nil || len(to.files()) != 0 {
		t.Errorf("after the undo: %q %v %v", d, r.Outputs, to.files())
	}
}

func TestACopyThatDoesNotMatchIsTakenBack(t *testing.T) {
	from, to := newSide(t), newSide(t)
	ctx := context.Background()
	src := from.make(api.KindDatabase, "main", api.DatabaseSpec{Version: "16"})
	dst := to.make(api.KindDatabase, "main", api.DatabaseSpec{Version: "16"})
	from.env.Fake.SetData(src.ID, "users=3")
	to.env.Fake.SetData(dst.ID, "users=1")
	settle(t, to.c, api.DefaultProject, api.ProjectPaused)

	// A copy whose data isn't what its end says: complete, and wrong.
	var wrong bytes.Buffer
	if err := copies.Write(&wrong, copies.Header{Kind: api.KindDatabase, Engine: "postgres", Version: "16"}, func(w io.Writer) ([]api.CopyPart, []string, error) {
		_, err := io.WriteString(w, "FAKEDUMP\nusers=2")
		return []api.CopyPart{{Name: "users", Count: 3, Hash: "users=3"}}, nil, err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := to.c.Import(ctx, dst.ID, "main", "prod", &wrong); err != nil {
		t.Fatal(err)
	}
	r := to.settled(dst.ID)
	why, _ := r.Outputs[api.OutputCopyFailed].(string)
	if to.env.Fake.Data(dst.ID) != "users=1" || !strings.Contains(why, "users has 2 instead of 3") || r.Outputs[api.OutputCopiedFrom] != nil || !to.hasEvent(dst.ID, "copy_failed") || len(to.files()) != 0 {
		t.Errorf("%q %v %v", to.env.Fake.Data(dst.ID), r.Outputs, to.files())
	}

	// When even the old data doesn't come back, the resource says so and keeps the file for a Retry.
	to.env.Fake.FailRestores(dst.ID, 2)
	data := from.export(src.ID, api.CopyRules{})
	if _, err := to.c.Import(ctx, dst.ID, "main", "prod", bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	if _, err := to.c.WaitReady(ctx, dst.ID, 10*time.Millisecond, nil); err == nil || !strings.Contains(err.Error(), "couldn't be brought back") {
		t.Fatalf("want a failure: %v", err)
	}
	if f := to.files(); len(f) != 1 || f[0] != "before" {
		t.Errorf("files %v", f)
	}
	if _, err := to.c.Action(ctx, dst.ID, api.ActionReconcile); err != nil {
		t.Fatal(err)
	}
	if to.settled(dst.ID); to.env.Fake.Data(dst.ID) != "users=1" {
		t.Errorf("after Retry: %q", to.env.Fake.Data(dst.ID))
	}
	// The next good copy works and clears the reason.
	if _, err := to.c.Import(ctx, dst.ID, "main", "prod", bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	if r = to.settled(dst.ID); to.env.Fake.Data(dst.ID) != "users=3" || r.Outputs[api.OutputCopyFailed] != nil {
		t.Errorf("%q %v", to.env.Fake.Data(dst.ID), r.Outputs)
	}
}

// A server stopped in the middle goes on with the copy, and forgets uploads that were cut off.
func TestACopySurvivesARestart(t *testing.T) {
	from, to := newSide(t), newSide(t)
	ctx := context.Background()
	src := from.make(api.KindDatabase, "main", api.DatabaseSpec{Version: "16"})
	dst := to.make(api.KindDatabase, "main", api.DatabaseSpec{Version: "16"})
	from.env.Fake.SetData(src.ID, "users=3")
	settle(t, to.c, api.DefaultProject, api.ProjectPaused)
	to.env.Fake.SetAvailable(false)
	if _, err := to.c.Import(ctx, dst.ID, "main", "prod", bytes.NewReader(from.export(src.ID, api.CopyRules{}))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(to.env.DataDir, "copies", dst.ID+".123.copy"), []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := to.env.Restart(t)
	c, _ := env.Token(t, "")
	to = side{env, c, t}
	if r := to.settled(dst.ID); r.Outputs[api.OutputCopiedFrom] != "prod" || env.Fake.Data(dst.ID) != "users=3" {
		t.Errorf("%v %q", r.Outputs, env.Fake.Data(dst.ID))
	}
	if f := to.files(); len(f) != 1 || f[0] != "before" {
		t.Errorf("files %v", f)
	}
}

func TestExportsAreMaskedAndRefusedProperly(t *testing.T) {
	from := newSide(t)
	ctx := context.Background()
	pg := from.make(api.KindDatabase, "main", api.DatabaseSpec{Version: "16"})
	my := from.make(api.KindDatabase, "shop", api.DatabaseSpec{Engine: api.EngineMySQL, Version: "8.4"})
	sec := from.make(api.KindSecret, "key", api.SecretSpec{Value: "v"})
	from.env.Fake.SetData(pg.ID, "users=3\naudit=99")
	b := from.export(pg.ID, api.CopyRules{LeaveOut: []string{"audit"}, Mask: map[string]string{"users.email": "email"}})
	cr, err := copies.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	var data bytes.Buffer
	if f, err := cr.Data(&data); err != nil || !strings.Contains(data.String(), "users=3 email\naudit=0") || len(f.Contents) != 2 {
		t.Errorf("%q %+v %v", data.String(), f, err)
	}
	fails := func(id string, rules api.CopyRules, code api.ErrorCode, what string) {
		t.Helper()
		_, err := from.c.Export(ctx, id, rules)
		mustCode(t, err, code, what)
	}
	fails(pg.ID, api.CopyRules{Mask: map[string]string{"nobody.email": "null"}}, api.CodeActionNotSupported, "a table that isn't there")
	fails(pg.ID, api.CopyRules{Mask: map[string]string{"email": "null"}}, api.CodeValidationFailed, "a column without a table")
	fails(pg.ID, api.CopyRules{Mask: map[string]string{"users.email": "rot13"}}, api.CodeValidationFailed, "an unknown mask")
	fails(my.ID, api.CopyRules{LeaveOut: []string{"audit"}}, api.CodeValidationFailed, "masking MySQL")
	fails(sec.ID, api.CopyRules{}, api.CodeActionNotSupported, "a secret")
	if !from.hasEvent(pg.ID, "export_failed") {
		t.Error("no event for the export that failed")
	}
	// Data is for editors.
	viewer, _ := from.env.Token(t, api.ScopeRead)
	_, err = viewer.Export(ctx, pg.ID, api.CopyRules{})
	mustCode(t, err, api.CodeForbidden, "a viewer's export")
	_, err = viewer.Import(ctx, pg.ID, "main", "x", bytes.NewReader(nil))
	mustCode(t, err, api.CodeForbidden, "a viewer's import")
	settle(t, from.c, api.DefaultProject, api.ProjectStopped)
	fails(pg.ID, api.CopyRules{}, api.CodeActionNotSupported, "a stopped database")
	req, _ := http.NewRequest(http.MethodPut, from.env.URL+"/api/v1/resources/"+pg.ID+"/import?confirm=main&from=x", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+from.c.Token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Errorf("another media type: %d", resp.StatusCode)
	}
}

func TestVolumesAndCachesAreCopiedToo(t *testing.T) {
	from, to := newSide(t), newSide(t)
	ctx := context.Background()
	sv, dv := from.make(api.KindVolume, "files", api.VolumeSpec{Type: api.VolumeFilesystem}), to.make(api.KindVolume, "files", api.VolumeSpec{Type: api.VolumeFilesystem})
	sc, dc := from.make(api.KindCache, "jobs", api.CacheSpec{}), to.make(api.KindCache, "jobs", api.CacheSpec{})
	from.env.Fake.WriteFile(sv.ID, "a/b.txt", "new")
	to.env.Fake.WriteFile(dv.ID, "stray.txt", "old")
	from.env.Fake.SetData(sc.ID, "db0=4")
	settle(t, to.c, api.DefaultProject, api.ProjectPaused)
	for _, p := range []struct{ src, dst api.Resource }{{sv, dv}, {sc, dc}} {
		if _, err := to.c.Import(ctx, p.dst.ID, p.dst.Name, "prod", bytes.NewReader(from.export(p.src.ID, api.CopyRules{}))); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{dv.ID, dc.ID} {
		if r := to.settled(id); r.Outputs[api.OutputCopiedFrom] != "prod" {
			t.Errorf("%s: %v", r.Name, r.Outputs)
		}
	}
	if !maps.Equal(to.env.Fake.Files(dv.ID), map[string]string{"a/b.txt": "new"}) || to.env.Fake.Data(dc.ID) != "db0=4" {
		t.Error("the volume or the cache isn't the source's")
	}
	// The files with old data go with their resources.
	if _, err := to.c.DeleteResource(ctx, dc.ID, nil); err != nil {
		t.Fatal(err)
	}
	if err := to.c.WaitGone(ctx, dc.ID, 10*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if f := to.files(); len(f) != 1 {
		t.Errorf("files %v", f)
	}
}

// Files that no resource needs are removed when the server starts; the ones that undo a copy stay.
func TestLeftoverCopyFilesAreSwept(t *testing.T) {
	s := newSide(t)
	db := s.make(api.KindDatabase, "main", api.DatabaseSpec{Version: "17"})
	dir := filepath.Join(s.env.DataDir, "copies")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{db.ID + ".before", db.ID + ".interrupted", "db_gone.before"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.env.Reconciler().SweepCopies(context.Background()); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 || left[0].Name() != db.ID+".before" {
		t.Errorf("left %v", left)
	}
}

// Data on another machine is copied through its agent.
func TestDataOnAnotherMachineIsCopied(t *testing.T) {
	s := newSide(t)
	ctx := context.Background()
	studio := s.env.AddAgent(t, s.c, "studio", nil)
	from := s.make(api.KindDatabase, "main", api.DatabaseSpec{Version: "17"})
	to := s.make(api.KindDatabase, "other", api.DatabaseSpec{Version: "17", Placed: api.Placed{Machine: "studio"}})
	s.env.Fake.SetData(from.ID, "users=3")
	studio.Driver.SetData(to.ID, "users=1\nold=2")
	settle(t, s.c, api.DefaultProject, api.ProjectPaused)
	if _, err := s.c.Import(ctx, to.ID, "other", "prod", bytes.NewReader(s.export(from.ID, api.CopyRules{}))); err != nil {
		t.Fatal(err)
	}
	if r := s.settled(to.ID); studio.Driver.Data(to.ID) != "users=3" || r.Outputs[api.OutputCopiedFrom] != "prod" {
		t.Fatalf("holds %q, %v", studio.Driver.Data(to.ID), r.Outputs)
	}
	if b := string(s.export(to.ID, api.CopyRules{Mask: map[string]string{"users.email": "hash"}})); !strings.Contains(b, "users=3") {
		t.Errorf("a masked copy from the other machine: %q", b)
	}
	if _, err := s.c.UndoCopy(ctx, to.ID); err != nil {
		t.Fatal(err)
	}
	if s.settled(to.ID); studio.Driver.Data(to.ID) != "users=1\nold=2" {
		t.Errorf("undone: %q", studio.Driver.Data(to.ID))
	}
}
