//go:build docker

package docker

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/enclavestack/platform/internal/domain"
	"github.com/enclavestack/platform/internal/engine"
	"github.com/enclavestack/platform/pkg/api"
)

// Copies of data on real engines (ADR-066, L2-017 ENV-05, ENV-06, ENV-08).

func contents(t *testing.T, d *Driver, in engine.EnsureInput) []api.CopyPart {
	t.Helper()
	p, err := d.Contents(context.Background(), in)
	if err != nil {
		t.Fatalf("contents of %s: %v", in.Resource.Name, err)
	}
	return p
}

func TestDataCopiesToAnotherServerAndComparesEqual(t *testing.T) {
	d := newDriver(t)
	ctx := context.Background()
	for _, c := range []struct {
		spec          api.DatabaseSpec
		fill          []string
		stray, change string
		parts         []string
	}{
		{spec: api.DatabaseSpec{Engine: api.EnginePostgres, Version: "16"}, parts: []string{"billing.Invoices", "public.empty", "public.events_1", "public.events_2", "public.users", "sequence public.users_id_seq"},
			fill: []string{`CREATE EXTENSION pg_trgm; CREATE SCHEMA billing;
CREATE TABLE users (id serial PRIMARY KEY, name text, at timestamptz DEFAULT now(), score float8, raw bytea, doc jsonb);
INSERT INTO users (name, score, raw, doc) SELECT 'user ' || g || ' ''"é', g / 3.0, decode('00ff', 'hex'), '{"a": 1}' FROM generate_series(1, 500) g;
INSERT INTO users (name) VALUES (NULL);
CREATE TABLE billing."Invoices" (id int, "user" int REFERENCES users);
INSERT INTO billing."Invoices" VALUES (1, 1);
CREATE TABLE empty (v text);
CREATE TABLE events (at int) PARTITION BY RANGE (at);
CREATE TABLE events_1 PARTITION OF events FOR VALUES FROM (0) TO (10);
CREATE TABLE events_2 PARTITION OF events FOR VALUES FROM (10) TO (20);
INSERT INTO events SELECT generate_series(0, 19);`},
			stray: "CREATE TABLE stray (v text); CREATE SCHEMA old; CREATE TABLE old.t (v text)", change: "UPDATE users SET name = 'other' WHERE id = 7"},
		{spec: api.DatabaseSpec{Engine: api.EngineMySQL, Version: "8.4"}, parts: []string{"nothing", "odd name", "users"},
			fill:  []string{"CREATE TABLE users (id INT PRIMARY KEY, name VARCHAR(40), at TIMESTAMP DEFAULT CURRENT_TIMESTAMP, raw BLOB, doc JSON, score DOUBLE); INSERT INTO users (id, name, raw, doc, score) VALUES (1, 'a|b', x'00ff', '{\"a\": 1}', 0.1), (2, NULL, NULL, NULL, 3); CREATE TABLE nothing (v INT); CREATE TABLE `odd name` (`a``b` INT); INSERT INTO `odd name` VALUES (4)"},
			stray: "CREATE TABLE stray (v INT)", change: "UPDATE users SET name = 'x' WHERE id = 2"},
		{spec: api.DatabaseSpec{Engine: api.EngineMongoDB, Version: "7.0"}, parts: []string{"orders", "users"},
			fill:  []string{"db.users.insertMany([{n: 1}, {n: 2, when: new Date()}]); db.orders.insertOne({a: {b: [1, 2]}}); db.users.createIndex({n: 1})"},
			stray: "db.stray.insertOne({v: 1})", change: "db.users.updateOne({n: 1}, {$set: {n: 9}})"},
		{spec: api.DatabaseSpec{Engine: api.EngineClickHouse, Version: "26.3"}, parts: []string{"events", "latest"},
			fill: []string{"CREATE TABLE events (id UInt32, v Nullable(String)) ENGINE = MergeTree ORDER BY id", "INSERT INTO events SELECT number, if(number % 2 = 0, NULL, toString(number)) FROM numbers(1000)",
				"CREATE TABLE latest (id UInt32, v UInt32) ENGINE = ReplacingMergeTree ORDER BY id", "INSERT INTO latest VALUES (1, 1)", "INSERT INTO latest VALUES (1, 2)"},
			stray: "CREATE TABLE stray (v String) ENGINE = MergeTree ORDER BY v", change: "INSERT INTO events VALUES (5000, 'new')"},
	} {
		t.Run(c.spec.Engine, func(t *testing.T) {
			mk := func(name string) engine.EnsureInput {
				r := resource(api.KindDatabase, "it-"+name+"-"+suffix())
				cleanup(t, d, r, engine.ObjectStore{})
				in := engine.EnsureInput{Resource: r, Spec: c.spec, Password: "Pw-" + suffix() + suffix()}
				ensure(t, d, in)
				return in
			}
			from, to := mk("from"), mk("to")
			if p := contents(t, d, from); len(p) != 0 {
				t.Errorf("a new database holds %v", p)
			}
			for _, q := range c.fill {
				engineSQL(t, d, from.Resource, c.spec, from.Password, q)
			}
			engineSQL(t, d, to.Resource, c.spec, to.Password, c.stray)
			want := contents(t, d, from)
			var names []string
			for _, p := range want {
				names = append(names, p.Name)
				if p.Hash == "" {
					t.Errorf("%s has no hash", p.Name)
				}
			}
			slices.Sort(names)
			if !slices.Equal(names, c.parts) {
				t.Errorf("parts %q, want %q", names, c.parts)
			}
			if again := contents(t, d, from); len(api.ChangedParts(want, again)) != 0 {
				t.Errorf("read twice, it differs: %v %v", want, again)
			}
			if len(api.CompareParts(want, contents(t, d, to), nil)) == 0 {
				t.Error("the target compares equal before the copy")
			}
			var dump bytes.Buffer
			if _, err := d.Dump(ctx, from, &dump); err != nil {
				t.Fatal(err)
			}
			if err := d.Empty(ctx, to); err != nil {
				t.Fatalf("empty: %v", err)
			}
			if err := d.Restore(ctx, to, &dump); err != nil {
				t.Fatalf("restore: %v", err)
			}
			if diff := api.CompareParts(want, contents(t, d, to), nil); len(diff) != 0 {
				t.Errorf("after the copy: %v", diff)
			}
			engineSQL(t, d, to.Resource, c.spec, to.Password, c.change)
			if diff := api.CompareParts(want, contents(t, d, to), nil); len(diff) != 1 {
				t.Errorf("one changed row shows as %v", diff)
			}
		})
	}
}

