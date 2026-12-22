package fetch

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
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
	stream := &streamReader{
		ctx:    ctx,
		reader: compressed,
		left:   maxStreamBytes(info.Size(), limits),
	}
	reader := tar.NewReader(stream)
	return c.writeArchiveStream(destDir, 0, func(root *os.Root) error {
		if err := c.writeTarEntries(ctx, root, reader, destDir, info.Size(), limits); err != nil {
			return err
		}
		if _, err := io.Copy(io.Discard, stream); err != nil {
			var refused *ArchiveError
			if errors.As(err, &refused) {
				return refused
			}
			if errors.Is(err, gzip.ErrChecksum) || errors.Is(err, io.ErrUnexpectedEOF) {
				return &ArchiveError{Reason: ReasonContentMismatch}
			}
			return fmt.Errorf("read the tar.gz trailer: %w", err)
		}
		return nil
	})
}

// streamReader bounds the bytes of the decompressed stream of a tar.gz
// archive. The stream holds headers, padding and data after the end of the
// archive besides the files, and the entry limits do not count any of that.
// It also ends the read when ctx ends.
type streamReader struct {
	ctx    context.Context
	reader io.Reader
	// left is the number of bytes that the reader may still return.
	left int64
}

// Read returns at most the bytes that are left. When none is left, it
// returns a ratio refusal, so a stream of zeros after the archive ends
// the extraction.
func (s *streamReader) Read(p []byte) (int, error) {
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	if s.left <= 0 {
		return 0, &ArchiveError{Reason: ReasonRatio}
	}
	if int64(len(p)) > s.left {
		p = p[:s.left]
	}
	n, err := s.reader.Read(p)
	s.left -= int64(n)
	return n, err
}

// The overhead of the tar stream that the entry limits do not count: a
// 512-byte header, up to 511 bytes of padding and room for a PAX header for
// each allowed entry, and 1 MiB for the end marker and any trailer.
const (
	perEntryStreamBytes = 2048
	trailerStreamBytes  = 1 << 20
	// maxStreamEntries keeps the overhead product within int64. A larger
	// entry limit only loosens the bound, and no archive needs that room.
	maxStreamEntries = 1 << 32
)

// maxStreamBytes returns the most bytes that the decompressed stream of an
// archive of archiveSize bytes may hold. The files of the archive may total
// at most limits.MaxTotalBytes, and at most max(ratioFloor, archiveSize *
// limits.MaxRatio), as writeTarEntries enforces. The result adds the tar
// overhead to that. The limits must have their defaults, so MaxRatio is
// positive.
func maxStreamBytes(archiveSize int64, limits Limits) int64 {
	content := limits.MaxTotalBytes
	// archiveSize*MaxRatio can overflow. When archiveSize is more than
	// content/MaxRatio, the ratio rule allows at least content, so the total
	// stays as it is.
	if archiveSize <= content/limits.MaxRatio {
		content = min(content, max(int64(ratioFloor), archiveSize*limits.MaxRatio))
	}
	entries := min(int64(limits.MaxEntries), maxStreamEntries)
	overhead := trailerStreamBytes + entries*perEntryStreamBytes
	if content > math.MaxInt64-overhead {
		return math.MaxInt64
	}
	return content + overhead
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

	entries := 0
	var total uint64
	buf := make([]byte, copyBuffer)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			var refused *ArchiveError
			if errors.As(err, &refused) {
				return refused
			}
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
		if dir {
			if err := writeEntries(ctx, root, []entryPlan{plan}, buf); err != nil {
				return err
			}
			continue
		}
		plan.open = func() (io.ReadCloser, error) {
			return io.NopCloser(tarContentReader{reader}), nil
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
		if err := writeEntries(ctx, root, []entryPlan{plan}, buf); err != nil {
			return err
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
	var refused *ArchiveError
	if errors.As(err, &refused) {
		return n, err
	}
	if errors.Is(err, gzip.ErrChecksum) || errors.Is(err, io.ErrUnexpectedEOF) {
		return n, io.ErrUnexpectedEOF
	}
	return n, err
}
