package cli_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/enclavestack/platform/internal/cli"
	"github.com/enclavestack/platform/internal/engine/fake"
	"github.com/enclavestack/platform/internal/testenv"
	"github.com/enclavestack/platform/pkg/api"
	"github.com/enclavestack/platform/pkg/client"
)

// Tables from the CLI (L2-019 CLI-83).
func TestTablesFromTheCLI(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.ok("db", "create", "orders", "--wait")
	if r := h.ok("db", "tables", "orders"); !strings.Contains(r.out, "has no tables yet") {
		t.Errorf("empty: %s", r.out)
	}
	var db api.Resource
	if err := json.Unmarshal([]byte(h.ok("get", "database", "orders", "-o", "json").out), &db); err != nil {
		t.Fatal(err)
	}
	h.env.Fake.SetTables(db.ID,
		fake.Table{Schema: "billing", Name: "invoices", Columns: []api.TableColumn{{Name: "id"}}, Rows: [][]string{{strings.Repeat("7", 90)}}},
		fake.Table{Schema: "public", Name: "users", Columns: []api.TableColumn{{Name: "id"}, {Name: "email"}, {Name: "password_hash"}},
			Rows: [][]string{{"1", "a@example.com", "hash-one"}, {"2", "b\n\x1b[31mred", ""}}})
	if r := h.ok("db", "tables", "orders"); !strings.Contains(r.out, "billing") || !strings.Contains(r.out, "about 2") {
		t.Errorf("tables: %s", r.out)
	}
	r := h.ok("db", "rows", "orders", "users")
	if strings.Contains(r.out, "hash-one") || !strings.Contains(r.out, "••••") || !strings.Contains(r.err, "--show COLUMN") {
		t.Errorf("rows: %s %s", r.out, r.err)
	}
	if strings.Contains(r.out, "\x1b[31m") || !strings.Contains(r.out, `b\n\x1b[31mred`) {
		t.Errorf("control characters reach the terminal: %q", r.out)
	}
	if r := h.ok("db", "rows", "orders", "users", "--show", "password_hash", "--where", "id=1"); !strings.Contains(r.out, "hash-one") || strings.Contains(r.out, "red") {
		t.Errorf("shown: %s", r.out)
	}
	if r := h.ok("db", "rows", "orders", "users", "--limit", "1", "--sort", "id", "--desc"); !strings.Contains(r.err, "--offset 1") || strings.Contains(r.out, "a@example.com") {
		t.Errorf("the next page: %s %s", r.out, r.err)
	}
	if r := h.ok("db", "rows", "orders", "billing.invoices"); !strings.Contains(r.out, strings.Repeat("7", 60)+"…") || strings.Contains(r.out, strings.Repeat("7", 61)) {
		t.Errorf("another schema: %s", r.out)
	}
	if r := h.ok("db", "rows", "orders", "users", "--contains", "email=zzz"); !strings.Contains(r.out, "No rows") {
		t.Errorf("nothing found: %s", r.out)
	}
	var page api.RowPage
	if err := json.Unmarshal([]byte(h.ok("db", "rows", "orders", "users", "--not-empty", "password_hash", "--show", "password_hash", "-o", "json").out), &page); err != nil || len(page.Rows) != 1 {
		t.Errorf("json: %+v %v", page, err)
	}
	if r := h.run("db", "rows", "orders", "users", "--where", "id"); r.code != cli.ExitUsage {
		t.Errorf("a filter without a value: %d %s", r.code, r.err)
	}
	if r := h.run("db", "rows", "orders", "users", "--sort", "password_hash"); r.code == 0 || !strings.Contains(r.err, "hidden") {
		t.Errorf("sorted by a hidden column: %d %s", r.code, r.err)
	}
}

// Only services are counted as running (L2-019 CLI-82).
func TestListingServices(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.ok("project", "create", "shop")
	h.ok("db", "create", "orders", "--project", "shop", "--wait") // with its password, a secret
	names := func(args ...string) string { return h.ok(append([]string{"ls", "--project", "shop"}, args...)...).out }
	if out := names("--running"); !strings.Contains(out, "orders") || strings.Contains(out, "orders-password") {
		t.Errorf("running: %s", out)
	}
	stopped := api.ProjectStopped
	c := client.New(h.env.URL, "")
	if _, err := c.SignIn(context.Background(), testenv.AdminEmail, testenv.AdminPassword); err != nil {
		t.Fatal(err)
	}
	if _, err := c.UpdateProject(context.Background(), "shop", api.UpdateProject{State: &stopped}); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(15 * time.Second); !strings.Contains(names("--services"), "stopped"); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("not stopped: %s", names("--services"))
		}
	}
	if out := names("--running"); strings.Contains(out, "orders") {
		t.Errorf("running in a stopped project: %s", out)
	}
	if out := names("--services"); !strings.Contains(out, "stopped") || strings.Contains(out, "orders-password") {
		t.Errorf("services: %s", out)
	}
	if out := names(); !strings.Contains(out, "orders-password") {
		t.Errorf("everything: %s", out)
	}
}

// The outside providers in use (L2-019 CLI-84).
func TestListingConnections(t *testing.T) {
	h := newHarness(t)
	h.login()
	if r := h.ok("connections"); !strings.Contains(r.out, "Nothing in the project default") {
		t.Errorf("none: %s", r.out)
	}
	h.ok("project", "create", "shop")
	h.ok("secret", "create", "hook", "--value", "https://hooks.slack.com/services/T/B/x", "--project", "shop")
	h.ok("channel", "create", "ops", "--slack", "hook", "--project", "shop")
	if r := h.ok("connections", "-A"); !strings.Contains(r.out, "Slack") || !strings.Contains(r.out, "channel/ops") || !strings.Contains(r.out, "shop") || strings.Contains(r.out, "services/T") {
		t.Errorf("all: %s", r.out)
	}
	if r := h.ok("connections", "--project", "shop", "-o", "json"); !strings.Contains(r.out, `"credentialsSecret": "hook"`) {
		t.Errorf("json: %s", r.out)
	}
}