func TestAMaskedCopyNeverHoldsTheRealValues(t *testing.T) {
	d := newDriver(t)
	ctx := context.Background()
	spec := api.DatabaseSpec{Engine: api.EnginePostgres, Version: "16"}
	mk := func(name string) engine.EnsureInput {
		r := resource(api.KindDatabase, "it-"+name+"-"+suffix())
		cleanup(t, d, r, engine.ObjectStore{})
		in := engine.EnsureInput{Resource: r, Spec: spec, Password: "Pw-" + suffix()}
		ensure(t, d, in)
		return in
	}
	from, to := mk("real"), mk("masked")
	sql := func(in engine.EnsureInput, q string) string {
		t.Helper()
		return strings.TrimSpace(engineSQL(t, d, in.Resource, spec, in.Password, q))
	}
	sql(from, `CREATE TABLE users (id int PRIMARY KEY, email text UNIQUE, phone varchar(12), name text, bio text);
INSERT INTO users VALUES (1, 'asha@real.test', '9198765', 'Asha Realname', 'secret bio'), (2, 'ben@real.test', NULL, 'Ben Realname', NULL);
CREATE TABLE logins (user_id int REFERENCES users, email text); INSERT INTO logins VALUES (1, 'asha@real.test');
CREATE TABLE audit (at int, who text) PARTITION BY RANGE (at); CREATE TABLE audit_1 PARTITION OF audit FOR VALUES FROM (0) TO (100);
INSERT INTO audit VALUES (1, 'Asha Realname');
CREATE MATERIALIZED VIEW names AS SELECT name FROM users;
CREATE FUNCTION keep() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN NEW.name := OLD.name; RETURN NEW; END $$;
CREATE TRIGGER keep BEFORE UPDATE ON users FOR EACH ROW EXECUTE FUNCTION keep();`)
	before := contents(t, d, from)
	rules := api.CopyRules{LeaveOut: []string{"audit"}, Mask: map[string]string{"users.email": "email", "users.phone": "hash", "public.users.name": `text:A 'person' \ here`, "users.bio": "null", "logins.email": "email"}}
	var dump bytes.Buffer
	parts, err := d.DumpMasked(ctx, from, rules, &dump)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Empty(ctx, to); err != nil {
		t.Fatal(err)
	}
	if err := d.Restore(ctx, to, &dump); err != nil {
		t.Fatal(err)
	}
	if diff := api.CompareParts(parts, contents(t, d, to), nil); len(diff) != 0 {
		t.Errorf("not what was promised: %v", diff)
	}
	for q, want := range map[string]string{
		"SELECT count(*) FROM users WHERE email LIKE '%@example.invalid'":                                         "2",
		"SELECT count(*) FROM users u JOIN logins l ON l.email = u.email AND l.user_id = u.id":                    "1", // the same value masks the same way
		"SELECT string_agg(coalesce(length(phone)::text, 'none'), ',' ORDER BY id) FROM users":                    "12,none",
		"SELECT string_agg(DISTINCT name, ',') FROM users":                                                        `A 'person' \ here`,
		"SELECT string_agg(DISTINCT name, ',') FROM names":                                                        `A 'person' \ here`,
		"SELECT count(bio) FROM users":                                                                            "0",
		"SELECT count(*) FROM audit":                                                                              "0",
		"SELECT count(*) FROM pg_trigger WHERE tgname = 'keep' AND tgenabled = 'O'":                               "1",
		"SELECT count(*) FROM users WHERE email LIKE '%real.test' OR phone = '9198765' OR name LIKE '%Realname%'": "0",
	} {
		if got := sql(to, q); got != want {
			t.Errorf("%s = %q, want %q", q, got, want)
		}
	}
	// The real database is as it was, and the scratch one is gone.
	if diff := api.CompareParts(before, contents(t, d, from), nil); len(diff) != 0 {
		t.Errorf("the source changed: %v", diff)
	}
	if got := sql(from, "SELECT count(*) FROM pg_database WHERE datname = '"+scratchDB+"'"); got != "0" {
		t.Error("the scratch database is still there")
	}
	// A rule that doesn't fit writes nothing.
	for want, bad := range map[string]api.CopyRules{
		"no column users.mail":         {Mask: map[string]string{"users.mail": "null"}},
		"no table audits, no column u": {LeaveOut: []string{"audits"}, Mask: map[string]string{"u.v": "null"}},
		"masking failed":               {Mask: map[string]string{"users.id": "text:x"}},
	} {
		var out bytes.Buffer
		if _, err := d.DumpMasked(ctx, from, bad, &out); err == nil || !strings.Contains(err.Error(), want) || out.Len() != 0 {
			t.Errorf("%+v: %v, %d bytes", bad, err, out.Len())
		}
	}
}

