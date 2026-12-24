package prep

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

// safetensorsFile returns an invented weights file: the 8-byte length of the header, the
// header text, and data bytes that follow the header. The header is not checked here, so
// a test can write a damaged one.
func safetensorsFile(header string, data int) []byte {
	var out bytes.Buffer
	var lenBuf [8]byte
	binary.LittleEndian.PutUint64(lenBuf[:], uint64(len(header)))
	out.Write(lenBuf[:])
	out.WriteString(header)
	out.Write(make([]byte, data))
	return out.Bytes()
}

// tensorHeader returns the header text of a file with one F32 tensor for each name.
func tensorHeader(names ...string) string {
	var out bytes.Buffer
	out.WriteString("{")
	for i, name := range names {
		if i > 0 {
			out.WriteString(",")
		}
		out.WriteString(`"` + name + `":{"dtype":"F32","shape":[1],"data_offsets":[0,4]}`)
	}
	out.WriteString("}")
	return out.String()
}

// failPastReader reads from r, and fails the test when a read goes past limit bytes.
type failPastReader struct {
	t    *testing.T
	r    io.Reader
	left int
}

func (f *failPastReader) Read(p []byte) (int, error) {
	if f.left <= 0 {
		f.t.Errorf("the reader went past the header")
		return 0, errors.New("read past the header")
	}
	if len(p) > f.left {
		p = p[:f.left]
	}
	n, err := f.r.Read(p)
	f.left -= n
	return n, err
}

func TestHoldsTensor(t *testing.T) {
	const prefix = "mtp."
	tests := []struct {
		name   string
		header string
		prefix string
		want   bool
		judged bool
		budget int64
	}{
		{name: "a tensor with the prefix", header: tensorHeader("lm_head.weight", "mtp.norm.weight"), prefix: prefix, want: true, judged: true, budget: 1 << 20},
		{name: "no tensor with the prefix", header: tensorHeader("lm_head.weight", "model.visual.x"), prefix: prefix, judged: true, budget: 1 << 20},
		{name: "the prefix in the metadata only", header: `{"__metadata__":{"note":"mtp.x"},"lm_head.weight":{"dtype":"F32","shape":[1],"data_offsets":[0,4]}}`, prefix: prefix, judged: true, budget: 1 << 20},
		{name: "an empty object", header: "{}", prefix: prefix, judged: true, budget: 1 << 20},
		{name: "a text that is not an object", header: `["mtp.x"]`, prefix: prefix, budget: 1 << 20},
		{name: "a string", header: `"mtp."`, prefix: prefix, budget: 1 << 20},
		{name: "a damaged header", header: `{"lm_head.weight":`, prefix: prefix, budget: 1 << 20},
		{name: "a damaged header after the prefixed name", header: `{"mtp.norm.weight":`, prefix: prefix, budget: 1 << 20},
		{name: "a header that is not JSON", header: "not json at all", prefix: prefix, budget: 1 << 20},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := safetensorsFile(tt.header, 4)
			budget := tt.budget
			got, err := holdsTensor(bytes.NewReader(data), int64(len(data)), tt.prefix, &budget)
			if !tt.judged {
				if !errors.Is(err, errHeaderNotJudged) || got {
					t.Errorf("holdsTensor = (%v, %v), want the header not judged", got, err)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Errorf("holdsTensor = (%v, %v), want (%v, nil)", got, err, tt.want)
			}
		})
	}
}

// TestHoldsTensorRefusesToJudgeAHeaderAboveALimit checks that a length that is zero, above
// the limit, above the file, or above the budget is not judged. The cases with a whole header
// hold a tensor with the prefix, so only the limit keeps the result from being a hit.
func TestHoldsTensorRefusesToJudgeAHeaderAboveALimit(t *testing.T) {
	header := tensorHeader("mtp.norm.weight", "lm_head.weight")
	whole := safetensorsFile(header, 4)
	length := func(n uint64) []byte {
		var b [8]byte
		binary.LittleEndian.PutUint64(b[:], n)
		return b[:]
	}
	tests := []struct {
		name   string
		data   []byte
		size   int64
		budget int64
	}{
		{name: "zero", data: length(0), size: 1 << 20, budget: 1 << 20},
		{name: "above the limit", data: length(maxTensorHeader + 1), size: maxTensorHeader + 100, budget: maxTensorHeaders},
		{name: "above the file", data: whole, size: int64(len(header)) + 7, budget: 1 << 20},
		{name: "above the budget", data: whole, size: int64(len(whole)), budget: int64(len(header)) - 1},
		{name: "a length with the top bit set", data: length(1 << 63), size: 1 << 20, budget: maxTensorHeaders},
		{name: "a file shorter than its length", data: length(4), size: 4, budget: 1 << 20},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			budget := tt.budget
			got, err := holdsTensor(bytes.NewReader(tt.data), tt.size, "mtp.", &budget)
			if !errors.Is(err, errHeaderNotJudged) || got {
				t.Errorf("holdsTensor = (%v, %v), want the header not judged", got, err)
			}
			if budget != tt.budget {
				t.Errorf("budget = %d, want %d: a header that is not read spends none", budget, tt.budget)
			}
		})
	}
}

