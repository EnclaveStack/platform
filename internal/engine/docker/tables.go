package docker

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/enclavestack/platform/internal/domain"
	"github.com/enclavestack/platform/internal/engine"
	"github.com/enclavestack/platform/pkg/api"
)

// Reading a PostgreSQL database's tables (L2-019, ADR-072): psql in the database's container, in a session that
// can't write and gives up soon.

const (
	tablesTimeout = 15 * time.Second // of the whole call; PostgreSQL ends each question itself, sooner
	tablesOutput  = 4 << 20
	readOnly      = "-c default_transaction_read_only=on -c statement_timeout=5000 -c lock_timeout=1000 -c search_path=pg_catalog -c standard_conforming_strings=on"
)

// userTables are the relations a person made: not the system's, not an extension's, not another session's.
const userTables = `FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE c.relkind IN ('r', 'p', 'v', 'm', 'f') AND c.relpersistence <> 't' AND n.nspname !~ '^pg_' AND n.nspname <> 'information_schema'
  AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.deptype = 'e')`

const listTables = `SELECT json_build_object('schema', n.nspname, 'name', c.relname,
  'type', CASE c.relkind WHEN 'v' THEN 'view' WHEN 'm' THEN 'materialized view' WHEN 'f' THEN 'foreign table' ELSE 'table' END,
  'rows', CASE WHEN c.relkind IN ('r', 'p', 'm') AND c.reltuples >= 0 THEN c.reltuples::bigint END,
  'sizeBytes', CASE c.relkind WHEN 'p' THEN (SELECT coalesce(sum(pg_total_relation_size(p.relid)), 0)::bigint FROM pg_partition_tree(c.oid) p)
    WHEN 'v' THEN 0 WHEN 'f' THEN 0 ELSE coalesce(pg_total_relation_size(c.oid), 0) END)
` + userTables + `
ORDER BY n.nspname, c.relname;`

// The columns of one table: %s are its schema and name.
const listColumns = `SELECT json_build_object('name', a.attname, 'type', format_type(a.atttypid, a.atttypmod), 'cast', format_type(a.atttypid, -1),
  'typed', t.typcategory IN ('N', 'D', 'S', 'B', 'T', 'E', 'I') OR t.oid = 'uuid'::regtype,
  'bytes', coalesce(nullif(t.typbasetype, 0), t.oid) = 'bytea'::regtype,
  'key', coalesce((SELECT array_position(i.indkey::int2[], a.attnum) + 1 FROM pg_index i WHERE i.indrelid = a.attrelid AND i.indisprimary), 0))
FROM pg_attribute a JOIN pg_type t ON t.oid = a.atttypid
WHERE a.attnum > 0 AND NOT a.attisdropped AND a.attrelid = (SELECT c.oid ` + userTables + ` AND n.nspname = %s AND c.relname = %s)
ORDER BY a.attnum;`

type pgColumn struct {
	Name, Type, Cast string
	Typed, Bytes     bool
	Key              int
}

// pgText is s as SQL that holds none of its characters (L3-006 §17).
func pgText(s string) string {
	return "convert_from(decode('" + hex.EncodeToString([]byte(s)) + "', 'hex'), 'UTF8')"
}