func TestACacheAndAVolumeAreEmptiedAndCompared(t *testing.T) {
	d := newDriver(t)
	ctx := context.Background()
	mk := func(name string) engine.EnsureInput {
		r := resource(api.KindCache, "it-"+name+"-"+suffix())
		cleanup(t, d, r, engine.ObjectStore{})
		in := engine.EnsureInput{Resource: r, Spec: api.CacheSpec{Engine: "redis", Version: "7", MaxMemoryMiB: 64, Mode: api.CacheModeDurable}}
		ensure(t, d, in)
		return in
	}
	from, to := mk("from"), mk("to")
	for _, args := range [][]string{{"SET", "a", "1"}, {"SET", "b", "2"}, {"SET", "soon", "3", "EX", "500"}} {
		execOut(t, d, engine.ContainerName(from.Resource), append([]string{"redis-cli"}, args...)...)
	}
	execOut(t, d, engine.ContainerName(to.Resource), "redis-cli", "SET", "stray", "1")
	want := contents(t, d, from)
	if len(want) != 1 || want[0].Name != "db0" || want[0].Count != 2 {
		t.Errorf("contents %v", want)
	}
	var dump bytes.Buffer
	if _, err := d.Dump(ctx, from, &dump); err != nil {
		t.Fatal(err)
	}
	if err := d.Empty(ctx, to); err != nil {
		t.Fatal(err)
	}
	if err := d.Restore(ctx, to, &dump); err != nil {
		t.Fatal(err)
	}
	if diff := api.CompareParts(want, contents(t, d, to), nil); len(diff) != 0 {
		t.Errorf("after the copy: %v", diff)
	}
	if got := strings.TrimSpace(execOut(t, d, engine.ContainerName(to.Resource), "redis-cli", "EXISTS", "stray")); got != "0" {
		t.Error("the target kept a key of its own")
	}

	vol := newVolume(t, d)
	runInVolume(t, d, engine.FilesystemVolume(vol.ID), "mkdir -p /data/d && echo x > /data/d/f && echo y > /data/.hidden")
	volIn := engine.EnsureInput{Resource: vol, Spec: api.VolumeSpec{Type: api.VolumeFilesystem}}
	files := contents(t, d, volIn)
	var archive bytes.Buffer
	if err := d.SnapshotVolume(ctx, vol, &archive); err != nil {
		t.Fatal(err)
	}
	if err := d.Empty(ctx, volIn); err != nil {
		t.Fatal(err)
	}
	if p := contents(t, d, volIn); len(p) != 0 {
		t.Errorf("the volume still holds %v", p)
	}
	if err := d.RestoreVolume(ctx, vol, &archive); err != nil {
		t.Fatal(err)
	}
	if diff := api.CompareParts(files, contents(t, d, volIn), nil); len(files) != 3 || len(diff) != 0 {
		t.Errorf("files %v, after the copy: %v", files, diff)
	}
}

func runInVolume(t *testing.T, d *Driver, volume, script string) {
	t.Helper()
	run := engine.JobRun{RunID: domain.NewID("run"), ResourceID: "it-writer", Name: "it-writer", Image: "busybox:1.37", MemoryMiB: 32,
		Mounts: []engine.Mount{{Volume: volume, Path: "/data"}}, Command: []string{"sh", "-c", script}}
	if err := d.StartJob(context.Background(), run); err != nil {
		t.Fatal(err)
	}
	if res, err := d.WaitJob(context.Background(), run.RunID, 30*time.Second); err != nil || res.ExitCode != 0 {
		t.Fatalf("%s: %v %+v", script, err, res)
	}
}
