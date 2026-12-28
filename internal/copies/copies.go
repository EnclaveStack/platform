// Package copies is the stream a resource's data travels in between servers (L3-002 §19.7): one JSON line that
// says what it is, the dump in blocks, and one JSON line that says what it should be. A stream without its last
// line was cut short, whatever cut it.
package copies

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/enclavestack/platform/pkg/api"
)

// Format names the stream's version.
const Format = "enclave-copy/1"

const (
	maxBlock = 1 << 20
	maxLine  = 64 << 20 // a footer lists every file of a volume
)

// Header says what the data is.
type Header struct {
	Format  string   `json:"format"`
	Kind    api.Kind `json:"kind"`
	Engine  string   `json:"engine,omitempty"`
	Version string   `json:"version,omitempty"`
}

// Footer says what the reader must have when it is done.
type Footer struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	// Contents is null when nobody read the source, as with a dump another program made: it can't be compared.
	Contents []api.CopyPart `json:"contents"`
	// Changing names the parts that were written to while they were copied.
	Changing []string `json:"changing"`
}

// Broken is a stream that can't be used: cut short, damaged, or not one at all.
type Broken struct{ msg string }

func (e *Broken) Error() string { return e.msg }

func broken(format string, args ...any) error { return &Broken{msg: fmt.Sprintf(format, args...)} }

var errCut = &Broken{msg: "the copy ended before it was complete"}

// Write writes a stream: dump writes the data and then says what it was. The first block waits until it is
// full, so a dump that fails early has written nothing.
func Write(w io.Writer, h Header, dump func(io.Writer) ([]api.CopyPart, []string, error)) error {
	h.Format = Format
	b := &blocks{w: bufio.NewWriterSize(w, maxBlock+4), sum: sha256.New()}
	if err := writeLine(b.w, h); err != nil {
		return err
	}
	contents, changing, err := dump(b)
	if err != nil {
		return err // unfinished on purpose; what is still buffered isn't sent
	}
	if _, err := b.w.Write(make([]byte, 4)); err != nil {
		return err
	}
	if err := b.w.Flush(); err != nil {
		return err
	}
	if changing == nil {
		changing = []string{}
	}
	return writeLine(w, Footer{SHA256: hex.EncodeToString(b.sum.Sum(nil)), Size: b.size, Contents: contents, Changing: changing})
}

type blocks struct {
	w   *bufio.Writer
	sum interface {
		io.Writer
		Sum([]byte) []byte
	}
	size int64
}

func (b *blocks) Write(p []byte) (int, error) {
	n := 0
	for len(p) > 0 {
		part := p[:min(len(p), maxBlock)]
		var size [4]byte
		binary.BigEndian.PutUint32(size[:], uint32(len(part))) //nolint:gosec // at most maxBlock
		if _, err := b.w.Write(size[:]); err != nil {
			return n, err
		}
		if _, err := b.w.Write(part); err != nil {
			return n, err
		}
		_, _ = b.sum.Write(part)
		b.size += int64(len(part))
		n, p = n+len(part), p[len(part):]
	}
	return n, nil
}

func writeLine(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}

// Reader reads a stream: Header first, then Data once.
type Reader struct {
	Header Header
	r      *bufio.Reader
}

// NewReader reads the header.
func NewReader(r io.Reader) (*Reader, error) {
	out := &Reader{r: bufio.NewReaderSize(r, 64<<10)}
	line, err := readLine(out.r, 4<<10)
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(line, &out.Header) != nil || !strings.HasPrefix(out.Header.Format, "enclave-copy/") {
		return nil, broken("this isn't a copy made by EnclaveStack")
	}
	if out.Header.Format != Format {
		return nil, broken("the copy has the format %s, and this version reads %s: use the same EnclaveStack version on both servers", out.Header.Format, Format)
	}
	return out, nil
}

// Data writes the data into w and returns the footer, once everything arrived as it was sent.
func (r *Reader) Data(w io.Writer) (Footer, error) {
	sum := sha256.New()
	var size int64
	for {
		var head [4]byte
		if _, err := io.ReadFull(r.r, head[:]); err != nil {
			return Footer{}, cut(err)
		}
		n := binary.BigEndian.Uint32(head[:])
		if n == 0 {
			break
		}
		if n > maxBlock {
			return Footer{}, broken("the copy is damaged")
		}
		if _, err := io.CopyN(io.MultiWriter(w, sum), r.r, int64(n)); err != nil {
			return Footer{}, cut(err)
		}
		size += int64(n)
	}
	line, err := readLine(r.r, maxLine)
	if err != nil {
		return Footer{}, err
	}
	var f Footer
	if json.Unmarshal(line, &f) != nil {
		return Footer{}, broken("the copy is damaged")
	}
	if f.Size != size || f.SHA256 != hex.EncodeToString(sum.Sum(nil)) {
		return Footer{}, broken("the copy is damaged: its checksum doesn't match")
	}
	return f, nil
}

func cut(err error) error {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return errCut
	}
	return err
}

func readLine(r *bufio.Reader, limit int) ([]byte, error) {
	var out bytes.Buffer
	for {
		part, err := r.ReadSlice('\n')
		out.Write(part)
		switch {
		case err == nil:
			return out.Bytes(), nil
		case !errors.Is(err, bufio.ErrBufferFull):
			return nil, cut(err)
		case out.Len() > limit:
			return nil, broken("this isn't a copy made by EnclaveStack")
		}
	}
}

// Fits says why data of from can't go into a resource with these settings, or "".
func (from Header) Fits(to Header) string {
	switch {
	case from.Kind != to.Kind:
		return fmt.Sprintf("the copy is of a %s, and this is a %s", from.Kind, to.Kind)
	case from.Engine != to.Engine:
		return fmt.Sprintf("the copy is of %s, and this is %s", from.Engine, to.Engine)
	case older(to.Version, from.Version):
		return fmt.Sprintf("the copy is of %s %s, and this is the older %s. Use the same or a newer version", from.Engine, from.Version, to.Version)
	}
	return ""
}

// older compares dotted version numbers.
func older(a, b string) bool {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := range min(len(x), len(y)) {
		m, _ := strconv.Atoi(x[i])
		n, _ := strconv.Atoi(y[i])
		if m != n {
			return m < n
		}
	}
	return false
}