// pgName quotes a name. Only names that the catalogue has get here.
func pgName(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

var errTooMuch = errors.New("the answer is too large")

// cappedBuffer refuses to grow past max.
type cappedBuffer struct {
	bytes.Buffer
	max int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > b.max {
		return 0, errTooMuch
	}
	return b.Buffer.Write(p)
}

// pgError is an error PostgreSQL answered with, by its code: its text could hold a value.
type pgError string

func (e pgError) Error() string { return "PostgreSQL refused with " + string(e) }

var pgCode = regexp.MustCompile(`(?:ERROR|FATAL):\s+([0-9A-Z]{5})`)

// ask runs one question and returns the lines of its answer.
func (d *Driver) ask(ctx context.Context, in engine.EnsureInput, question string) ([][]byte, error) {
	ident := domain.DatabaseIdentifier(in.Resource.Name)
	out := &cappedBuffer{max: tablesOutput}
	code, stderr, err := d.execStream(ctx, engine.ContainerName(in.Resource),
		[]string{"psql", "-X", "-q", "-A", "-t", "-v", "ON_ERROR_STOP=1", "-v", "VERBOSITY=sqlstate", "-U", ident, "-d", ident},
		[]string{"PGPASSWORD=" + in.Password, "PGOPTIONS=" + readOnly, "PGCLIENTENCODING=UTF8", "PGAPPNAME=enclavestack"},
		strings.NewReader("BEGIN READ ONLY;\n"+question+"\nCOMMIT;\n"), out)
	switch {
	case errors.Is(err, errTooMuch):
		return nil, engine.Permanent(errors.New("these rows are too large to show; ask for fewer"))
	case err != nil:
		return nil, err
	case code != 0:
		if m := pgCode.FindStringSubmatch(stderr); m != nil {
			return nil, pgError(m[1])
		}
		return nil, fmt.Errorf("psql exited with code %d", code)
	}
	var lines [][]byte
	for _, l := range bytes.Split(out.Bytes(), []byte("\n")) {
		if len(l) > 0 {
			lines = append(lines, l)
		}
	}
	return lines, nil
}

// inWords turns what PostgreSQL refused into a sentence; q says what was asked.
func inWords(err error, q api.RowQuery) error {
	var code pgError
	if !errors.As(err, &code) {
		return err
	}
	switch code {
	case "57014":
		return engine.Permanent(errors.New("that took longer than 5 seconds; use a filter or sort by a column with an index"))
	case "55P03":
		return engine.Permanent(errors.New("something else has locked the table; try again in a moment"))
	case "25006":
		return engine.Permanent(errors.New("reading this view would change data, so it was refused"))
	case "42501":
		return engine.Permanent(errors.New("the database doesn't let its owner read this table"))
	case "22P02", "22003", "22007", "22008":
		if q.Filter != nil {
			return engine.Permanent(fmt.Errorf("the value doesn't fit the column %s", q.Filter.Column))
		}
	case "42883":
		return engine.Permanent(errors.New("this column can't be sorted or compared"))
	}
	return err
}

func readable(in engine.EnsureInput) error {
	if s, ok := in.Spec.(api.DatabaseSpec); !ok || s.Engine != api.EnginePostgres {
		return engine.Permanent(errors.New("only the tables of a PostgreSQL database can be shown"))
	}
	return nil
}

// Tables implements engine.Driver.
func (d *Driver) Tables(ctx context.Context, in engine.EnsureInput) ([]api.TableInfo, error) {
	if err := readable(in); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, tablesTimeout)
	defer cancel()
	lines, err := d.ask(ctx, in, listTables)
	if err != nil {
		return nil, inWords(err, api.RowQuery{})
	}
	out := make([]api.TableInfo, len(lines))
	for i, l := range lines {
		if err := json.Unmarshal(l, &out[i]); err != nil {
			return nil, fmt.Errorf("reading the list of tables: %w", err)
		}
	}
	return out, nil
}

// Rows implements engine.Driver.
func (d *Driver) Rows(ctx context.Context, in engine.EnsureInput, q api.RowQuery) (api.RowPage, error) {
	page := api.RowPage{Schema: q.Schema, Table: q.Table, Rows: [][]*string{}, Cut: [][2]int{}}
	if err := readable(in); err != nil {
		return page, err
	}
	ctx, cancel := context.WithTimeout(ctx, tablesTimeout)
	defer cancel()
	lines, err := d.ask(ctx, in, fmt.Sprintf(listColumns, pgText(q.Schema), pgText(q.Table)))
	if err != nil {
		return page, inWords(err, q)
	}
	cols := make([]pgColumn, len(lines))
	page.Columns = make([]api.TableColumn, len(lines))
	for i, l := range lines {
		if err := json.Unmarshal(l, &cols[i]); err != nil {
			return page, fmt.Errorf("reading the columns: %w", err)
		}
		c := cols[i]
		page.Columns[i] = api.TableColumn{Name: c.Name, Type: c.Type, PrimaryKey: c.Key > 0, Hidden: api.SecretColumn(c.Name) && !slices.Contains(q.Show, c.Name)}
	}
	if len(cols) == 0 {
		return page, engine.Permanent(fmt.Errorf("there is no table %s.%s with columns", q.Schema, q.Table))
	}
	question, err := rowsQuestion(q, cols, page.Columns)
	if err != nil {
		return page, err
	}
	if lines, err = d.ask(ctx, in, question); err != nil {
		return page, inWords(err, q)
	}
	if len(lines) > q.Limit {
		page.More, lines = true, lines[:q.Limit]
	}
	for i, l := range lines {
		row := make([]*string, 0, len(cols))
		if err := json.Unmarshal(l, &row); err != nil || len(row) != len(cols) {
			return page, fmt.Errorf("reading row %d: %d values, %w", i, len(row), err)
		}
		for j, v := range row {
			if v != nil && utf8.RuneCountInString(*v) > api.RowValueMax {
				short := string([]rune(*v)[:api.RowValueMax])
				row[j] = &short
				page.Cut = append(page.Cut, [2]int{i, j})
			}
		}
		page.Rows = append(page.Rows, row)
	}
	return page, nil
}

