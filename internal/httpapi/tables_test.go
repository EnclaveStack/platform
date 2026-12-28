package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/enclavestack/platform/internal/engine/fake"
	"github.com/enclavestack/platform/internal/testenv"
	"github.com/enclavestack/platform/pkg/api"
)

// A database's tables through the API (L2-019 TBL-*, L3-002 §21.2); how PostgreSQL reads them is in
// internal/engine/docker.
func TestTablesThroughTheAPI(t *testing.T) {
	env := testenv.Start(t)
	admin := env.Setup(t)
	c, tok := env.Token(t, api.ScopeWrite)
	reader, _ := env.Token(t, api.ScopeRead)
	ctx := context.Background()
	db, err := c.CreateResource(ctx, api.KindDatabase, "orders", api.DatabaseSpec{})
	if err != nil {
		t.Fatal(err)
	}
	db = testenv.WaitReady(t, c, db.ID)
	if l, err := c.Tables(ctx, db.ID); err != nil || l.Items == nil || len(l.Items) != 0 {
		t.Errorf("no tables: %+v %v", l, err)
	}
	env.Fake.SetTables(db.ID, fake.Table{Schema: "public", Name: "users",
		Columns: []api.TableColumn{{Name: "id", Type: "integer", PrimaryKey: true}, {Name: "email", Type: "text"}, {Name: "password_hash", Type: "text"}},
		Rows:    [][]string{{"1", "a@example.com", "hash-one"}, {"2", "b@example.com", ""}, {"3", "c@example.com", "hash-three"}}})
	if l, err := c.Tables(ctx, db.ID); err != nil || len(l.Items) != 1 || l.Items[0].Name != "users" || *l.Items[0].Rows != 3 {
		t.Errorf("tables: %+v %v", l, err)
	}

	page, err := c.Rows(ctx, db.ID, api.RowQuery{Table: "users", Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(page); strings.Contains(string(b), "hash-one") || !page.Columns[2].Hidden || !page.More || len(page.Rows) != 2 || page.Rows[1][2] != nil || *page.Rows[0][2] != "" {
		t.Errorf("a hidden column: %s", b)
	}
	if _, err := c.Rows(ctx, db.ID, api.RowQuery{Table: "users", Offset: 2}); err != nil {
		t.Error(err)
	}
	page, err = c.Rows(ctx, db.ID, api.RowQuery{Table: "users", Offset: 2, Show: []string{"password_hash"}, Filter: &api.RowFilter{Column: "email", Op: api.FilterContains, Value: "personal-text"}})
	if err != nil || len(page.Rows) != 0 {
		t.Errorf("a filter: %+v %v", page, err)
	}

	// Who read what: the first page, and every page with a hidden column. No filter text and no value.
	log, err := admin.Audit(ctx, 50, "")
	if err != nil {
		t.Fatal(err)
	}
	var reads []string
	for _, e := range log.Items {
		if e.Action == "table_read" {
			reads = append(reads, e.Target+" "+e.Detail)
		}
	}
	if got := strings.Join(reads, " | "); got != "default/orders public.users, with the hidden columns password_hash | default/orders public.users" {
		t.Errorf("audit: %s", got)
	}

	// Who may, and what can't be asked.
	if _, err := reader.Tables(ctx, db.ID); apiErr(err).Code != api.CodeForbidden {
		t.Errorf("a reader lists: %v", err)
	}
	if _, err := reader.Rows(ctx, db.ID, api.RowQuery{Table: "users"}); err == nil {
		t.Error("a reader reads rows")
	}
	cache, err := c.CreateResource(ctx, api.KindCache, "sessions", api.CacheSpec{})
	if err != nil {
		t.Fatal(err)
	}
	my, err := c.CreateResource(ctx, api.KindDatabase, "legacy", api.DatabaseSpec{Engine: api.EngineMySQL})
	if err != nil {
		t.Fatal(err)
	}
	for what, x := range map[string]struct {
		id   string
		q    api.RowQuery
		code api.ErrorCode
	}{
		"a cache":         {cache.ID, api.RowQuery{Table: "t"}, api.CodeActionNotSupported},
		"MySQL":           {my.ID, api.RowQuery{Table: "t"}, api.CodeActionNotSupported},
		"nothing":         {"db_missing", api.RowQuery{Table: "t"}, api.CodeNotFound},
		"no table named":  {db.ID, api.RowQuery{}, api.CodeValidationFailed},
		"too many rows":   {db.ID, api.RowQuery{Table: "users", Limit: 101}, api.CodeValidationFailed},
		"another table":   {db.ID, api.RowQuery{Table: "nope"}, api.CodeValidationFailed},
		"a hidden column": {db.ID, api.RowQuery{Table: "users", Sort: "password_hash"}, api.CodeValidationFailed},
	} {
		if _, err := c.Rows(ctx, x.id, x.q); apiErr(err).Code != x.code {
			t.Errorf("%s: %v, want %s", what, err, x.code)
		}
	}

	// Never kept by a browser or a proxy.
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, env.URL+"/api/v1/resources/"+db.ID+"/tables/rows", strings.NewReader(`{"table":"users"}`))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("%d, Cache-Control %q", resp.StatusCode, resp.Header.Get("Cache-Control"))
	}
}

func TestTablesOfAStoppedDatabase(t *testing.T) {
	env := testenv.Start(t)
	admin := env.Setup(t)
	ctx := context.Background()
	if _, err := admin.CreateProject(ctx, api.CreateProject{Name: "shop"}); err != nil {
		t.Fatal(err)
	}
	shop := admin.InProject("shop")
	db, err := shop.CreateResource(ctx, api.KindDatabase, "orders", api.DatabaseSpec{})
	if err != nil {
		t.Fatal(err)
	}
	testenv.WaitReady(t, shop, db.ID)
	stopped := api.ProjectStopped
	if _, err := admin.UpdateProject(ctx, "shop", api.UpdateProject{State: &stopped}); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		r, err := shop.GetResource(ctx, db.ID)
		if err != nil || time.Now().After(deadline) {
			t.Fatalf("not stopped: %+v %v", r.Status, err)
		}
		if r.Status.Phase == api.PhaseStopped {
			break
		}
	}
	if _, err := shop.Tables(ctx, db.ID); apiErr(err).Code != api.CodeActionNotSupported || !strings.Contains(err.Error(), "off with its project") {
		t.Errorf("a stopped database: %v", err)
	}
}
