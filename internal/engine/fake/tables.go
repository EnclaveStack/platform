package fake

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/enclavestack/platform/internal/engine"
	"github.com/enclavestack/platform/pkg/api"
)

// Table is a table the fake holds, so what surrounds the reading can be tested. How PostgreSQL itself reads,
// sorts and quotes is tested in internal/engine/docker.
type Table struct {
	Schema, Name string
	Columns      []api.TableColumn
	Rows         [][]string
}

// SetTables sets a database's tables.
func (d *Driver) SetTables(resourceID string, tables ...Table) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.tables == nil {
		d.tables = map[string][]Table{}
	}
	d.tables[resourceID] = tables
}

func (d *Driver) tablesOf(resourceID string) []Table {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.tables[resourceID]
}

// Tables implements engine.Driver.
func (d *Driver) Tables(ctx context.Context, in engine.EnsureInput) ([]api.TableInfo, error) {
	if err := d.Ping(ctx); err != nil {
		return nil, err
	}
	out := []api.TableInfo{}
	for _, t := range d.tablesOf(in.Resource.ID) {
		n := int64(len(t.Rows))
		out = append(out, api.TableInfo{Schema: t.Schema, Name: t.Name, Type: "table", Rows: &n, SizeBytes: 8192})
	}
	return out, nil
}

// Rows implements engine.Driver.
func (d *Driver) Rows(ctx context.Context, in engine.EnsureInput, q api.RowQuery) (api.RowPage, error) {
	page := api.RowPage{Schema: q.Schema, Table: q.Table, Rows: [][]*string{}, Cut: [][2]int{}}
	if err := d.Ping(ctx); err != nil {
		return page, err
	}
	all := d.tablesOf(in.Resource.ID)
	i := slices.IndexFunc(all, func(t Table) bool { return t.Schema == q.Schema && t.Name == q.Table })
	if i < 0 {
		return page, engine.Permanent(fmt.Errorf("there is no table %s.%s with columns", q.Schema, q.Table))
	}
	t := all[i]
	page.Columns = slices.Clone(t.Columns)
	for j := range page.Columns {
		c := &page.Columns[j]
		c.Hidden = api.SecretColumn(c.Name) && !slices.Contains(q.Show, c.Name)
	}
	column := func(name string) (int, error) {
		j := slices.IndexFunc(page.Columns, func(c api.TableColumn) bool { return c.Name == name })
		if j < 0 {
			return 0, engine.Permanent(fmt.Errorf("the table %s has no column %s", q.Table, name))
		}
		if page.Columns[j].Hidden {
			return 0, engine.Permanent(errors.New("the column " + name + " is hidden; show it before you use it"))
		}
		return j, nil
	}
	rows := slices.Clone(t.Rows)
	if f := q.Filter; f != nil {
		j, err := column(f.Column)
		if err != nil {
			return page, err
		}
		rows = slices.DeleteFunc(rows, func(r []string) bool {
			switch f.Op {
			case api.FilterContains:
				return !strings.Contains(strings.ToLower(r[j]), strings.ToLower(f.Value))
			case api.FilterEmpty:
				return r[j] != ""
			case api.FilterNotEmpty:
				return r[j] == ""
			}
			return r[j] != f.Value
		})
	}
	if q.Sort != "" {
		j, err := column(q.Sort)
		if err != nil {
			return page, err
		}
		slices.SortStableFunc(rows, func(a, b []string) int {
			if q.Descending {
				a, b = b, a
			}
			return strings.Compare(a[j], b[j])
		})
	}
	rows = rows[min(q.Offset, len(rows)):]
	if len(rows) > q.Limit {
		page.More, rows = true, rows[:q.Limit]
	}
	for _, r := range rows {
		row := make([]*string, len(r))
		for j, v := range r {
			if v == "" { // the fake has no empty text, only empty values
				continue
			}
			if page.Columns[j].Hidden {
				v = ""
			}
			row[j] = &v
		}
		page.Rows = append(page.Rows, row)
	}
	return page, nil
}
