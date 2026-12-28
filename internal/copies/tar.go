package copies

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"path"
	"strings"

	"github.com/enclavestack/platform/pkg/api"
)

// TarParts reads a volume's archive and returns a part for each file, link and empty folder. Times and owners
// aren't compared: they don't change what a program reads.
func TarParts(r io.Reader) ([]api.CopyPart, error) {
	out := []api.CopyPart{}
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			_, err := io.Copy(io.Discard, r) // the writer may still be padding
			return out, err
		}
		if err != nil {
			return nil, err
		}
		name := strings.TrimPrefix(path.Clean("/"+h.Name), "/")
		switch h.Typeflag {
		case tar.TypeReg:
			sum := sha256.New()
			n, err := io.Copy(sum, tr)
			if err != nil {
				return nil, err
			}
			out = append(out, api.CopyPart{Name: name, Count: n, Hash: hex.EncodeToString(sum.Sum(nil))})
		case tar.TypeSymlink, tar.TypeLink:
			out = append(out, api.CopyPart{Name: name, Hash: "link to " + strings.TrimPrefix(h.Linkname, "./")})
		case tar.TypeDir:
			if name != "" {
				out = append(out, api.CopyPart{Name: name + "/"})
			}
		}
	}
}
