package api

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Copies of data between environments (L3-002 §19.7, ADR-066).

// CopyMediaType is the stream that export answers and import takes.
const CopyMediaType = "application/vnd.enclave.copy"

// CopyKinds hold data that is copied as a stream; buckets are copied file by file.
var CopyKinds = []Kind{KindDatabase, KindCache, KindVolume}

// CopyRules say what a copy leaves out or masks (ENV-08). They apply to PostgreSQL databases.
type CopyRules struct {
	// LeaveOut are tables whose rows aren't copied: TABLE or SCHEMA.TABLE.
	LeaveOut []string `json:"leaveOut,omitempty"`
	// Mask maps TABLE.COLUMN or SCHEMA.TABLE.COLUMN to null, hash, email or text:WORDS.
	Mask map[string]string `json:"mask,omitempty"`
}

// Outputs of a resource that was copied into.
const (
	OutputCopiedFrom = "copiedFrom"
	OutputCopiedAt   = "copiedAt"
	// OutputCopyFailed says why the last copy was refused or taken back; the data is as it was before it.
	OutputCopyFailed = "copyFailed"
	// OutputPreviousData is when the data that undo-copy brings back was set aside.
	OutputPreviousData = "previousDataFrom"
)

// Empty reports whether the copy is of everything as it is.
func (r CopyRules) Empty() bool { return len(r.LeaveOut) == 0 && len(r.Mask) == 0 }

// CopyPart is one part of a resource's data: a table, a collection, a file. Two copies are the same when
// every part has the same count and hash.
type CopyPart struct {
	Name  string `json:"name"`
	Count int64  `json:"count"`
	Hash  string `json:"hash,omitempty"`
}

// Masks.
const (
	MaskNull  = "null"
	MaskHash  = "hash"
	MaskEmail = "email"
	MaskText  = "text:"
)

const (
	copyRulesMax   = 500
	identifierPart = `[^.\x00-\x1f]{1,63}`
)

var (
	copyTable  = regexp.MustCompile(`^(` + identifierPart + `\.)?` + identifierPart + `$`)
	copyColumn = regexp.MustCompile(`^(` + identifierPart + `\.){1,2}` + identifierPart + `$`)
)

// ValidateCopyRules checks rules by shape and against what they are for; whether the names exist is known only
// to the database.
func ValidateCopyRules(rules CopyRules, kind Kind, engine string) []FieldError {
	if rules.Empty() {
		return nil
	}
	if kind != KindDatabase || engine != EnginePostgres {
		return []FieldError{{Field: "leaveOut", Code: FieldNotAllowed, Message: "Only a PostgreSQL database can be copied with parts left out or masked."}}
	}
	var errs []FieldError
	if len(rules.LeaveOut) > copyRulesMax || len(rules.Mask) > copyRulesMax {
		errs = append(errs, FieldError{Field: "mask", Code: FieldOutOfRange, Message: fmt.Sprintf("Use at most %d tables and %d columns.", copyRulesMax, copyRulesMax)})
	}
	for i, t := range rules.LeaveOut {
		if !copyTable.MatchString(t) {
			errs = append(errs, FieldError{Field: fmt.Sprintf("leaveOut[%d]", i), Code: FieldInvalidFormat, Message: "Name a table, like audit_log or billing.invoices."})
		}
	}
	for _, c := range sortedKeysOf(rules.Mask) {
		m := rules.Mask[c]
		if !copyColumn.MatchString(c) {
			errs = append(errs, FieldError{Field: "mask." + c, Code: FieldInvalidFormat, Message: "Name a column, like users.email or billing.invoices.address."})
		}
		if m != MaskNull && m != MaskHash && m != MaskEmail && !strings.HasPrefix(m, MaskText) {
			errs = append(errs, FieldError{Field: "mask." + c, Code: FieldNotAllowed, Message: "Use null, hash, email or text:WORDS."})
		}
	}
	return errs
}

func sortedKeysOf(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// CompareParts lists how got differs from want, leaving out the parts named in changing; empty when the two
// hold the same data.
func CompareParts(want, got []CopyPart, changing []string) []string {
	skip := map[string]bool{}
	for _, c := range changing {
		skip[c] = true
	}
	have := map[string]CopyPart{}
	for _, p := range got {
		have[p.Name] = p
	}
	var out []string
	for _, w := range want {
		g, ok := have[w.Name]
		delete(have, w.Name)
		switch {
		case skip[w.Name] || ok && g == w:
		case !ok:
			out = append(out, w.Name+" is missing")
		case g.Count != w.Count:
			out = append(out, fmt.Sprintf("%s has %d instead of %d", w.Name, g.Count, w.Count))
		default:
			out = append(out, w.Name+" has other contents")
		}
	}
	for _, g := range got {
		if _, extra := have[g.Name]; extra && !skip[g.Name] {
			out = append(out, g.Name+" shouldn't be there")
		}
	}
	return out
}

// ChangedParts names the parts that differ between two readings of the same data.
func ChangedParts(before, after []CopyPart) []string {
	was := map[string]CopyPart{}
	for _, p := range before {
		was[p.Name] = p
	}
	out := []string{}
	for _, p := range after {
		if w, ok := was[p.Name]; !ok || w != p {
			out = append(out, p.Name)
		}
		delete(was, p.Name)
	}
	for _, p := range before {
		if _, gone := was[p.Name]; gone {
			out = append(out, p.Name)
		}
	}
	return out
}
