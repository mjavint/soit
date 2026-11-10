package selfupdate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
)

// ExtractBinary returns the "soit" executable from a release tar.gz. Nothing
// is written to disk: entries that try to escape the archive root are ignored,
// so a malicious archive cannot use path traversal to influence the target.
func ExtractBinary(archive []byte) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("open tar.gz: %w", err)
	}
	defer gz.Close()

	// Bound decompression so a malicious gzip bomb cannot make the process
	// read forever before it finds the binary.
	tr := tar.NewReader(io.LimitReader(gz, 2*MaxAssetSize))
	var fallback []byte
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read tar.gz: %w", err)
		}
		name := path.Clean(strings.ReplaceAll(hdr.Name, "\\", "/"))
		if name == "." || strings.HasPrefix(name, "../") || strings.HasPrefix(name, "/") {
			continue
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			continue
		}
		if path.Base(name) != "soit" {
			continue
		}
		if hdr.Size <= 0 {
			return nil, fmt.Errorf("archive entry %s is empty", hdr.Name)
		}
		if hdr.Size > MaxAssetSize {
			return nil, fmt.Errorf("archive entry %s is too large (%d bytes)", hdr.Name, hdr.Size)
		}
		data, err := io.ReadAll(io.LimitReader(tr, hdr.Size+1))
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", hdr.Name, err)
		}
		if int64(len(data)) != hdr.Size {
			return nil, fmt.Errorf("short read for %s", hdr.Name)
		}
		if name == "soit" {
			return data, nil
		}
		if fallback == nil {
			fallback = data
		}
	}
	if fallback != nil {
		return fallback, nil
	}
	return nil, errors.New("archive does not contain the soit binary")
}
