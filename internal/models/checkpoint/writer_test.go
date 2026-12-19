package checkpoint

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// testTensor describes one tensor of a test file.
type testTensor struct {
	name  string
	dtype string
	shape []int64
}

// elements returns the number of elements of the tensor.
func (t testTensor) elements() int64 {
	n := int64(1)
	for _, dim := range t.shape {
		n *= dim
	}
	return n
}

// weightFile builds the bytes of a safetensors file: the header for the
// tensors in order, padded with spaces as writers do it, and zero bytes in
// place of the data. The tests build every weight file from it, so no test
// needs a real model.
func weightFile(metadata map[string]string, tensors ...testTensor) []byte {
	var entries []string
	if metadata != nil {
		entries = append(entries, `"__metadata__":`+mustJSON(metadata))
	}
	offset := int64(0)
	for _, t := range tensors {
		size := t.elements() * int64(dtypeBytes(t.dtype))
		shape := t.shape
		if shape == nil {
			shape = []int64{}
		}
		entries = append(entries, fmt.Sprintf(`%s:{"dtype":%s,"shape":%s,"data_offsets":[%d,%d]}`,
			mustJSON(t.name), mustJSON(t.dtype), mustJSON(shape), offset, offset+size))
		offset += size
	}
	header := "{" + strings.Join(entries, ",") + "}"
	header += strings.Repeat(" ", (8-len(header)%8)%8)
	return rawWeightFile(header, int(offset))
}

// rawWeightFile builds a safetensors file from the text of its header and
// the size of its data. A test uses it for a header that no writer makes.
func rawWeightFile(header string, dataBytes int) []byte {
	out := binary.LittleEndian.AppendUint64(nil, uint64(len(header)))
	out = append(out, header...)
	return append(out, make([]byte, dataBytes)...)
}

// withLength builds the start of a safetensors file that states a header of
// the given length and holds only the text.
func withLength(length uint64, text string) []byte {
	return append(binary.LittleEndian.AppendUint64(nil, length), text...)
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// The tensors of the test model "Tern 9B", in two shards. The sizes are
// invented and small.
func ternShardOne() []testTensor {
	return []testTensor{
		{"model.embed.weight", "BF16", []int64{64, 16}},
		{"model.layers.0.attn.weight", "BF16", []int64{16, 16}},
		{"model.layers.0.norm.weight", "F32", []int64{16}},
	}
}

func ternShardTwo() []testTensor {
	return []testTensor{
		{"model.layers.1.attn.weight", "BF16", []int64{16, 16}},
		{"model.layers.1.norm.weight", "F32", []int64{16}},
		{"model.position_ids", "I64", []int64{1, 8}},
		{"model.scale", "F32", nil},
	}
}

const (
	ternConfig = `{
  "architectures": ["TernForCausalLM"],
  "model_type": "tern",
  "torch_dtype": "bfloat16",
  "max_position_embeddings": 65536,
  "hidden_size": 16,
  "vocab_size": 64
}`
	ternTokenizerConfig = `{
  "added_tokens_decoder": {"0": {"content": "<s>", "special": true}, "1": {"content": "</s>", "special": true}},
  "chat_template": "{% for message in messages %}{{ message.content }}{% endfor %}",
  "model_max_length": 65536,
  "tokenizer_class": "PreTrainedTokenizerFast"
}`
	ternGenerationConfig = `{
  "do_sample": true,
  "temperature": 0.7,
  "top_p": 0.9,
  "top_k": 40,
  "min_p": 0.05,
  "repetition_penalty": 1.1
}`
	ternIndex = `{
  "metadata": {"total_size": 3268},
  "weight_map": {
    "model.embed.weight": "model-00001-of-00002.safetensors",
    "model.layers.0.attn.weight": "model-00001-of-00002.safetensors",
    "model.layers.0.norm.weight": "model-00001-of-00002.safetensors",
    "model.layers.1.attn.weight": "model-00002-of-00002.safetensors",
    "model.layers.1.norm.weight": "model-00002-of-00002.safetensors",
    "model.position_ids": "model-00002-of-00002.safetensors",
    "model.scale": "model-00002-of-00002.safetensors"
  }
}`
)

// ternFolder returns the files of the test checkpoint "Tern 9B".
func ternFolder() map[string][]byte {
	return map[string][]byte{
		"config.json":                      []byte(ternConfig),
		"tokenizer_config.json":            []byte(ternTokenizerConfig),
		"generation_config.json":           []byte(ternGenerationConfig),
		"model.safetensors.index.json":     []byte(ternIndex),
		"model-00001-of-00002.safetensors": weightFile(map[string]string{"format": "pt"}, ternShardOne()...),
		"model-00002-of-00002.safetensors": weightFile(map[string]string{"format": "pt"}, ternShardTwo()...),
		"tokenizer.json":                   []byte(`{"version": "1.0"}`),
	}
}

// writeFolder writes named files into a new temporary folder and returns the
// folder.
func writeFolder(t testing.TB, files map[string][]byte) string {
	t.Helper()
	dir := t.TempDir()
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatalf("write the test file: %v", err)
		}
	}
	return dir
}

// allocated returns the number of heap bytes that f allocates.
func allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}
