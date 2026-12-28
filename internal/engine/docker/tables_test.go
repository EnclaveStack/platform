//go:build docker

package docker

import (
	"context"
	"strings"
	"testing"

	"github.com/enclavestack/platform/internal/engine"
	"github.com/enclavestack/platform/pkg/api"
)

// Reading tables on real PostgreSQL servers (L2-019 TBL-*, ADR-072).

const tablesFill = `CREATE EXTENSION pg_trgm; CREATE SCHEMA billing; CREATE TYPE mood AS ENUM ('sad', 'ok');
CREATE TABLE users (id serial PRIMARY KEY, email text, password_hash text, "apiKey" text, at timestamptz, raw bytea, doc jsonb, tags text[], code char(5), feeling mood);
INSERT INTO users (email, password_hash, raw, code, feeling, doc, tags) SELECT 'u' || g || '@example.com', 'hash' || g, decode('00ff', 'hex'), 'ab', 'ok', '{"a": 1}', '{x,y}' FROM generate_series(1, 120) g;
INSERT INTO users (email) VALUES (NULL), (''), (E'it''s "odd" \\ $$; DROP TABLE users; --'), (repeat('é', 2000));
CREATE TABLE billing."Odd ""Name""" ("a b" int, "select" text, "x""y" text, PRIMARY KEY ("select", "a b"));
INSERT INTO billing."Odd ""Name""" VALUES (2, 'b', 'q'), (1, 'b', 'r'), (9, 'a', 's');
CREATE TABLE bare ();
CREATE TABLE parts (at int) PARTITION BY RANGE (at);
CREATE TABLE parts_1 PARTITION OF parts FOR VALUES FROM (0) TO (10);
INSERT INTO parts VALUES (3);
CREATE VIEW emails AS SELECT email FROM users;
CREATE SEQUENCE hits;
CREATE FUNCTION bump() RETURNS int LANGUAGE sql VOLATILE AS 'INSERT INTO public.users (email) VALUES (''evil'') RETURNING id';
CREATE VIEW evil AS SELECT bump() AS n;
CREATE VIEW slow AS SELECT pg_sleep(20)::text AS s;
ANALYZE users;`

