package docker

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/mount"

	"github.com/enclavestack/platform/internal/copies"
	"github.com/enclavestack/platform/internal/domain"
	"github.com/enclavestack/platform/internal/engine"
	"github.com/enclavestack/platform/pkg/api"
)

// Copies of data between environments (ADR-066): what a database holds, table by table, and dumps with
// tables left out and columns masked. Statements go in through standard input and passwords through the exec
// environment, so neither is in an argument list.

// scratchDB is where a masked copy is made, next to the real database.
const scratchDB = "enclave_copy"

// pgSession makes a value's text the same on every server, and keeps triggers and foreign keys out of it.
const pgSession = `SET client_min_messages = warning; SET timezone = 'UTC'; SET datestyle = 'ISO, YMD'; SET intervalstyle = 'postgres';
SET bytea_output = 'hex'; SET extra_float_digits = 1; SET search_path = pg_catalog;
`

// pgContents reads each table and sequence. A table's hash is the sum of its rows' hashes, so the rows' order
// doesn't matter. Tables that belong to an extension aren't in a dump, so they aren't here either.
const pgContents = pgSession + `
SELECT format('SELECT json_build_object(''name'', %L, ''count'', count(*), ''hash'', coalesce(sum((''x'' || substr(md5((es_row.*)::text), 1, 16))::bit(64)::bigint::numeric), 0)::text) FROM ONLY %I.%I es_row',
  n.nspname || '.' || c.relname, n.nspname, c.relname)
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE c.relkind = 'r' AND c.relpersistence <> 't' AND n.nspname !~ '^pg_' AND n.nspname <> 'information_schema'
  AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.deptype = 'e')
ORDER BY 1 \gexec
SELECT format('SELECT json_build_object(''name'', %L, ''count'', last_value, ''hash'', is_called::text) FROM %I.%I',
  'sequence ' || n.nspname || '.' || c.relname, n.nspname, c.relname)
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE c.relkind = 'S' AND c.relpersistence <> 't' AND n.nspname !~ '^pg_' AND n.nspname <> 'information_schema'
  AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.deptype = 'e')
ORDER BY 1 \gexec
`

// pgEmpty drops everything in the database and keeps the database, with the settings it has.
const pgEmpty = `SET client_min_messages = warning;
SELECT count(pg_terminate_backend(pid)) FROM pg_stat_activity WHERE datname = current_database() AND pid <> pg_backend_pid();
SET lock_timeout = '60s';
SELECT format('DROP SCHEMA %I CASCADE', nspname) FROM pg_namespace WHERE nspname !~ '^pg_' AND nspname <> 'information_schema' \gexec
SELECT count(lo_unlink(oid)) FROM pg_largeobject_metadata;
CREATE SCHEMA public AUTHORIZATION pg_database_owner;
GRANT USAGE ON SCHEMA public TO PUBLIC;
`

// The other engines first write one query for each table and then run them. A ~ stands for a backquote, which a
// Go raw string can't hold.
const (
	mysqlContents = `SET SESSION group_concat_max_len = 4194304;
SELECT 'SET time_zone = ''+00:00'';';
SELECT CONCAT('SELECT JSON_OBJECT(''name'', ', QUOTE(t.TABLE_NAME), ', ''count'', COUNT(*), ''hash'', CAST(COALESCE(SUM(CAST(CONV(LEFT(MD5(CONCAT_WS(''|'', ',
  (SELECT GROUP_CONCAT(CONCAT('COALESCE(HEX(CAST(~', REPLACE(c.COLUMN_NAME, '~', '~~'), '~ AS BINARY)), ''N'')') ORDER BY c.ORDINAL_POSITION SEPARATOR ', ')
     FROM information_schema.COLUMNS c WHERE c.TABLE_SCHEMA = t.TABLE_SCHEMA AND c.TABLE_NAME = t.TABLE_NAME),
  ')), 15), 16, 10) AS UNSIGNED)), 0) AS CHAR)) FROM ~', REPLACE(t.TABLE_NAME, '~', '~~'), '~;')
FROM information_schema.TABLES t WHERE t.TABLE_SCHEMA = DATABASE() AND t.TABLE_TYPE = 'BASE TABLE' ORDER BY t.TABLE_NAME;
`
	mongoContents = `const d = db.getSiblingDB(process.env.ES_DB); const h = d.runCommand({ dbHash: 1 }).collections;
d.getCollectionInfos({ type: 'collection' }).map((c) => c.name).filter((n) => !n.startsWith('system.')).sort()
  .forEach((n) => print(JSON.stringify({ name: n, count: Number(d.getCollection(n).countDocuments({})), hash: h[n] || '' })));`
	mongoEmpty = `const r = db.getSiblingDB(process.env.ES_DB).dropDatabase(); if (!r.ok) { throw new Error('dropDatabase failed'); }`
	// FINAL merges the rows that a merging table would merge at some time of its own choosing.
	clickhouseContents = `SELECT concat('SELECT toJSONString(map(''name'', ''', replaceAll(name, '''', ''''''), ''', ''count'', toString(count()), ''hash'', toString(sum(cityHash64(*))))) FROM ~',
  name, '~', if(match(engine, 'Replacing|Summing|Aggregating|Collapsing'), ' FINAL', ''), ' FORMAT TSVRaw;')
FROM system.tables WHERE database = currentDatabase() AND NOT is_temporary AND engine NOT LIKE '%View' AND name NOT LIKE '.inner%' ORDER BY name FORMAT TSVRaw`
)

