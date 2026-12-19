package models

import (
	"context"
	"io/fs"
	"path/filepath"
	"testing"
	"time"
)

// lengthMeter returns a meter that counts the length of a file, so a test
// knows the sum on every system.
func lengthMeter(maxFiles int, maxTime time.Duration, now func() time.Time) *SizeMeter {
	m := NewSizeMeter(maxFiles, maxTime, now)
	m.sizeOf = func(_ string, info fs.FileInfo) int64 { return info.Size() }
	return m
}

func TestSizeMeterCountsTheRegularFilesOfAModel(t *testing.T) {
	root, other := t.TempDir(), t.TempDir()
	a, b := filepath.Join(root, "tern-9b-00001-of-00002.gguf"), filepath.Join(root, "tern-9b-00002-of-00002.gguf")
	write(t, a, "12345")
	write(t, b, "1234567")
	m := lengthMeter(SizeMaxFiles, time.Hour, nil)
	bytes, partial := m.Files(context.Background(), []string{a, b, filepath.Join(root, "gone.gguf")})
	if bytes != 12 || partial {
		t.Errorf("Files = %d, %t, want 12 bytes and a whole count", bytes, partial)
	}

	write(t, filepath.Join(other, "secret.gguf"), "secret-secret")
	link := filepath.Join(root, "linked.gguf")
	symlinkOrSkip(t, filepath.Join(other, "secret.gguf"), link)
	if bytes, _ := m.Files(context.Background(), []string{link}); bytes != 0 {
		t.Errorf("a link counted %d bytes, want 0", bytes)
	}
}

func TestSizeMeterWalksAFolderWithoutLinks(t *testing.T) {
	root, other := t.TempDir(), t.TempDir()
	dir := filepath.Join(root, "heron-7b")
	write(t, filepath.Join(dir, "config.json"), "{}")
	write(t, filepath.Join(dir, "shards", "w.safetensors"), "weights")
	write(t, filepath.Join(other, "big.safetensors"), string(make([]byte, 1000)))
	symlinkOrSkip(t, filepath.Join(other, "big.safetensors"), filepath.Join(dir, "linked.safetensors"))
	symlinkOrSkip(t, other, filepath.Join(dir, "linked"))

	bytes, partial := lengthMeter(SizeMaxFiles, time.Hour, nil).Folder(context.Background(), dir)
	if bytes != 9 || partial {
		t.Errorf("Folder = %d, %t, want the 9 bytes of the two plain files", bytes, partial)
	}
	if bytes, _ := lengthMeter(SizeMaxFiles, time.Hour, nil).Folder(context.Background(), filepath.Join(dir, "linked")); bytes != 0 {
		t.Errorf("a folder that is a link counted %d bytes, want 0", bytes)
	}
}

func TestSizeMeterStopsAtTheFileLimit(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.safetensors", "b.safetensors", "c.safetensors"} {
		write(t, filepath.Join(dir, name), "1234")
	}
	m := lengthMeter(2, time.Hour, nil)
	bytes, partial := m.Folder(context.Background(), dir)
	if bytes != 8 || !partial {
		t.Errorf("Folder = %d, %t, want 8 bytes and a lower bound", bytes, partial)
	}
	if bytes, partial := m.Files(context.Background(), []string{filepath.Join(dir, "a.safetensors")}); bytes != 0 || !partial {
		t.Errorf("Files after the limit = %d, %t, want nothing and a lower bound", bytes, partial)
	}
}

func TestSizeMeterStopsAtTheTimeLimit(t *testing.T) {
	dir := t.TempDir()
	var paths []string
	for _, name := range []string{"a.gguf", "b.gguf", "c.gguf", "d.gguf"} {
		write(t, filepath.Join(dir, name), "1234")
		paths = append(paths, filepath.Join(dir, name))
	}
	base := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	calls := 0
	// Each look at the clock is one second later. The deadline is 3 seconds
	// after the first look.
	now := func() time.Time {
		calls++
		return base.Add(time.Duration(calls) * time.Second)
	}
	bytes, partial := lengthMeter(SizeMaxFiles, 2*time.Second, now).Files(context.Background(), paths)
	if !partial || bytes >= 16 {
		t.Errorf("Files = %d, %t, want fewer than all bytes and a lower bound", bytes, partial)
	}
}

func TestSizeMeterStopsWhenTheContextEnds(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "a.gguf"), "1234")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if bytes, partial := lengthMeter(SizeMaxFiles, time.Hour, nil).Files(ctx, []string{filepath.Join(dir, "a.gguf")}); bytes != 0 || !partial {
		t.Errorf("Files = %d, %t, want nothing and a lower bound", bytes, partial)
	}
}
