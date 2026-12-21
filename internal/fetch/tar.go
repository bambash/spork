package fetch

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ExtractTarGz unpacks a .tar.gz archive into the new folder destDir. It uses
// the same destination, path, and size rules as ExtractZip. Regular files and
// folders are accepted; links and special entries are refused.
func (c *Client) ExtractTarGz(ctx context.Context, tarPath, destDir string, limits Limits) error {
	limits = limits.withDefaults()
	archive, err := os.Open(tarPath)
	if err != nil {
		return fmt.Errorf("open the archive: %w", err)
	}
	defer archive.Close()
	info, err := archive.Stat()
	if err != nil {
		return fmt.Errorf("open the archive: %w", err)
	}
	compressed, err := gzip.NewReader(archive)
	if err != nil {
		return fmt.Errorf("read the tar.gz archive: %w", err)
	}
	defer compressed.Close()
	reader := tar.NewReader(compressed)
	return c.writeArchiveStream(destDir, 0, func(root *os.Root) error {
		if err := c.writeTarEntries(ctx, root, reader, destDir, info.Size(), limits); err != nil {
			return err
		}
		if _, err := io.Copy(io.Discard, compressed); err != nil {
			if errors.Is(err, gzip.ErrChecksum) || errors.Is(err, io.ErrUnexpectedEOF) {
				return &ArchiveError{Reason: ReasonContentMismatch}
			}
			return fmt.Errorf("read the tar.gz trailer: %w", err)
		}
		return nil
	})
}

// tarClaim is one path that an archive entry creates.
type tarClaim struct {
	name string
	dir  bool
}

// writeTarEntries reads and writes one tar stream. Tar is streaming, so each
// entry is written before the next header is read. The surrounding archive
// writer removes the work folder when any entry fails.
func (c *Client) writeTarEntries(ctx context.Context, root *os.Root, reader *tar.Reader, destDir string, archiveSize int64, limits Limits) error {
	seen := make(map[string]tarClaim)
	claim := func(parts []string, dir bool) bool {
		name := strings.Join(parts, "/")
		key := foldCase(name)
		old, taken := seen[key]
		if !taken {
			seen[key] = tarClaim{name: name, dir: dir}
			return true
		}
		return dir && old.dir && old.name == name
	}

	buf := make([]byte, copyBuffer)
	entries := 0
	var total uint64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			if errors.Is(err, gzip.ErrChecksum) || errors.Is(err, io.ErrUnexpectedEOF) {
				return &ArchiveError{Reason: ReasonContentMismatch}
			}
			return fmt.Errorf("read the tar header: %w", err)
		}
		entries++
		if entries > limits.MaxEntries {
			return &ArchiveError{Reason: ReasonTooManyEntries}
		}

		parts, dir, reason := entryPath(header.Name)
		if reason != "" {
			return &ArchiveError{Entry: header.Name, Reason: reason}
		}
		mode := header.FileInfo().Mode()
		switch header.Typeflag {
		case tar.TypeDir:
			dir = true
		case tar.TypeReg:
			if dir || !mode.IsRegular() {
				return &ArchiveError{Entry: header.Name, Reason: ReasonNotFileOrFolder}
			}
		default:
			return &ArchiveError{Entry: header.Name, Reason: ReasonNotFileOrFolder}
		}
		if dir && header.Size != 0 {
			return &ArchiveError{Entry: header.Name, Reason: ReasonNotFileOrFolder}
		}
		if header.Size < 0 {
			return &ArchiveError{Entry: header.Name, Reason: ReasonContentMismatch}
		}

		for i := 1; i < len(parts); i++ {
			if !claim(parts[:i], true) {
				return &ArchiveError{Entry: header.Name, Reason: ReasonCollision}
			}
		}
		if !claim(parts, dir) {
			return &ArchiveError{Entry: header.Name, Reason: ReasonCollision}
		}
		if len(seen) > limits.MaxEntries {
			return &ArchiveError{Reason: ReasonTooManyEntries}
		}

		plan := entryPlan{
			name: header.Name, mode: mode, size: uint64(header.Size),
			path: filepath.Join(parts...), dir: dir,
		}
		folder := plan.path
		if !dir {
			folder = filepath.Dir(plan.path)
		}
		if folder != "." {
			if err := root.MkdirAll(folder, 0o755); err != nil {
				return fmt.Errorf("unpack the archive entry %q: %w", header.Name, err)
			}
		}
		if dir {
			continue
		}

		if plan.size > uint64(limits.MaxFileBytes) {
			return &ArchiveError{Entry: header.Name, Reason: ReasonFileTooLarge}
		}
		total += plan.size
		if total > uint64(limits.MaxTotalBytes) {
			return &ArchiveError{Reason: ReasonTotalTooLarge}
		}
		if total > ratioFloor && total/uint64(limits.MaxRatio) > uint64(archiveSize) {
			return &ArchiveError{Reason: ReasonRatio}
		}
		if _, err := c.checkSpace(filepath.Dir(destDir), plan.size); err != nil {
			return err
		}
		if err := writeEntryFromReader(ctx, root, plan, tarContentReader{reader}, buf); err != nil {
			var refused *ArchiveError
			if errors.As(err, &refused) {
				refused.Entry = header.Name
				return refused
			}
			return fmt.Errorf("unpack the archive entry %q: %w", header.Name, err)
		}
	}
}

// tarContentReader turns damaged compressed content into the same content
// mismatch that the ZIP reader reports.
type tarContentReader struct {
	reader io.Reader
}

func (r tarContentReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	if errors.Is(err, gzip.ErrChecksum) || errors.Is(err, io.ErrUnexpectedEOF) {
		return n, io.ErrUnexpectedEOF
	}
	return n, err
}