func backquoted(s string) string { return strings.ReplaceAll(s, "~", "`") }

// psql runs a script in one of the server's databases and returns its output.
func (d *Driver) psql(ctx context.Context, in engine.EnsureInput, db, script string) ([]byte, error) {
	var out bytes.Buffer
	ident := domain.DatabaseIdentifier(in.Resource.Name)
	code, stderr, err := d.execStream(ctx, engine.ContainerName(in.Resource), []string{"psql", "-X", "-q", "-A", "-t", "-v", "ON_ERROR_STOP=1", "-U", ident, "-d", db},
		[]string{"PGPASSWORD=" + in.Password}, strings.NewReader(script), &out)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, fmt.Errorf("psql exited with code %d: %s", code, stderr)
	}
	return out.Bytes(), nil
}

// Contents implements engine.Driver.
func (d *Driver) Contents(ctx context.Context, in engine.EnsureInput) ([]api.CopyPart, error) {
	name, ident := engine.ContainerName(in.Resource), domain.DatabaseIdentifier(in.Resource.Name)
	if in.Resource.Kind == api.KindVolume {
		pr, pw := io.Pipe()
		go func() { _ = pw.CloseWithError(d.SnapshotVolume(ctx, in.Resource, pw)) }()
		parts, err := copies.TarParts(pr)
		_ = pr.CloseWithError(err)
		return parts, err
	}
	if in.Resource.Kind == api.KindCache {
		res, err := d.exec(ctx, name, []string{"redis-cli", "INFO", "keyspace"}, nil)
		if err != nil {
			return nil, err
		}
		if res.ExitCode != 0 {
			return nil, fmt.Errorf("reading the cache's keys failed: %s", res.Output)
		}
		return keyspaceParts(res.Output), nil
	}
	s, ok := in.Spec.(api.DatabaseSpec)
	if !ok {
		return nil, engine.Permanent(fmt.Errorf("a %s can't be copied", in.Resource.Kind))
	}
	env := []string{"ES_USER=" + ident, "ES_PW=" + in.Password, "ES_DB=" + ident}
	var cmd []string
	var script string
	switch s.Engine {
	case api.EnginePostgres:
		out, err := d.psql(ctx, in, ident, pgContents)
		if err != nil {
			return nil, fmt.Errorf("reading the tables failed: %w", err)
		}
		return parseParts(out)
	case api.EngineMySQL:
		const run = `mysql -h 127.0.0.1 -u"$ES_USER" -N -B -r "$ES_DB"`
		cmd, script = []string{"sh", "-c", `export MYSQL_PWD="$ES_PW"; q=$(` + run + `) && printf '%s\n' "$q" | ` + run}, backquoted(mysqlContents)
	case api.EngineMongoDB:
		cmd = []string{"mongosh", "--quiet", "--host", "127.0.0.1", "--eval", mongoAuth + mongoContents}
	case api.EngineClickHouse:
		const run = `clickhouse-client --host 127.0.0.1 --database "$ES_DB"`
		cmd, script = []string{"sh", "-c", `q=$(` + run + `) && if [ -n "$q" ]; then printf '%s\n' "$q" | ` + run + ` --multiquery; fi`}, backquoted(clickhouseContents)
	}
	var out bytes.Buffer
	var src io.Reader
	if script != "" {
		src = strings.NewReader(script)
	}
	code, stderr, err := d.execStream(ctx, name, cmd, env, src, &out)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, fmt.Errorf("reading the %s database's contents exited with code %d: %s", s.Engine, code, stderr)
	}
	return parseParts(out.Bytes())
}

