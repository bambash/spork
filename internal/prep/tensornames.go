package prep

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/bambash/spork/internal/api/apitypes"
)

const (
	// maxTensorHeader is the longest header of one weights file that prep reads. The
	// header of a large shard takes some hundred kilobytes.
	maxTensorHeader = 16 << 20
	// maxTensorHeaders is the most header bytes that prep reads for one checkpoint. It counts
	// the header text, not the 8-byte length that starts each file.
	maxTensorHeaders = 64 << 20
)

// errHeaderNotJudged is the error of a weights file whose header prep does not read. It
// names no file, because the log must show no folder.
var errHeaderNotJudged = errors.New("the header of a weights file cannot be judged")

// errNotRegularWeights is the error of a weights file that is not a regular file.
var errNotRegularWeights = errors.New("weights file is not a regular file")

// openWeight opens a weights file for its header and returns the size of the file. It
// follows a link, as a model cache needs.
func openWeight(path string) (io.ReadCloser, int64, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, 0, fmt.Errorf("stat weights file: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return nil, 0, errNotRegularWeights
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, fmt.Errorf("open weights file: %w", err)
	}
	return f, fi.Size(), nil
}

// holdsTensor reports whether the header of a safetensors file holds a tensor whose name
// starts with prefix. The header is the 8-byte little-endian length and the JSON object that
// it counts. The reader stops at the end of the header, and the length comes out of budget.
// A header that prep cannot read, or that is above a limit, returns errHeaderNotJudged: the
// check does not refuse what it cannot judge.
func holdsTensor(r io.Reader, size int64, prefix string, budget *int64) (bool, error) {
	var lenBuf [8]byte
	if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
		return false, errHeaderNotJudged
	}
	// The length is compared as uint64 before any conversion, so no value wraps.
	n := binary.LittleEndian.Uint64(lenBuf[:])
	if n == 0 || n > maxTensorHeader || n > uint64(*budget) || size < 8 || n > uint64(size-8) {
		return false, errHeaderNotJudged
	}
	*budget -= int64(n)
	dec := json.NewDecoder(io.LimitReader(r, int64(n)))
	if !expectDelim(dec, '{') {
		return false, errHeaderNotJudged
	}
	// The whole header is read before a hit counts. A header that is damaged after the
	// prefixed name is not judged, as one that is damaged before it is not.
	hit := false
	for dec.More() {
		tok, err := dec.Token()
		key, ok := tok.(string)
		if err != nil || !ok {
			return false, errHeaderNotJudged
		}
		if strings.HasPrefix(key, prefix) {
			hit = true
		}
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return false, errHeaderNotJudged
		}
	}
	if !expectDelim(dec, '}') {
		return false, errHeaderNotJudged
	}
	return hit, nil
}

// expectDelim reads the next token and reports whether it is the delimiter want.
func expectDelim(dec *json.Decoder, want json.Delim) bool {
	tok, err := dec.Token()
	d, ok := tok.(json.Delim)
	return err == nil && ok && d == want
}

// weights returns the names of the weights files of the checkpoint, relative to the folder:
// the numbered shards, and the other files whose name ends in .safetensors. The top folder
// and tensors/ both count. Each list is sorted, because a folder gives no order.
func (f *sourceFolder) weights() (shards, others []string, err error) {
	sub, err := f.tensorsFolder()
	if err != nil {
		return nil, nil, err
	}
	collect := func(prefix string, names folderNames) {
		for _, name := range names.files {
			if !names.isFile[foldName(name, f.fold)] {
				continue
			}
			switch {
			case numberedShard.MatchString(name):
				shards = append(shards, prefix+name)
			case strings.HasSuffix(foldName(name, true), ".safetensors"):
				others = append(others, prefix+name)
			}
		}
	}
	collect("", f.top)
	collect("tensors/", sub)
	slices.Sort(shards)
	slices.Sort(others)
	return shards, others, nil
}

// tensorsFolder returns the names of tensors/. A folder that is not there holds no names. A
// folder that is there and cannot be listed is an error, so the draft-head check does not
// judge the checkpoint: a shard in that folder may hold the draft head. listSub gives no such
// error, because its other callers only need a name to be absent.
func (f *sourceFolder) tensorsFolder() (folderNames, error) {
	dir := filepath.Join(f.dir, "tensors")
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return folderNames{}, nil
	}
	return listFolder(dir, f.fold)
}

// holdsDraftHead reads the header of the weights file rel, a name relative to the folder.
// A file that cannot be opened is not judged. A canceled ctx is returned as its error.
func (f *sourceFolder) holdsDraftHead(ctx context.Context, rel, prefix string, budget *int64) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, fmt.Errorf("check draft head: %w", err)
	}
	r, size, err := f.openFile(filepath.Join(f.dir, filepath.FromSlash(rel)))
	if err != nil {
		return false, errHeaderNotJudged
	}
	defer func() { _ = r.Close() }()
	return holdsTensor(r, size, prefix, budget)
}

// checkDraftHead returns the refusal of a checkpoint whose draft head is in a weights file
// that the converter does not read. The converter takes the tensors of the numbered shards
// only, and it skips the prefixed tensors of any other file (checkpoint_file.py), and then
// _check_complete stops the conversion (checkpoint_qwen35.py, lines 224 to 238).
//
// The other files are read in order, and the shards after them, only when an other file
// holds the prefix. The check passes when no other file holds it, when a shard holds it, and
// when a header cannot be judged. A folder with no other weights file reads no header.
func checkDraftHead(ctx context.Context, f *sourceFolder, prefix string) (string, map[string]any, error) {
	if prefix == "" {
		return "", nil, nil
	}
	shards, others, err := f.weights()
	if err != nil {
		return "", nil, err
	}
	if len(others) == 0 {
		return "", nil, nil
	}
	budget := f.headerBudget
	found := ""
	for _, name := range others {
		hit, err := f.holdsDraftHead(ctx, name, prefix, &budget)
		if errors.Is(err, errHeaderNotJudged) {
			return "", nil, nil
		}
		if err != nil {
			return "", nil, err
		}
		if hit {
			found = name
			break
		}
	}
	if found == "" {
		return "", nil, nil
	}
	for _, name := range shards {
		hit, err := f.holdsDraftHead(ctx, name, prefix, &budget)
		if errors.Is(err, errHeaderNotJudged) {
			return "", nil, nil
		}
		if err != nil {
			return "", nil, err
		}
		if hit {
			return "", nil, nil
		}
	}
	return apitypes.CodePrepSourceDraftHeadUnused, map[string]any{"file": safeDetailName(found)}, nil
}

// safeDetailName replaces each character that cannot be printed, and each byte that is not
// UTF-8, with "_". A name of the folder then shows as one line.
func safeDetailName(name string) string {
	var b strings.Builder
	for len(name) > 0 {
		r, size := utf8.DecodeRuneInString(name)
		if r == utf8.RuneError && size == 1 || !unicode.IsPrint(r) {
			b.WriteByte('_')
		} else {
			b.WriteRune(r)
		}
		name = name[size:]
	}
	return b.String()
}