// TestHoldsTensorReadsOnlyItsHeader checks that the reader stops at the end of the header:
// the data after it is not read, even when the tensor is the first name of the header.
func TestHoldsTensorReadsOnlyItsHeader(t *testing.T) {
	header := tensorHeader("mtp.norm.weight", "lm_head.weight")
	data := safetensorsFile(header, 1<<16)
	budget := int64(maxTensorHeaders)
	r := &failPastReader{t: t, r: bytes.NewReader(data), left: 8 + len(header)}
	got, err := holdsTensor(r, int64(len(data)), "mtp.", &budget)
	if err != nil || !got {
		t.Errorf("holdsTensor = (%v, %v), want a hit", got, err)
	}
	if spent := int64(maxTensorHeaders) - budget; spent != int64(len(header)) {
		t.Errorf("the budget spent %d bytes, want the %d of the header", spent, len(header))
	}

	// A header without the prefix is read to its end, and no further.
	header = tensorHeader("lm_head.weight")
	data = safetensorsFile(header, 1<<16)
	budget = int64(maxTensorHeaders)
	r = &failPastReader{t: t, r: bytes.NewReader(data), left: 8 + len(header)}
	if got, err := holdsTensor(r, int64(len(data)), "mtp.", &budget); err != nil || got {
		t.Errorf("holdsTensor = (%v, %v), want no hit and no error", got, err)
	}
}