// keyspaceParts reads INFO keyspace: db0:keys=5,expires=2,avg_ttl=0. Keys that expire may be gone on either
// side by the time the other is read, so only the others count.
func keyspaceParts(info string) []api.CopyPart {
	out := []api.CopyPart{}
	for _, line := range strings.Split(info, "\n") {
		db, stats, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok || !strings.HasPrefix(db, "db") {
			continue
		}
		var keys, expires int64
		for _, kv := range strings.Split(stats, ",") {
			k, v, _ := strings.Cut(kv, "=")
			n, _ := strconv.ParseInt(v, 10, 64)
			switch k {
			case "keys":
				keys = n
			case "expires":
				expires = n
			}
		}
		if keys > expires {
			out = append(out, api.CopyPart{Name: db, Count: keys - expires})
		}
	}
	return out
}

// parseParts reads one JSON object from each line.
func parseParts(b []byte) ([]api.CopyPart, error) {
	out := []api.CopyPart{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var p struct {
			Name  string      `json:"name"`
			Count json.Number `json:"count"` // ClickHouse writes it as a string
			Hash  string      `json:"hash"`
		}
		if err := json.Unmarshal(line, &p); err != nil {
			return nil, fmt.Errorf("unexpected answer from the database: %.200s", line)
		}
		n, err := p.Count.Int64()
		if err != nil {
			return nil, fmt.Errorf("unexpected count from the database: %.200s", line)
		}
		out = append(out, api.CopyPart{Name: p.Name, Count: n, Hash: p.Hash})
	}
	return out, sc.Err()
}

// Empty implements engine.Driver.
func (d *Driver) Empty(ctx context.Context, in engine.EnsureInput) error {
	if in.Resource.Kind == api.KindVolume {
		return d.emptyVolume(ctx, in.Resource)
	}
	s, _ := in.Spec.(api.DatabaseSpec)
	ident := domain.DatabaseIdentifier(in.Resource.Name)
	switch s.Engine {
	case api.EnginePostgres:
		_, err := d.psql(ctx, in, ident, pgEmpty)
		return err
	case api.EngineMongoDB:
		code, stderr, err := d.execStream(ctx, engine.ContainerName(in.Resource), []string{"mongosh", "--quiet", "--host", "127.0.0.1", "--eval", mongoAuth + mongoEmpty},
			[]string{"ES_DB=" + ident}, nil, io.Discard)
		if err == nil && code != 0 {
			err = fmt.Errorf("emptying the database exited with code %d: %s", code, stderr)
		}
		return err
	}
	return nil // MySQL's, ClickHouse's and a cache's restore start from nothing
}

func (d *Driver) emptyVolume(ctx context.Context, r *domain.Resource) error {
	if err := d.ensureImage(ctx, d.opts.ProbeImage, false); err != nil {
		return err
	}
	name := "es-empty-" + r.ID
	_ = d.remove(ctx, name)
	cfg := &container.Config{Image: d.opts.ProbeImage, Entrypoint: []string{"sh", "-c"}, Cmd: []string{"find " + snapshotMountPath + " -mindepth 1 -delete"}, User: "0",
		Labels: map[string]string{LabelManaged: "true", LabelResourceID: r.ID}}
	host := &container.HostConfig{NetworkMode: "none", Mounts: []mount.Mount{{Type: mount.TypeVolume, Source: engine.FilesystemVolume(r.ID), Target: snapshotMountPath}}}
	created, err := d.cli.ContainerCreate(ctx, cfg, host, nil, nil, name)
	if err != nil {
		return d.classify(fmt.Errorf("empty volume: %w", err))
	}
	defer d.remove(context.WithoutCancel(ctx), created.ID) //nolint:errcheck // best effort; drift removes leftovers
	done, failed := d.cli.ContainerWait(ctx, created.ID, container.WaitConditionNextExit)
	if err := d.cli.ContainerStart(ctx, created.ID, container.StartOptions{}); err != nil {
		return d.classify(fmt.Errorf("empty volume: %w", err))
	}
	select {
	case err := <-failed:
		return d.classify(fmt.Errorf("empty volume: %w", err))
	case res := <-done:
		if res.StatusCode != 0 {
			return fmt.Errorf("emptying the volume exited with code %d", res.StatusCode)
		}
	}
	return nil
}