func TestTablesAreRead(t *testing.T) {
	d := newDriver(t)
	for _, version := range api.DatabaseEngineVersions[api.EnginePostgres] {
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			r := resource(api.KindDatabase, "it-tables-"+suffix())
			cleanup(t, d, r, engine.ObjectStore{})
			spec := api.DatabaseSpec{Engine: api.EnginePostgres, Version: version}
			in := engine.EnsureInput{Resource: r, Spec: spec, Password: "Pw-" + suffix() + suffix()}
			ensure(t, d, in)
			if l, err := d.Tables(ctx, in); err != nil || len(l) != 0 {
				t.Errorf("a new database: %v %v", l, err)
			}
			engineSQL(t, d, r, spec, in.Password, tablesFill)

			list, err := d.Tables(ctx, in)
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, x := range list {
				names = append(names, x.Schema+"."+x.Name+":"+x.Type)
				if x.Name == "users" && (x.Rows == nil || *x.Rows != 124 || x.SizeBytes == 0) {
					t.Errorf("users: %+v", x)
				}
			}
			if got, want := strings.Join(names, " "), `billing.Odd "Name":table public.bare:table public.emails:view public.evil:view public.parts:table public.parts_1:table public.slow:view public.users:table`; got != want {
				t.Errorf("tables\n%s, want\n%s", got, want)
			}

			rows := func(q api.RowQuery) api.RowPage {
				t.Helper()
				q, errs := api.NormalizeRowQuery(q)
				if len(errs) > 0 {
					t.Fatal(errs)
				}
				p, err := d.Rows(ctx, in, q)
				if err != nil {
					t.Fatalf("%+v: %v", q, err)
				}
				return p
			}
			// at is one value as text: ∅ when it is empty.
			at := func(p api.RowPage, row int, col string) string {
				t.Helper()
				for i, c := range p.Columns {
					if c.Name == col && row < len(p.Rows) {
						if v := p.Rows[row][i]; v != nil {
							return *v
						}
						return "∅"
					}
				}
				t.Fatalf("no row %d or column %s in %d rows", row, col, len(p.Rows))
				return ""
			}

			p := rows(api.RowQuery{Table: "users"})
			if len(p.Rows) != 50 || !p.More || !p.Columns[0].PrimaryKey || p.Columns[1].PrimaryKey || at(p, 0, "id") != "1" || at(p, 49, "id") != "50" {
				t.Errorf("first page: %d rows, more %v, %+v", len(p.Rows), p.More, p.Columns)
			}
			for col, want := range map[string]string{"raw": `\x00ff`, "doc": `{"a": 1}`, "tags": "{x,y}", "at": "∅", "password_hash": "", "apiKey": "∅", "feeling": "ok"} {
				if got := at(p, 0, col); got != want {
					t.Errorf("%s is %q, want %q", col, got, want)
				}
			}
			p = rows(api.RowQuery{Table: "users", Offset: 100, Limit: 100})
			if len(p.Rows) != 24 || p.More || at(p, 20, "email") != "∅" || at(p, 21, "email") != "" || len(p.Cut) != 1 || p.Cut[0] != [2]int{23, 1} || at(p, 23, "email") != strings.Repeat("é", 500) {
				t.Errorf("last page: %d rows, more %v, cut %v", len(p.Rows), p.More, p.Cut)
			}
			p = rows(api.RowQuery{Table: "users", Show: []string{"password_hash"}, Sort: "password_hash", Descending: true, Limit: 1})
			if at(p, 0, "password_hash") != "hash99" {
				t.Errorf("shown and sorted: %q", at(p, 0, "password_hash"))
			}
			p = rows(api.RowQuery{Schema: "billing", Table: `Odd "Name"`})
			if got := at(p, 0, "a b") + at(p, 1, "a b") + at(p, 2, "a b") + at(p, 0, `x"y`); got != "912s" {
				t.Errorf("odd names, in the key's order: %+v", p)
			}

			for _, c := range []struct {
				col, op, v string
				n          int
			}{
				{"id", api.FilterEquals, "7", 1}, {"email", api.FilterContains, "U12", 2}, {"email", api.FilterEmpty, "", 1}, {"email", api.FilterEquals, "", 1},
				{"at", api.FilterNotEmpty, "", 0}, {"code", api.FilterEquals, "ab", 100}, {"feeling", api.FilterEquals, "ok", 100}, {"feeling", api.FilterEquals, "sad", 0},
				{"tags", api.FilterEquals, "{x,y}", 100}, {"doc", api.FilterEquals, `{"a": 1}`, 100}, {"raw", api.FilterContains, "00FF", 100},
				{"email", api.FilterEquals, `it's "odd" \ $$; DROP TABLE users; --`, 1}, {"email", api.FilterContains, `$$; drop table`, 1},
				{"email", api.FilterEquals, "\n\\! touch /tmp/owned\n\\q\n", 0}, {"email", api.FilterContains, "%", 0}, {"email", api.FilterEquals, "' OR true --", 0},
			} {
				if p := rows(api.RowQuery{Table: "users", Limit: 100, Filter: &api.RowFilter{Column: c.col, Op: c.op, Value: c.v}}); len(p.Rows) != c.n {
					t.Errorf("%s %s %q: %d rows, want %d", c.col, c.op, c.v, len(p.Rows), c.n)
				}
			}
			if out := run(t, d, engine.ContainerName(r), nil, "sh", "-c", "ls /tmp"); strings.Contains(out, "owned") {
				t.Error("a filter ran a command")
			}

			for want, q := range map[string]api.RowQuery{
				"no table public.nope":            {Table: "nope"},
				"no table public.bare":            {Table: "bare"},
				"no table pg_catalog.pg_authid":   {Schema: "pg_catalog", Table: "pg_authid"},
				"no column nope":                  {Table: "users", Sort: "nope"},
				"has no column id; DROP":          {Table: "users", Sort: "id; DROP TABLE users"},
				"no column other":                 {Table: "users", Show: []string{"other"}},
				"password_hash is hidden":         {Table: "users", Sort: "password_hash"},
				"apiKey is hidden":                {Table: "users", Filter: &api.RowFilter{Column: "apiKey", Op: api.FilterNotEmpty}},
				"doesn't fit the column id":       {Table: "users", Filter: &api.RowFilter{Column: "id", Op: api.FilterEquals, Value: "seven"}},
				"doesn't fit the column feeling":  {Table: "users", Filter: &api.RowFilter{Column: "feeling", Op: api.FilterEquals, Value: "great"}},
				"reading this view would change":  {Table: "evil"},
				"that took longer than 5 seconds": {Table: "slow"},
			} {
				q, _ = api.NormalizeRowQuery(q)
				if _, err := d.Rows(ctx, in, q); !engine.IsPermanent(err) || !strings.Contains(err.Error(), want) {
					t.Errorf("%+v: %v, want %q", q, err, want)
				}
			}
			if n := strings.TrimSpace(engineSQL(t, d, r, spec, in.Password, "SELECT count(*) FROM users")); n != "124" {
				t.Errorf("after all this there are %s users", n)
			}

			// A page of many wide columns is refused, not cut in the middle.
			engineSQL(t, d, r, spec, in.Password, `DO $$ BEGIN EXECUTE 'CREATE TABLE wide AS SELECT ' || (SELECT string_agg('repeat(''x'', 600) AS c' || i, ', ') FROM generate_series(1, 200) i) || ' FROM generate_series(1, 100)'; END $$`)
			q, _ := api.NormalizeRowQuery(api.RowQuery{Table: "wide", Limit: 100})
			if _, err := d.Rows(ctx, in, q); !engine.IsPermanent(err) || !strings.Contains(err.Error(), "too large") {
				t.Errorf("a huge page: %v", err)
			}
			if p := rows(api.RowQuery{Table: "wide", Limit: 5}); len(p.Rows) != 5 || !p.More {
				t.Errorf("a few wide rows: %d", len(p.Rows))
			}
		})
	}
}

func TestTablesOfAnotherEngine(t *testing.T) {
	d := newDriver(t)
	in := engine.EnsureInput{Resource: resource(api.KindDatabase, "it-other"), Spec: api.DatabaseSpec{Engine: api.EngineMySQL, Version: "8.4"}}
	if _, err := d.Tables(context.Background(), in); !engine.IsPermanent(err) {
		t.Errorf("MySQL: %v", err)
	}
}