// writeWeights writes the named files of a folder. A name that ends in "/" is a folder, and
// a file gets the bytes of the header text.
func writeWeights(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, header := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, safetensorsFile(header, 4), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// TestWeightsListsTheShardsAndTheOtherFiles checks which names are shards, which are other
// weights files, and which are not weights files at all.
func TestWeightsListsTheShardsAndTheOtherFiles(t *testing.T) {
	dir := writeSourceFolder(t,
		"model-00001-of-00002.safetensors",
		"tensors/model-00002-of-00002.safetensors",
		"model-auxiliary.safetensors",
		"tensors/model-auxiliary.safetensors",
		"Model-00003-of-00003.safetensors",
		"notes.txt",
		"folder.safetensors/",
	)
	f, err := openSourceFolder(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	shards, others, err := f.weights()
	if err != nil {
		t.Fatal(err)
	}
	wantShards := []string{"model-00001-of-00002.safetensors", "tensors/model-00002-of-00002.safetensors"}
	wantOthers := []string{"Model-00003-of-00003.safetensors", "model-auxiliary.safetensors", "tensors/model-auxiliary.safetensors"}
	if !reflect.DeepEqual(shards, wantShards) {
		t.Errorf("shards = %v, want %v", shards, wantShards)
	}
	if !slices.Equal(others, wantOthers) {
		t.Errorf("others = %v, want %v: the converter matches the shard pattern with case, and a folder is no file", others, wantOthers)
	}
}

// TestSafeDetailNameShowsOneLine checks that a name of the folder with a character that
// cannot be printed, or a byte that is not UTF-8, shows with "_" in its place.
func TestSafeDetailNameShowsOneLine(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{name: "plain", in: "model-auxiliary.safetensors", want: "model-auxiliary.safetensors"},
		{name: "a space and a letter with an accent", in: "é x.safetensors", want: "é x.safetensors"},
		{name: "a tab", in: "a\tb.safetensors", want: "a_b.safetensors"},
		{name: "a control character", in: "a\x1bb", want: "a_b"},
		{name: "a byte that is not UTF-8", in: "a\xffb", want: "a_b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := safeDetailName(tt.in); got != tt.want {
				t.Errorf("safeDetailName(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// TestDraftHeadRefusalNamesNoFolderOfTheMachine checks that the name in the detail is the
// name of the file in the folder, and never the path of the folder.
func TestDraftHeadRefusalNamesNoFolderOfTheMachine(t *testing.T) {
	dir := writeSourceFolder(t, "model-00001-of-00001.safetensors", "tokenizer.json", "tokenizer_config.json")
	writeWeights(t, dir, map[string]string{
		"model-00001-of-00001.safetensors": tensorHeader("lm_head.weight"),
		"tensors/x.safetensors":            tensorHeader("mtp.norm.weight"),
	})
	f, err := openSourceFolder(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	code, detail, err := checkDraftHead(context.Background(), f, "mtp.")
	if err != nil {
		t.Fatal(err)
	}
	if code == "" || detail["file"] != "tensors/x.safetensors" {
		t.Fatalf("checkDraftHead = (%q, %v), want the refusal of tensors/x.safetensors", code, detail)
	}
	if bytes.Contains([]byte(detail["file"].(string)), []byte(dir)) {
		t.Errorf("the detail holds the folder %q", dir)
	}
}

// TestDraftHeadCheckReadsNoHeaderWithoutAnotherFile checks that a normal checkpoint, with
// only its numbered shards, reads no header and opens no file.
func TestDraftHeadCheckReadsNoHeaderWithoutAnotherFile(t *testing.T) {
	dir := writeSourceFolder(t, "model-00001-of-00002.safetensors", "tensors/model-00002-of-00002.safetensors", "tokenizer.json")
	f, err := openSourceFolder(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	f.openFile = func(string) (io.ReadCloser, int64, error) {
		t.Errorf("a header was opened in a checkpoint with no other weights file")
		return nil, 0, errors.New("not opened")
	}
	code, detail, err := checkPinned(context.Background(), f, mustRecipe(t, "checkpoint-qwen35").Pinned, checkpointConfig{})
	if code != "" || detail != nil || err != nil {
		t.Errorf("checkPinned = (%q, %v, %v), want a pass", code, detail, err)
	}
}

// TestDraftHeadCheckStopsWhenItIsCanceled checks that a canceled context is an error, so
// the caller does not refuse the checkpoint for it.
func TestDraftHeadCheckStopsWhenItIsCanceled(t *testing.T) {
	dir := writeSourceFolder(t, "model-00001-of-00001.safetensors", "model-auxiliary.safetensors")
	writeWeights(t, dir, map[string]string{
		"model-00001-of-00001.safetensors": tensorHeader("lm_head.weight"),
		"model-auxiliary.safetensors":      tensorHeader("mtp.norm.weight"),
	})
	f, err := openSourceFolder(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	code, _, err := checkDraftHead(ctx, f, "mtp.")
	if !errors.Is(err, context.Canceled) || code != "" {
		t.Errorf("checkDraftHead = (%q, %v), want the cancellation and no refusal", code, err)
	}
}

// TestDraftHeadRefusalShowsAnUnprintableNameAsOneLine checks the name in the detail of a
// refusal that holds a tab. The folder is made in memory, because a file system may not
// allow such a name, so the test runs on every system.
func TestDraftHeadRefusalShowsAnUnprintableNameAsOneLine(t *testing.T) {
	const shard, other = "model-00001-of-00001.safetensors", "a\tb.safetensors"
	headers := map[string]string{
		shard: tensorHeader("lm_head.weight"),
		other: tensorHeader("mtp.norm.weight"),
	}
	f := &sourceFolder{
		dir:          t.TempDir(),
		top:          folderNames{files: []string{shard, other}, isFile: map[string]bool{shard: true, other: true}},
		sub:          map[string]folderNames{},
		headerBudget: maxTensorHeaders,
		openFile: func(path string) (io.ReadCloser, int64, error) {
			data := safetensorsFile(headers[filepath.Base(path)], 4)
			return io.NopCloser(bytes.NewReader(data)), int64(len(data)), nil
		},
	}
	code, detail, err := checkDraftHead(context.Background(), f, "mtp.")
	if err != nil || code != apitypes.CodePrepSourceDraftHeadUnused {
		t.Fatalf("checkDraftHead = (%q, %v, %v), want the refusal", code, detail, err)
	}
	if want := "a_b.safetensors"; detail["file"] != want {
		t.Errorf("file = %q, want %q", detail["file"], want)
	}
}

// TestDraftHeadStaysUnjudgedWhenTheTensorsFolderCannotBeListed checks that a tensors/ entry
// that exists and cannot be listed is not read as an empty folder. A shard there may hold the
// draft head, so the check passes instead of refusing the side file.
func TestDraftHeadStaysUnjudgedWhenTheTensorsFolderCannotBeListed(t *testing.T) {
	dir := writeSourceFolder(t, "model-00001-of-00001.safetensors", "model-auxiliary.safetensors")
	writeWeights(t, dir, map[string]string{
		"model-00001-of-00001.safetensors": tensorHeader("mtp.norm.weight"),
		"model-auxiliary.safetensors":      tensorHeader("mtp.norm.weight"),
	})
	// A file where the folder should be: the entry exists, and it cannot be listed.
	writeFile(t, filepath.Join(dir, "tensors"), "not a folder")
	f, err := openSourceFolder(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	code, detail, err := checkDraftHead(context.Background(), f, "mtp.")
	if code != "" || detail != nil || err == nil {
		t.Errorf("checkDraftHead = (%q, %v, %v), want no refusal and an error that stops the judgment", code, detail, err)
	}
}

// TestDraftHeadPassesWhenTheBudgetRunsOutBetweenShards checks that a shard which the budget
// does not cover is not read, so the check passes. Without the budget the shard holds no
// draft head, and the side file would be refused.
func TestDraftHeadPassesWhenTheBudgetRunsOutBetweenShards(t *testing.T) {
	first, second := tensorHeader("lm_head.weight"), tensorHeader("model.layers.weight")
	side := tensorHeader("mtp.norm.weight")
	dir := writeSourceFolder(t, "model-00001-of-00002.safetensors", "model-00002-of-00002.safetensors", "model-auxiliary.safetensors")
	writeWeights(t, dir, map[string]string{
		"model-00001-of-00002.safetensors": first,
		"model-00002-of-00002.safetensors": second,
		"model-auxiliary.safetensors":      side,
	})
	f, err := openSourceFolder(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	// The side file and the first shard fit; the second shard does not.
	f.headerBudget = int64(len(side) + len(first) + len(second) - 1)
	code, detail, err := checkDraftHead(context.Background(), f, "mtp.")
	if code != "" || detail != nil || err != nil {
		t.Errorf("checkDraftHead = (%q, %v, %v), want a pass: the second shard is not judged", code, detail, err)
	}
}

// TestDraftHeadPassesWithOneUnreadableShard checks that one shard whose header cannot be read,
// or which cannot be opened, is not judged, even when another shard reads well and holds no
// draft head.
func TestDraftHeadPassesWithOneUnreadableShard(t *testing.T) {
	tests := []struct {
		name string
		// damaged is the header of the first shard, which is written as it is.
		damaged string
		// unopened, when true, makes the first shard fail to open, and writes a valid header.
		unopened bool
	}{
		{name: "a damaged header", damaged: `{"lm_head.weight":`},
		{name: "a shard that cannot be opened", damaged: tensorHeader("lm_head.weight"), unopened: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeSourceFolder(t, "model-00001-of-00002.safetensors", "model-00002-of-00002.safetensors", "model-auxiliary.safetensors")
			writeWeights(t, dir, map[string]string{
				"model-00001-of-00002.safetensors": tt.damaged,
				"model-00002-of-00002.safetensors": tensorHeader("model.layers.weight"),
				"model-auxiliary.safetensors":      tensorHeader("mtp.norm.weight"),
			})
			f, err := openSourceFolder(dir, false)
			if err != nil {
				t.Fatal(err)
			}
			if tt.unopened {
				open := f.openFile
				f.openFile = func(path string) (io.ReadCloser, int64, error) {
					if filepath.Base(path) == "model-00001-of-00002.safetensors" {
						return nil, 0, errors.New("cannot open")
					}
					return open(path)
				}
			}
			code, detail, err := checkDraftHead(context.Background(), f, "mtp.")
			if code != "" || detail != nil || err != nil {
				t.Errorf("checkDraftHead = (%q, %v, %v), want a pass: the first shard is not judged", code, detail, err)
			}
		})
	}
}
