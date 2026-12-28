package cli

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/enclavestack/platform/pkg/api"
)

// A PostgreSQL database's tables (L2-019 CLI-83).

func (a *app) dbTablesCmd() *cobra.Command {
	return &cobra.Command{Use: "tables NAME", Short: "List a PostgreSQL database's tables and views", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, r, err := a.resolve(cmd.Context(), api.KindDatabase, args[0])
			if err != nil {
				return err
			}
			list, err := c.Tables(cmd.Context(), r.ID)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(list)
			}
			if len(list.Items) == 0 {
				fmt.Fprintf(a.io.Out, "The database %s has no tables yet.\n", r.Name)
				return nil
			}
			rows := [][]string{}
			for _, t := range list.Items {
				n := "—"
				if t.Rows != nil {
					n = "about " + strconv.FormatInt(*t.Rows, 10)
				}
				rows = append(rows, []string{t.Schema, t.Name, t.Type, n, api.ByteSize(t.SizeBytes)})
			}
			a.table([]string{"SCHEMA", "NAME", "TYPE", "ROWS", "SIZE"}, rows)
			return nil
		}}
}

// cellMax is how much of a value the terminal's table shows; -o json has all that was sent.
const cellMax = 60

// printable keeps a value on its line of the table, and control characters out of the terminal.
func printable(v string) string {
	q := strconv.Quote(v)
	q = strings.ReplaceAll(q[1:len(q)-1], `\"`, `"`)
	return strings.ReplaceAll(q, `\\`, `\`)
}

func (a *app) dbRowsCmd() *cobra.Command {
	var q api.RowQuery
	var where, contains, empty, notEmpty string
	cmd := &cobra.Command{Use: "rows NAME [SCHEMA.]TABLE", Short: "Show a page of a PostgreSQL table's rows; it only reads",
		Example: "  enclave db rows main users --sort created_at --desc\n  enclave db rows main billing.invoices --where status=open --limit 100",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			q.Table = args[1]
			if schema, table, ok := strings.Cut(args[1], "."); ok {
				q.Schema, q.Table = schema, table
			}
			ch := cmd.Flags().Changed
			for _, f := range []struct{ flag, op, v string }{{"where", api.FilterEquals, where}, {"contains", api.FilterContains, contains}, {"empty", api.FilterEmpty, empty}, {"not-empty", api.FilterNotEmpty, notEmpty}} {
				if !ch(f.flag) {
					continue
				}
				q.Filter = &api.RowFilter{Column: f.v, Op: f.op}
				if f.op == api.FilterEquals || f.op == api.FilterContains {
					col, v, ok := strings.Cut(f.v, "=")
					if !ok || col == "" {
						return usagef("--%s needs COLUMN=TEXT, like status=open; got %q", f.flag, f.v)
					}
					q.Filter.Column, q.Filter.Value = col, v
				}
			}
			c, r, err := a.resolve(cmd.Context(), api.KindDatabase, args[0])
			if err != nil {
				return err
			}
			page, err := c.Rows(cmd.Context(), r.ID, q)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(page)
			}
			if len(page.Rows) == 0 {
				fmt.Fprintf(a.io.Out, "No rows in %s.%s here.\n", page.Schema, page.Table)
				return nil
			}
			cut := map[[2]int]bool{}
			for _, at := range page.Cut {
				cut[at] = true
			}
			var hidden []string
			header := make([]string, len(page.Columns))
			for i, col := range page.Columns {
				header[i] = printable(col.Name)
				if col.Hidden {
					hidden = append(hidden, col.Name)
				}
			}
			rows := make([][]string, len(page.Rows))
			for i, row := range page.Rows {
				rows[i] = make([]string, len(row))
				for j, v := range row {
					switch {
					case v == nil:
						rows[i][j] = "—"
					case page.Columns[j].Hidden:
						rows[i][j] = "••••"
					default:
						short, long := []rune(*v), cut[[2]int{i, j}]
						if len(short) > cellMax {
							short, long = short[:cellMax], true
						}
						rows[i][j] = printable(string(short))
						if long {
							rows[i][j] += "…"
						}
					}
				}
			}
			a.table(header, rows)
			if len(hidden) > 0 {
				fmt.Fprintf(a.io.Err, "Hidden: %s. Show one with --show COLUMN; it is recorded.\n", strings.Join(hidden, ", "))
			}
			if page.More {
				fmt.Fprintf(a.io.Err, "There are more rows. Go on with --offset %d\n", q.Offset+len(page.Rows))
			}
			return nil
		}}
	f := cmd.Flags()
	f.IntVar(&q.Limit, "limit", api.RowsDefault, fmt.Sprintf("how many rows (1–%d)", api.RowsMax))
	f.IntVar(&q.Offset, "offset", 0, "how many rows to skip")
	f.StringVar(&q.Sort, "sort", "", "sort by this column (default the primary key)")
	f.BoolVar(&q.Descending, "desc", false, "the highest first")
	f.StringVar(&where, "where", "", "only rows where COLUMN=VALUE")
	f.StringVar(&contains, "contains", "", "only rows where COLUMN=TEXT is part of the value, in capitals or not")
	f.StringVar(&empty, "empty", "", "only rows where this COLUMN has no value")
	f.StringVar(&notEmpty, "not-empty", "", "only rows where this COLUMN has a value")
	f.StringArrayVar(&q.Show, "show", nil, "show a hidden COLUMN, like password_hash; it is recorded (repeatable)")
	cmd.MarkFlagsMutuallyExclusive("where", "contains", "empty", "not-empty")
	return cmd
}
