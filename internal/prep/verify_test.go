package prep

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

// testSections returns two sections of the pack and their total size.
func testSections() ([]testSection, int64) {
	layer := make([]byte, 10000)
	for i := range layer {
		layer[i] = byte(i)
	}
	tok := []byte("tokenizer data")
	return []testSection{{Name: "layers/0", Data: layer}, {Name: "tokenizer", Data: tok}}, int64(len(layer) + len(tok) + len(`{"name":"Example"}`))
}

func TestVerifyAcceptsAGoodPack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Example-7B.basalt")
	secs, _ := testSections()
	writeTestPack(t, path, secs, packOpts{})
	info, err := Verify(context.Background(), path, nil)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if info == nil || !info.Complete() {
		t.Fatalf("Verify returned an incomplete pack: %+v", info)
	}
	if info.Meta != nil && info.Meta.Raw != nil {
		t.Errorf("Verify kept the raw meta section")
	}
}

func TestVerifyNamesTheSectionWithAWrongHash(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Example-7B.basalt")
	secs, _ := testSections()
	writeTestPack(t, path, secs, packOpts{BadHashSection: "layers/0"})
	_, err := Verify(context.Background(), path, nil)
	if !errors.Is(err, ErrHashMismatch) {
		t.Fatalf("Verify error = %v, want ErrHashMismatch", err)
	}
	if !strings.Contains(err.Error(), "layers/0") {
		t.Errorf("the error %q does not name the section", err)
	}
}

func TestVerifyRefusesAnIncompletePack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Example-7B.basalt")
	secs, _ := testSections()
	writeTestPack(t, path, secs, packOpts{Truncate: firstSection + 4096})
	_, err := Verify(context.Background(), path, nil)
	if !errors.Is(err, ErrIncomplete) {
		t.Fatalf("Verify error = %v, want ErrIncomplete", err)
	}
}

func TestVerifyRefusesAPackWithoutMeta(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Example-7B.basalt")
	secs, _ := testSections()
	writeTestPack(t, path, secs, packOpts{NoMeta: true})
	_, err := Verify(context.Background(), path, nil)
	if !errors.Is(err, ErrNoMeta) {
		t.Fatalf("Verify error = %v, want ErrNoMeta", err)
	}
}

func TestVerifyRefusesAZeroHash(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Example-7B.basalt")
	secs, _ := testSections()
	writeTestPack(t, path, secs, packOpts{ZeroHashSection: "tokenizer"})
	_, err := Verify(context.Background(), path, nil)
	if !errors.Is(err, ErrHashMismatch) {
		t.Fatalf("Verify error = %v, want ErrHashMismatch", err)
	}
}

func TestVerifyReportsProgress(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Example-7B.basalt")
	secs, total := testSections()
	writeTestPack(t, path, secs, packOpts{})
	var calls [][2]int64
	_, err := Verify(context.Background(), path, func(done, total int64) {
		calls = append(calls, [2]int64{done, total})
	})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if len(calls) == 0 {
		t.Fatal("Verify reported no progress")
	}
	last := calls[len(calls)-1]
	if last[0] != total || last[1] != total {
		t.Errorf("last progress = %v, want done and total %d", last, total)
	}
	for i := 1; i < len(calls); i++ {
		if calls[i][0] < calls[i-1][0] {
			t.Errorf("progress went back at call %d: %v", i, calls[i])
		}
	}
}

func TestVerifyStopsWhenTheContextEnds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Example-7B.basalt")
	secs, _ := testSections()
	writeTestPack(t, path, secs, packOpts{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Verify(ctx, path, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Verify error = %v, want context.Canceled", err)
	}
}
