package prep

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/bambash/spork/internal/models/basaltpack"
)

var (
	// ErrIncomplete means that the pack lacks a part, or a part is cut short.
	ErrIncomplete = errors.New("prep: the pack is not complete")
	// ErrHashMismatch means that a section does not match its stated hash.
	ErrHashMismatch = errors.New("prep: a section does not match its hash")
	// ErrNoMeta means that the pack has no meta section.
	ErrNoMeta = errors.New("prep: the pack has no meta section")
)

// hashChunk is the size of the reads that Verify makes.
const hashChunk = 4 << 20

// Verify reads the pack whose first part is path. It requires every part, a meta
// section, and a SHA-256 of every section that matches the table. onBytes receives
// the bytes hashed so far and the total. It stops with the error of ctx when ctx
// ends. A wrong hash wraps ErrHashMismatch and names the section.
func Verify(ctx context.Context, path string, onBytes func(done, total int64)) (*basaltpack.Info, error) {
	info, err := basaltpack.Read(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("read the pack: %w", err)
	}
	if !info.Complete() {
		return nil, ErrIncomplete
	}
	if _, ok := info.Section("meta"); !ok {
		return nil, ErrNoMeta
	}
	var total int64
	for _, s := range info.Sections {
		total += s.Bytes
	}
	if onBytes == nil {
		onBytes = func(int64, int64) {}
	}
	onBytes(0, total)

	var done int64
	buf := make([]byte, hashChunk)
	for _, s := range info.Sections {
		if s.Bytes == 0 {
			continue
		}
		if s.SHA256 == [32]byte{} {
			return nil, fmt.Errorf("%w: section %q has no hash", ErrHashMismatch, s.Name)
		}
		if s.Part < 0 || s.Part >= len(info.Parts) || info.Parts[s.Part].Path == "" {
			return nil, fmt.Errorf("%w: section %q is in a part that has no file", ErrIncomplete, s.Name)
		}
		got, err := hashSection(ctx, info.Parts[s.Part].Path, s, buf, func(n int64) {
			done += n
			onBytes(done, total)
		})
		if err != nil {
			return nil, err
		}
		if got != s.SHA256 {
			return nil, fmt.Errorf("%w: section %q", ErrHashMismatch, s.Name)
		}
	}
	onBytes(done, total)
	if info.Meta != nil {
		info.Meta.Raw = nil
	}
	return info, nil
}

// hashSection returns the SHA-256 of one section of the file at path. progress
// receives the number of bytes read after each read.
func hashSection(ctx context.Context, path string, s basaltpack.Section, buf []byte, progress func(n int64)) ([32]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return [32]byte{}, fmt.Errorf("open a part of the pack: %w", err)
	}
	defer f.Close()
	r := io.NewSectionReader(f, s.Offset, s.Bytes)
	h := sha256.New()
	var read int64
	for {
		if err := ctx.Err(); err != nil {
			return [32]byte{}, err
		}
		n, rerr := r.Read(buf)
		if n > 0 {
			h.Write(buf[:n])
			read += int64(n)
			progress(int64(n))
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return [32]byte{}, fmt.Errorf("read section %q: %w", s.Name, rerr)
		}
	}
	if read != s.Bytes {
		return [32]byte{}, fmt.Errorf("%w: section %q is cut short", ErrIncomplete, s.Name)
	}
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out, nil
}
