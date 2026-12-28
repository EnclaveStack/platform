package api

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Reading a PostgreSQL database's tables (L2-019 TBL-*, L3-002 §21.2).

// TableInfo is a table or view. Rows is PostgreSQL's estimate, nil when it has none.
type TableInfo struct {
	Schema    string `json:"schema"`
	Name      string `json:"name"`
	Type      string `json:"type"`
	Rows      *int64 `json:"rows"`
	SizeBytes int64  `json:"sizeBytes"`
}

// TableList is every table and view of a database.
type TableList struct {
	Items []TableInfo `json:"items"`
}

// RowFilter keeps the rows whose column compares to Value.
type RowFilter struct {
	Column string `json:"column"`
	Op     string `json:"op"`
	Value  string `json:"value,omitempty"`
}

// RowQuery asks for one page of a table's rows. Show names hidden columns to send.
type RowQuery struct {
	Schema     string     `json:"schema,omitempty"`
	Table      string     `json:"table"`
	Limit      int        `json:"limit,omitempty"`
	Offset     int        `json:"offset,omitempty"`
	Sort       string     `json:"sort,omitempty"`
	Descending bool       `json:"descending,omitempty"`
	Filter     *RowFilter `json:"filter,omitempty"`
	Show       []string   `json:"show,omitempty"`
}

// TableColumn is a column of a table. A hidden one's values stay in the database.
type TableColumn struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	PrimaryKey bool   `json:"primaryKey"`
	Hidden     bool   `json:"hidden"`
}

// RowPage is one page of rows, each value as text and nil when it is empty. Cut names the row and column of
// values that were longer than RowValueMax.
type RowPage struct {
	Schema  string        `json:"schema"`
	Table   string        `json:"table"`
	Columns []TableColumn `json:"columns"`
	Rows    [][]*string   `json:"rows"`
	Cut     [][2]int      `json:"cut"`
	More    bool          `json:"more"`
}

// The comparisons of a RowFilter.
const (
	FilterEquals   = "equals"
	FilterContains = "contains"
	FilterEmpty    = "empty"
	FilterNotEmpty = "not-empty"
)

// FilterOps lists every comparison.
var FilterOps = []string{FilterEquals, FilterContains, FilterEmpty, FilterNotEmpty}

// Limits (L3-002 §21.2).
const (
	RowsDefault       = 50
	RowsMax           = 100
	RowOffsetMax      = 1_000_000
	RowValueMax       = 500
	RowFilterValueMax = 1000
	tableNameMax      = 63 * utf8.UTFMax // PostgreSQL keeps 63 bytes; longer builds exist
	showMax           = 100
)

// NormalizeRowQuery fills in the defaults and checks what can be checked without the table.
func NormalizeRowQuery(q RowQuery) (RowQuery, []FieldError) {
	var errs []FieldError
	add := func(field string, code FieldCode, msg string) {
		errs = append(errs, FieldError{Field: field, Code: code, Message: msg})
	}
	name := func(field, v string) {
		if len(v) > tableNameMax || !utf8.ValidString(v) || strings.ContainsRune(v, 0) {
			add(field, FieldInvalidFormat, "Use a name as the database shows it.")
		}
	}
	if q.Schema == "" {
		q.Schema = "public"
	}
	if q.Limit == 0 {
		q.Limit = RowsDefault
	}
	if q.Table == "" {
		add("table", FieldRequired, "Name a table.")
	}
	name("schema", q.Schema)
	name("table", q.Table)
	name("sort", q.Sort)
	if q.Limit < 1 || q.Limit > RowsMax {
		add("limit", FieldOutOfRange, fmt.Sprintf("Ask for 1 to %d rows.", RowsMax))
	}
	if q.Offset < 0 || q.Offset > RowOffsetMax {
		add("offset", FieldOutOfRange, "Start at row 0 to 1,000,000. Use a filter to look further.")
	}
	if len(q.Show) > showMax {
		add("show", FieldOutOfRange, fmt.Sprintf("Show at most %d columns.", showMax))
	}
	for i, c := range q.Show {
		name(fmt.Sprintf("show[%d]", i), c)
	}
	if f := q.Filter; f != nil {
		name("filter.column", f.Column)
		if f.Column == "" {
			add("filter.column", FieldRequired, "Name a column.")
		}
		if !slices.Contains(FilterOps, f.Op) {
			add("filter.op", FieldNotAllowed, "Use one of: "+strings.Join(FilterOps, ", ")+".")
		}
		if len(f.Value) > RowFilterValueMax || !utf8.ValidString(f.Value) || strings.ContainsRune(f.Value, 0) {
			add("filter.value", FieldInvalidFormat, fmt.Sprintf("Use text of up to %d bytes.", RowFilterValueMax))
		}
		if f.Op == FilterContains && f.Value == "" {
			add("filter.value", FieldRequired, "Give the text to look for.")
		}
	}
	return q, errs
}

var (
	secretWords = []string{"pwd", "otp", "totp", "cvv", "cvc", "salt", "credential", "credentials"}
	secretParts = []string{"password", "passwd", "passphrase", "secret", "token", "apikey", "privatekey", "accesskey", "signingkey", "encryptionkey", "recoverycode", "backupcode"}
)

// SecretColumn reports whether a column's name says that it holds a secret (TBL-04). It goes by words, so
// "result" isn't one for its "salt", and by joined words, so apiKey, api_key and APIKEY all are.
func SecretColumn(name string) bool {
	var words []string
	var word []rune
	end := func() {
		if len(word) > 0 {
			words = append(words, strings.ToLower(string(word)))
			word = nil
		}
	}
	prevLower := false
	for _, r := range name {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			end()
			prevLower = false
			continue
		}
		if unicode.IsUpper(r) && prevLower {
			end()
		}
		word = append(word, r)
		prevLower = unicode.IsLower(r)
	}
	end()
	joined := strings.Join(words, "")
	return slices.ContainsFunc(words, func(w string) bool { return slices.Contains(secretWords, w) }) ||
		slices.ContainsFunc(secretParts, func(p string) bool { return strings.Contains(joined, p) })
}