// rowsQuestion writes the question for one page. The rows are chosen first and only then turned into text, so
// a sort doesn't unpack every long value of the table.
func rowsQuestion(q api.RowQuery, cols []pgColumn, shown []api.TableColumn) (string, error) {
	find := func(name, doing string) (pgColumn, error) {
		i := slices.IndexFunc(cols, func(c pgColumn) bool { return c.Name == name })
		if i < 0 {
			return pgColumn{}, engine.Permanent(fmt.Errorf("the table %s has no column %s", q.Table, name))
		}
		if shown[i].Hidden {
			return pgColumn{}, engine.Permanent(fmt.Errorf("the column %s is hidden; show it before you %s by it", name, doing))
		}
		return cols[i], nil
	}
	for _, name := range q.Show {
		if _, err := find(name, "look"); err != nil {
			return "", err
		}
	}
	var where string
	if f := q.Filter; f != nil {
		c, err := find(f.Column, "filter")
		if err != nil {
			return "", err
		}
		n := "t." + pgName(c.Name)
		switch f.Op {
		case api.FilterEmpty:
			where = n + " IS NULL"
		case api.FilterNotEmpty:
			where = n + " IS NOT NULL"
		case api.FilterContains:
			where = "position(lower(" + pgText(f.Value) + ") IN lower(" + n + "::text)) > 0"
		default:
			if c.Typed {
				where = n + " = " + pgText(f.Value) + "::" + c.Cast
			} else {
				where = n + "::text = " + pgText(f.Value)
			}
		}
		where = " WHERE " + where
	}
	var order []string
	if q.Sort != "" {
		c, err := find(q.Sort, "sort")
		if err != nil {
			return "", err
		}
		order = append(order, "t."+pgName(c.Name)+map[bool]string{true: " DESC NULLS LAST", false: ""}[q.Descending])
	}
	// The primary key last, so rows that are equal stay in one order from page to page.
	keys := slices.DeleteFunc(slices.Clone(cols), func(c pgColumn) bool { return c.Key == 0 || c.Name == q.Sort })
	slices.SortFunc(keys, func(a, b pgColumn) int { return a.Key - b.Key })
	for _, c := range keys {
		order = append(order, "t."+pgName(c.Name))
	}
	var by string
	if len(order) > 0 {
		by = " ORDER BY " + strings.Join(order, ", ")
	}
	values := make([]string, len(cols))
	for i, c := range cols {
		n := "r." + pgName(c.Name)
		switch {
		case shown[i].Hidden:
			values[i] = "CASE WHEN " + n + " IS NOT NULL THEN '' END"
		case c.Bytes: // two digits a byte, after \x: one byte more than fits
			values[i] = fmt.Sprintf(`'\x' || encode(substr(%s::bytea, 1, %d), 'hex')`, n, api.RowValueMax/2)
		default:
			values[i] = fmt.Sprintf("left(%s::text, %d)", n, api.RowValueMax+1)
		}
	}
	return fmt.Sprintf("SELECT array_to_json(ARRAY[%s]::text[]) FROM (SELECT * FROM %s.%s t%s%s LIMIT %d OFFSET %d) r;",
		strings.Join(values, ", "), pgName(q.Schema), pgName(q.Table), where, by, q.Limit+1, q.Offset), nil
}
