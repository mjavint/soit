package selfupdate

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
)

// ExtractBinary returns the "soit" (or "soit.exe") executable from a release
// archive (tar.gz or zip). Nothing is written to disk: entries that try to
// escape the archive root are ignored.
func ExtractBinary(archive []byte) ([]byte, error) {
	if isZipArchive(archive) {
		return extractBinaryFromZip(archive)
	}
	return extractBinaryFromTarGz(archive)
}

func isZipArchive(archive []byte) bool {
	return len(archive) >= 4 && archive[0] == 'P' && archive[1] == 'K' && archive[2] == 3 && archive[3] == 4
}

func isBinaryEntry(base string) bool {
	return base == "soit" || base == "soit.exe"
}

func extractBinaryFromTarGz(archive []byte) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("open archive: %w", err)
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
			return nil, fmt.Errorf("read archive: %w", err)
		}
		name := path.Clean(strings.ReplaceAll(hdr.Name, "\\", "/"))
		if name == "." || strings.HasPrefix(name, "../") || strings.HasPrefix(name, "/") {
			continue
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			continue
		}
		base := path.Base(name)
		if !isBinaryEntry(base) {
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
		if name == base {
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

func extractBinaryFromZip(archive []byte) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, fmt.Errorf("open zip archive: %w", err)
	}
	var fallback []byte
	for _, f := range zr.File {
		name := path.Clean(strings.ReplaceAll(f.Name, "\\", "/"))
		if name == "." || strings.HasPrefix(name, "../") || strings.HasPrefix(name, "/") {
			continue
		}
		if f.FileInfo().IsDir() {
			continue
		}
		base := path.Base(name)
		if !isBinaryEntry(base) {
			continue
		}
		if f.UncompressedSize64 == 0 {
			return nil, fmt.Errorf("archive entry %s is empty", f.Name)
		}
		if f.UncompressedSize64 > uint64(MaxAssetSize) {
			return nil, fmt.Errorf("archive entry %s is too large (%d bytes)", f.Name, f.UncompressedSize64)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("open %s: %w", f.Name, err)
		}
		data, err := io.ReadAll(io.LimitReader(rc, int64(f.UncompressedSize64)+1))
		rc.Close()
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", f.Name, err)
		}
		if uint64(len(data)) != f.UncompressedSize64 {
			return nil, fmt.Errorf("short read for %s", f.Name)
		}
		if name == base {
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
