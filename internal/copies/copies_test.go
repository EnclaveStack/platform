package copies

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/enclavestack/platform/pkg/api"
)

func stream(t *testing.T, data string) []byte {
	t.Helper()
	var out bytes.Buffer
	err := Write(&out, Header{Kind: api.KindDatabase, Engine: "postgres", Version: "16"}, func(w io.Writer) ([]api.CopyPart, []string, error) {
		_, err := io.Copy(w, strings.NewReader(data))
		return []api.CopyPart{{Name: "public.orders", Count: 3, Hash: "9"}}, nil, err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func read(b []byte) (string, Footer, error) {
	r, err := NewReader(bytes.NewReader(b))
	if err != nil {
		return "", Footer{}, err
	}
	var out bytes.Buffer
	f, err := r.Data(&out)
	return out.String(), f, err
}

func TestACopyArrivesWholeOrNotAtAll(t *testing.T) {
	for _, data := range []string{"", "small", strings.Repeat("0123456789", 300_000)} {
		b := stream(t, data)
		got, f, err := read(b)
		if err != nil || got != data || f.Size != int64(len(data)) || len(f.Contents) != 1 || f.Changing == nil {
			t.Fatalf("%d bytes: %d back, %+v, %v", len(data), len(got), f, err)
		}
	}
	b := stream(t, "the data")
	for n := range len(b) { // wherever the connection drops
		if _, _, err := read(b[:n]); err == nil {
			t.Fatalf("cut after %d of %d bytes and accepted", n, len(b))
		}
	}
	at := bytes.Index(b, []byte("the data"))
	b[at] = 'T'
	var bad *Broken
	if _, _, err := read(b); !errors.As(err, &bad) || !strings.Contains(err.Error(), "checksum") {
		t.Errorf("one changed byte: %v", err)
	}
	for _, not := range []string{"PGDMP\x01", "{}\n", strings.Repeat("x", 100_000), `{"format":"enclave-copy/2"}` + "\n"} {
		if _, _, err := read([]byte(not)); !errors.As(err, &bad) {
			t.Errorf("%.20q: %v", not, err)
		}
	}
	// A dump that fails leaves a stream nobody can use.
	var out bytes.Buffer
	fail := errors.New("lost the database")
	if err := Write(&out, Header{}, func(w io.Writer) ([]api.CopyPart, []string, error) {
		_, _ = io.WriteString(w, "half")
		return nil, nil, fail
	}); !errors.Is(err, fail) {
		t.Error(err)
	}
	if _, _, err := read(out.Bytes()); err == nil {
		t.Error("a failed dump reads as a whole copy")
	}
}

func TestFits(t *testing.T) {
	pg := func(v string) Header { return Header{Kind: api.KindDatabase, Engine: "postgres", Version: v} }
	for _, c := range []struct {
		from, to Header
		ok       bool
	}{
		{pg("16"), pg("16"), true}, {pg("15"), pg("17"), true}, {pg("17"), pg("16"), false}, {pg("9"), pg("16"), true},
		{Header{Kind: api.KindDatabase, Engine: "mysql", Version: "8.4"}, Header{Kind: api.KindDatabase, Engine: "mysql", Version: "8.0"}, false},
		{pg("16"), Header{Kind: api.KindDatabase, Engine: "mysql", Version: "8.4"}, false},
		{pg("16"), Header{Kind: api.KindCache, Version: "7"}, false},
	} {
		if why := c.from.Fits(c.to); (why == "") != c.ok {
			t.Errorf("%+v into %+v: %q", c.from, c.to, why)
		}
	}
}

func TestCompareParts(t *testing.T) {
	a := []api.CopyPart{{Name: "users", Count: 2, Hash: "1"}, {Name: "orders", Count: 5, Hash: "2"}}
	if d := api.CompareParts(a, slices.Clone(a), nil); len(d) != 0 {
		t.Errorf("the same: %v", d)
	}
	b := []api.CopyPart{{Name: "users", Count: 2, Hash: "7"}, {Name: "extra", Count: 1}}
	if d := api.CompareParts(a, b, nil); len(d) != 3 {
		t.Errorf("differences: %v", d)
	}
	if d := api.CompareParts(a, b, []string{"users", "orders", "extra"}); len(d) != 0 {
		t.Errorf("parts that were changing are compared: %v", d)
	}
	if c := api.ChangedParts(a, b); !slices.Equal(c, []string{"users", "extra", "orders"}) {
		t.Errorf("changed: %v", c)
	}
}