// pgIdent and pgLiteral quote names and values for a statement.
func pgIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

func pgLiteral(s string) string {
	return "E'" + strings.NewReplacer(`\`, `\\`, `'`, `''`).Replace(s) + "'"
}

// tableName splits TABLE or SCHEMA.TABLE.
func tableName(s string) (string, string) {
	if schema, table, ok := strings.Cut(s, "."); ok {
		return schema, table
	}
	return "public", s
}

// pgRulesCheck lists what rules name and the database doesn't have. A name it doesn't know must stop the copy:
// the data would leave unmasked.
func pgRulesCheck(rules api.CopyRules) string {
	var b strings.Builder
	b.WriteString("SET search_path = pg_catalog;\n")
	for _, t := range rules.LeaveOut {
		schema, table := tableName(t)
		fmt.Fprintf(&b, "SELECT %s WHERE NOT EXISTS (SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = %s AND c.relname = %s AND c.relkind IN ('r', 'p'));\n",
			pgLiteral("table "+t), pgLiteral(schema), pgLiteral(table))
	}
	for _, c := range maskedColumns(rules) {
		schema, table, column := columnName(c)
		fmt.Fprintf(&b, "SELECT %s WHERE NOT EXISTS (SELECT 1 FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = %s AND c.relname = %s AND a.attname = %s AND a.attnum > 0 AND NOT a.attisdropped AND c.relkind IN ('r', 'p'));\n",
			pgLiteral("column "+c), pgLiteral(schema), pgLiteral(table), pgLiteral(column))
	}
	return b.String()
}

func maskedColumns(rules api.CopyRules) []string {
	out := make([]string, 0, len(rules.Mask))
	for c := range rules.Mask {
		out = append(out, c)
	}
	slices.Sort(out)
	return out
}

func columnName(s string) (schema, table, column string) {
	at := strings.LastIndex(s, ".")
	schema, table = tableName(s[:at])
	return schema, table, s[at+1:]
}

// pgMask changes the scratch database. Triggers and foreign keys are off (session_replication_role), so a
// trigger can't act on the change. A hash is cut to the column's length; materialized views were filled from
// the real values, so they are filled again.
func pgMask(rules api.CopyRules, salt string) string {
	var b strings.Builder
	b.WriteString("SET client_min_messages = warning;\nSET session_replication_role = replica;\n")
	for _, c := range maskedColumns(rules) {
		schema, table, column := columnName(c)
		col := pgIdent(column)
		length := fmt.Sprintf("(SELECT CASE WHEN a.atttypmod > 4 AND a.atttypid IN ('varchar'::regtype, 'bpchar'::regtype) THEN a.atttypmod - 4 ELSE 64 END FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = %s AND c.relname = %s AND a.attname = %s)",
			pgLiteral(schema), pgLiteral(table), pgLiteral(column))
		hash := fmt.Sprintf("encode(sha256(convert_to(%s || %s::text, 'UTF8')), 'hex')", pgLiteral(salt), col)
		var to string
		switch m := rules.Mask[c]; {
		case m == api.MaskNull:
			to = "NULL"
		case m == api.MaskHash:
			to = fmt.Sprintf("left(%s, %s)", hash, length)
		case m == api.MaskEmail:
			to = fmt.Sprintf("left(%s, 20) || '@example.invalid'", hash)
		default:
			to = pgLiteral(strings.TrimPrefix(m, api.MaskText))
		}
		fmt.Fprintf(&b, "UPDATE %s.%s SET %s = %s WHERE %s IS NOT NULL;\n", pgIdent(schema), pgIdent(table), col, to, col)
	}
	b.WriteString("SELECT format('REFRESH MATERIALIZED VIEW %I.%I', schemaname, matviewname) FROM pg_matviews WHERE ispopulated ORDER BY 1 \\gexec\n")
	return b.String()
}

// DumpMasked implements engine.Driver.
func (d *Driver) DumpMasked(ctx context.Context, in engine.EnsureInput, rules api.CopyRules, w io.Writer) ([]api.CopyPart, error) {
	s, ok := in.Spec.(api.DatabaseSpec)
	if !ok || s.Engine != api.EnginePostgres {
		return nil, engine.Permanent(fmt.Errorf("only a PostgreSQL database can be copied with parts left out or masked"))
	}
	ident := domain.DatabaseIdentifier(in.Resource.Name)
	missing, err := d.psql(ctx, in, ident, pgRulesCheck(rules))
	if err != nil {
		return nil, err
	}
	if names := strings.TrimSpace(string(missing)); names != "" {
		return nil, engine.Permanent(fmt.Errorf("the database %s has no %s, so nothing was copied", in.Resource.Name, strings.ReplaceAll(names, "\n", ", no ")))
	}
	drop := "SET client_min_messages = warning; DROP DATABASE IF EXISTS " + scratchDB + " WITH (FORCE);\n"
	if _, err := d.psql(ctx, in, ident, drop+"CREATE DATABASE "+scratchDB+" TEMPLATE template0;\n"); err != nil {
		return nil, fmt.Errorf("making the scratch database failed: %w", err)
	}
	defer func() { _, _ = d.psql(context.WithoutCancel(ctx), in, ident, drop) }()

	dump := []string{"pg_dump", "--format=custom", "--compress=0", "--no-owner", "--no-acl", "-U", ident, "-d", ident}
	for _, t := range rules.LeaveOut {
		leaves, err := d.leaves(ctx, in, ident, t)
		if err != nil {
			return nil, err
		}
		for _, l := range leaves {
			dump = append(dump, "--exclude-table-data="+l)
		}
	}
	if err := d.pipeExec(ctx, in, dump, []string{"pg_restore", "--no-owner", "--exit-on-error", "-U", ident, "-d", scratchDB}); err != nil {
		return nil, fmt.Errorf("filling the scratch database failed: %w", err)
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	if _, err := d.psql(ctx, in, scratchDB, pgMask(rules, hex.EncodeToString(salt))); err != nil {
		return nil, engine.Permanent(fmt.Errorf("masking failed, so nothing was copied: %w", err))
	}
	out, err := d.psql(ctx, in, scratchDB, pgContents)
	if err != nil {
		return nil, err
	}
	parts, err := parseParts(out)
	if err != nil {
		return nil, err
	}
	code, stderr, err := d.execStream(ctx, engine.ContainerName(in.Resource), []string{"pg_dump", "--format=custom", "--no-owner", "--no-acl", "-U", ident, "-d", scratchDB},
		[]string{"PGPASSWORD=" + in.Password}, nil, w)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, fmt.Errorf("pg_dump exited with code %d: %s", code, stderr)
	}
	return parts, nil
}

// leaves names a table as pg_dump's pattern, with every partition when it is partitioned.
func (d *Driver) leaves(ctx context.Context, in engine.EnsureInput, db, table string) ([]string, error) {
	schema, name := tableName(table)
	out, err := d.psql(ctx, in, db, fmt.Sprintf(`SELECT format('%%s.%%s', '"' || replace(n.nspname, '"', '""') || '"', '"' || replace(c.relname, '"', '""') || '"')
FROM (SELECT relid FROM pg_partition_tree(to_regclass(%[1]s)) UNION SELECT to_regclass(%[1]s)) t JOIN pg_class c ON c.oid = t.relid JOIN pg_namespace n ON n.oid = c.relnamespace;
`, pgLiteral(pgIdent(schema)+"."+pgIdent(name))))
	if err != nil {
		return nil, err
	}
	return strings.Split(strings.TrimSpace(string(out)), "\n"), nil
}

// pipeExec runs from into to, both in the database's container.
func (d *Driver) pipeExec(ctx context.Context, in engine.EnsureInput, from, to []string) error {
	name, env := engine.ContainerName(in.Resource), []string{"PGPASSWORD=" + in.Password}
	pr, pw := io.Pipe()
	wrote := make(chan error, 1)
	go func() {
		code, stderr, err := d.execStream(ctx, name, from, env, nil, pw)
		if err == nil && code != 0 {
			err = fmt.Errorf("%s exited with code %d: %s", from[0], code, stderr)
		}
		_ = pw.CloseWithError(err)
		wrote <- err
	}()
	code, stderr, err := d.execStream(ctx, name, to, env, pr, io.Discard)
	_ = pr.Close()
	if werr := <-wrote; werr != nil && code == 0 {
		return werr
	}
	if err == nil && code != 0 {
		err = fmt.Errorf("%s exited with code %d: %s", to[0], code, stderr)
	}
	return err
}
