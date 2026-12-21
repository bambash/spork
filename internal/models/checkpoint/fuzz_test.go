package checkpoint

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"math"
	"math/big"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// FuzzParseHeader checks that ParseHeader does not panic on any input and
// that every error has one of the kinds of the package. For a header that
// ParseHeader accepts, it counts the tensors again with encoding/json and
// compares. For a file that is cut inside its data, it compares the size that
// the header states. It compares every pair of tensors, and ParseHeader must
// report shared bytes when two tensors share a byte, and only then.
func FuzzParseHeader(f *testing.F) {
	f32 := entry("F32", "[1]", "[0,4]")
	valid := weightFile(map[string]string{"format": "pt"}, ternShardOne()...)
	seeds := [][]byte{
		valid,
		weightFile(nil, ternShardTwo()...),
		weightFile(nil),
		valid[:len(valid)-7],
		valid[:lengthBytes+30],
		valid[:5],
		nil,
		rawWeightFile(`{"__metadata__":null,"a":`+entry("F4", "[16]", "[0,8]")+`}`, 8),
		rawWeightFile(`{"\u005f_metadata__":{"k":"t\u00e9xt","n":7},"a":{"dt\u0079pe":"BF16","note":[1,-2.5e3,true,null,{"a":"b"}],"shape":[2,0],"data_offsets":[4,4]}}`, 4),
		rawWeightFile("{\n \"a\" : "+f32+" ,\n \"a\" : "+entry("I8", "[2,2]", "[4,8]")+"\n}   ", 8),
		rawWeightFile(`{"a":`+f32+`,"b":`+f32+`}`, 4),
		rawWeightFile(`{"a":`+entry("F32", "[4294967296,4294967296,16]", "[0,4]")+`}`, 4),
		rawWeightFile(`{"a":`+entry("F32", "[1]", "[0,18446744073709551615]")+`}`, 4),
		rawWeightFile(`{"a":`+entry("F32", "[2]", "[0,8]")+`,"b":`+entry("U8", "[3]", "[8,11]")+`}`, 9),
		rawWeightFile(`{"a":`+entry("F32", "[2]", "[0,8]")+`,"b":`+entry("U8", "[3]", "[8,11]")+`}`, 64),
		rawWeightFile(`{"a":`+entry("F64", "[1152921504606846976]", "[0,9223372036854775808]")+`,"a":`+entry("F64", "[1152921504606846976]", "[0,9223372036854775808]")+`}`, 4),
		rawWeightFile(`{"a":`+entry("U8", "[0]", "[9223372036854775800,9223372036854775800]")+`}`, 4),
		rawWeightFile(u8Header([][2]uint64{{0, 8}, {4, 12}, {100, 104}}), 104),
		rawWeightFile(u8Header([][2]uint64{{8, 16}, {4, 4}, {0, 8}, {12, 12}, {16, 24}}), 24),
		rawWeightFile(u8Header([][2]uint64{{8, 16}, {0, 9}, {30, 40}}), 20),
		rawWeightFile(`{"a":{"dtype":"F32","dtype":"F32","shape":[1.0],"data_offsets":[0,4,8]}}`, 4),
		rawWeightFile(`{"a":`+strings.Repeat("[", maxDepth+2), 0),
		rawWeightFile("{\"bad\xff\xfe\":"+f32+",\"__metadata__\":{\"k\xff\":\"v\xff\\n\"}}", 4),
		withLength(1<<40, "{}"),
		withLength(0, "{}"),
		withLength(3, "{}"),
		[]byte("version https://example.invalid/spec/v1\nsize 123\n"),
	}
	for _, seed := range seeds {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		h, err := parseBytes(data)
		if err != nil {
			checkError(t, err)
		} else {
			checkHeader(t, h, data)
		}
		checkStated(t, h, err, data)
		if errors.Is(err, errOverlap) {
			// The walk read the whole header, so the length is good.
			n, _ := headerLength(bytes.NewReader(data), int64(len(data)))
			if !countByJSON(t, data[lengthBytes:lengthBytes+n]).overlap {
				t.Fatalf("ParseHeader reports shared bytes, no two tensors share one: %v", err)
			}
		}

		// An input that is shorter than the size it is given with must fail
		// in the same typed way, or pass because the data is not read.
		if _, err := ParseHeader(t.Context(), bytes.NewReader(data), int64(len(data))+3); err != nil {
			checkError(t, err)
		}
	})
}

// checkError fails the test when err is not one of the errors that a reader
// of file content can give.
func checkError(t *testing.T, err error) {
	t.Helper()
	kinds := 0
	for _, kind := range []error{ErrNotSafetensors, ErrTruncated, ErrCorrupt} {
		if errors.Is(err, kind) {
			kinds++
		}
	}
	if kinds != 1 || errors.Is(err, ErrNotCheckpoint) {
		t.Fatalf("the error %q has %d of the kinds for file content, want 1", err, kinds)
	}
}

// checkStated fails the test when the size that the header of data states is
// not the one that encoding/json reads. h and err are what ParseHeader gave.
func checkStated(t *testing.T, h *Header, err error, data []byte) {
	t.Helper()
	size := int64(len(data))
	n, lengthErr := headerLength(bytes.NewReader(data), size)
	if lengthErr != nil {
		if h != nil || err == nil || err.Error() != lengthErr.Error() {
			t.Fatalf("headerLength gives %v, ParseHeader gave %v", lengthErr, err)
		}
		return
	}
	walked, stated, walkErr := walkHeader(context.Background(), bytes.NewReader(data), size, n)
	switch {
	case walkErr == nil:
		if err != nil || walked == nil || stated != walked.StatedBytes || stated != h.StatedBytes {
			t.Fatalf("walkHeader states %d bytes without an error, ParseHeader gave %v", stated, err)
		}
	case err == nil || walked != nil || err.Error() != walkErr.Error():
		t.Fatalf("walkHeader gives %v, ParseHeader gave %v", walkErr, err)
	case !errors.Is(walkErr, ErrTruncated) || stated == 0:
		// The size is known only for a file that is cut inside its data. The
		// reader is as long as its size here, so the header is not cut.
		if stated != 0 || errors.Is(walkErr, ErrTruncated) {
			t.Fatalf("walkHeader states %d bytes with the error %v", stated, walkErr)
		}
	default:
		// The header is whole and good, and names data after the end.
		if stated <= size {
			t.Fatalf("walkHeader reports a cut file of %d bytes that states %d bytes", size, stated)
		}
		count := countByJSON(t, data[lengthBytes:lengthBytes+n])
		if want := lengthBytes + n + int64(count.last); stated != want {
			t.Fatalf("a cut file states %d bytes, encoding/json reads %d", stated, want)
		}
		if count.overlap {
			t.Fatal("ParseHeader reports a cut file, two tensors of its header share bytes")
		}
	}
}

// jsonCount is what encoding/json counts in a header.
type jsonCount struct {
	tensors  int64
	overlap  bool                // two tensors share a byte of the data
	last     uint64              // where the data of the tensors ends
	params   map[string]*big.Int // elements by dtype
	metadata map[string]string
}

// checkHeader fails the test when h does not agree with the input, with the
// limits of the reader, or with what encoding/json reads from the header.
func checkHeader(t *testing.T, h *Header, data []byte) {
	t.Helper()
	if h.HeaderBytes < 2 || h.HeaderBytes > maxHeaderBytes || h.DataBytes < 0 || lengthBytes+h.HeaderBytes+h.DataBytes != int64(len(data)) {
		t.Fatalf("HeaderBytes, DataBytes = %d, %d in a file of %d bytes", h.HeaderBytes, h.DataBytes, len(data))
	}
	if h.Tensors < 0 || h.Params < 0 || len(h.ParamsByDType) > maxDTypes {
		t.Fatalf("Tensors, Params = %d, %d with %d dtypes", h.Tensors, h.Params, len(h.ParamsByDType))
	}
	stored := 0
	for key, value := range h.Metadata {
		if len(key) > maxMetadataKeyBytes || len(value) > maxMetadataValueBytes {
			t.Fatalf("a metadata entry has a key of %d and a value of %d bytes", len(key), len(value))
		}
		stored += len(key) + len(value)
	}
	if len(h.Metadata) > maxMetadataEntries || stored > maxMetadataBytes {
		t.Fatalf("Metadata holds %d entries and %d bytes", len(h.Metadata), stored)
	}

	// The second count, with encoding/json.
	count := countByJSON(t, data[lengthBytes:lengthBytes+h.HeaderBytes])
	if count.last > uint64(h.DataBytes) {
		t.Fatalf("ParseHeader accepted data to byte %d with %d bytes of data", count.last, h.DataBytes)
	}
	if want := lengthBytes + h.HeaderBytes + int64(count.last); h.StatedBytes != want {
		t.Fatalf("StatedBytes = %d, encoding/json reads %d", h.StatedBytes, want)
	}
	if count.overlap {
		t.Fatal("ParseHeader accepted tensors that share bytes")
	}
	if count.tensors != h.Tensors || len(count.params) != len(h.ParamsByDType) {
		t.Fatalf("Tensors = %d with %d dtypes, encoding/json counts %d with %d", h.Tensors, len(h.ParamsByDType), count.tensors, len(count.params))
	}
	total := new(big.Int)
	for dtype, params := range count.params {
		total.Add(total, params)
		if !params.IsInt64() || params.Int64() != h.ParamsByDType[dtype] {
			t.Fatalf("ParamsByDType[%q] = %d, encoding/json counts %s", dtype, h.ParamsByDType[dtype], params)
		}
	}
	if !total.IsInt64() || total.Int64() != h.Params {
		t.Fatalf("Params = %d, encoding/json counts %s", h.Params, total)
	}
	// The reader stores the metadata that fits its limits. What it stores
	// must be what encoding/json reads.
	for key, value := range h.Metadata {
		if want, ok := count.metadata[key]; !ok || want != value {
			t.Fatalf("Metadata[%q] = %q, encoding/json reads %q (present: %v)", key, value, want, ok)
		}
	}
	// A header this short holds no entry that is over a limit, so the
	// reader stores every entry.
	if h.HeaderBytes <= 64 && !maps.Equal(h.Metadata, count.metadata) {
		t.Fatalf("Metadata = %q, encoding/json reads %q", h.Metadata, count.metadata)
	}
}

// countByJSON reads a header with encoding/json. Every entry of the header
// is one that the reader took as good: the function fails the test when an
// entry is not one that the reader can take. It does not compare the offsets
// with the size of the file.
func countByJSON(t *testing.T, text []byte) jsonCount {
	t.Helper()
	if !json.Valid(text) {
		t.Fatalf("the reader accepted a header that is not JSON: %q", text)
	}
	var (
		tensors  int64
		last     uint64
		spans    [][2]uint64 // the offsets of the tensors that have data
		params   = map[string]*big.Int{}
		metadata = map[string]string{}
	)
	dec := json.NewDecoder(bytes.NewReader(text))
	if _, err := dec.Token(); err != nil {
		t.Fatalf("encoding/json: %v", err)
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			t.Fatalf("encoding/json: %v", err)
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			t.Fatalf("encoding/json: %v", err)
		}
		if key == metadataKey {
			var entries map[string]json.RawMessage
			if err := json.Unmarshal(raw, &entries); err != nil {
				t.Fatalf("ParseHeader accepted a %s that is not an object or null: %s", metadataKey, raw)
			}
			for name, value := range entries {
				var s string
				if json.Unmarshal(value, &s) == nil && len(value) > 0 && value[0] == '"' {
					metadata[name] = s
				} else {
					delete(metadata, name)
				}
			}
			continue
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
			t.Fatalf("ParseHeader accepted the entry %s", raw)
		}
		var (
			dtype   string
			shape   []uint64
			offsets []uint64
		)
		if json.Unmarshal(fields["dtype"], &dtype) != nil || json.Unmarshal(fields["shape"], &shape) != nil ||
			json.Unmarshal(fields["data_offsets"], &offsets) != nil || dtype == "" || len(offsets) != 2 {
			t.Fatalf("ParseHeader accepted the entry %s", raw)
		}
		if offsets[0] > offsets[1] {
			t.Fatalf("the reader accepted the offsets %v", offsets)
		}
		last = max(last, offsets[1])
		size := new(big.Int).SetUint64(offsets[1] - offsets[0])
		if offsets[0] < offsets[1] {
			spans = append(spans, [2]uint64{offsets[0], offsets[1]})
		}
		count := big.NewInt(1)
		for _, dim := range shape {
			count.Mul(count, new(big.Int).SetUint64(dim))
		}
		if width := dtypeBytes(dtype); width > 0 {
			if new(big.Int).Mul(count, new(big.Int).SetUint64(width)).Cmp(size) != 0 {
				t.Fatalf("ParseHeader accepted %s elements of %s in %s bytes", count, dtype, size)
			}
		} else if count.Cmp(new(big.Int).Mul(size, big.NewInt(8))) > 0 {
			t.Fatalf("ParseHeader accepted %s elements in %s bytes", count, size)
		}
		tensors++
		if params[dtype] == nil {
			params[dtype] = new(big.Int)
		}
		params[dtype].Add(params[dtype], count)
	}
	return jsonCount{tensors: tensors, overlap: shareBytes(spans), last: last, params: params, metadata: metadata}
}

// shareBytes reports whether two of the spans share a byte. No span is empty.
// It compares every pair, which is the plain meaning of the rule. For more
// spans than a fuzz input holds in practice, it sorts them.
func shareBytes(spans [][2]uint64) bool {
	if len(spans) > 2048 {
		slices.SortFunc(spans, func(a, b [2]uint64) int { return cmp.Compare(a[0], b[0]) })
		for n := 1; n < len(spans); n++ {
			if spans[n][0] < spans[n-1][1] {
				return true
			}
		}
		return false
	}
	for n, a := range spans {
		for _, b := range spans[n+1:] {
			if a[0] < b[1] && b[0] < a[1] {
				return true
			}
		}
	}
	return false
}

// FuzzJSONFiles checks the readers of the JSON files of a checkpoint against
// encoding/json. A reader accepts a text when it is a JSON object, and never
// when it is not. The facts that it reads are the ones that encoding/json
// reads, with the last of two members of one key, as a loader reads them.
func FuzzJSONFiles(f *testing.F) {
	seeds := []string{
		ternConfig, ternTokenizerConfig, ternGenerationConfig, ternIndex,
		`{}`, ``, `[]`, `null`, `{"model_type": "tern"`, `{"model_type": "tern"} x`,
		`{"model_type": "t\u0065rn", "vision_config": null, "max_position_embeddings": 1e30}`,
		`{"mod\u0065l_type": "tern", "vision_config": {"a": [1, 2.5, -3e2, true, false, null, "s"]}}`,
		"{\"model_type\": \"t\xff\xfern\", \"vision_config\": 0}",
		`{"model_type": 7, "model_type": "heron", "vision_config": {}, "vision_config": null}`,
		`{"architectures": ["A", 7, null], "auto_map": {"AutoConfig": ["a.B", null]}, "text_config": {"n_positions": 4096.0}}`,
		`{"quantization_config": {"quant_method": "awq", "format": "x"}, "dtype": "float16", "torch_dtype": "bfloat16"}`,
		`{"chat_template": [{"name": "default", "template": "x"}], "model_max_length": 1000000000000000019884624838656}`,
		`{"temperature": 0.7, "top_p": 1e999, "top_k": 40.0, "min_p": -0.0, "repetition_penalty": "1.1"}`,
		`{"weight_map": {"a": "model-00001-of-00002.safetensors", "b": "../x.safetensors"}}`,
		`{"weight_map": {"a": "x.safetensors"}, "weight_map": {}}`,
		`{"note": ` + strings.Repeat("[", maxDepth+1) + strings.Repeat("]", maxDepth+1) + `}`,
		`{"model_type": "` + strings.Repeat("m", maxTextBytes+1) + `"}`,
		`{"model_type": "` + escapeAll(strings.Repeat("m", maxTextBytes)) + `"}`,
		`{"thinker_config": {"vision_config": {"hidden_size": 1024}, "text_config": {"hidden_size": 2048, "deep_config": {"a": 1}}}}`,
		`{"text_config": {"a": 1, "quantization_config": {"quant_method": "awq"}}, "text_config": {"n_positions": 8}}`,
		`{"compression_config": {"format": "int-quantized"}, "quantization_config": null, "mm_vision_tower": "tern/vit"}`,
		`{"a.b": 1, "": 2, "_config": {"": 3, "x.y": 4}, "visual": false, "use_vision": false, "img_processor": [0]}`,
		`{"a": 18446744073709551615, "b": -9223372036854775808, "c": -0, "d": 1E2, "e": 0.1e-400, "f": 1e400, "a": null}`,
		`{"auto_map": {"AutoModel": "\u0061.B", "AutoConfig": "", "AutoX": 7, "AutoY": [null], "AutoZ": ["a.A", "a.B", "a.C", "a.D", "a.E"]}}`,
		`{"auto_map": ["tokenization_tern.TernTokenizer", null], "quant_method": "gptq", "sampling_rate": 16000}`,
		`{"auto_map": {"A": "a.B"}, "auto_map": {}, "image_processor_type": "T", "image_mean": null, "image_std": [0.5], "feature_extractor_type": 0}`,
		`{"chat_template": "", "chat_template": "x", "quant_method": "a", "quant_method": 4}`,
		`{"layer_types": ["full_attention", "sliding_attention"], "eos_token_id": [1, 106], "none": [], "kinds": ["a", 1, true, 1.5, 18446744073709551615]}`,
		`{"rope_scaling": {"factor": 8.0, "long_factor": [1.5, 2.5], "a_config": {"b": 1}}, "text_config": {"rope_scaling": {"rope_type": "yarn", "x_config": {"c": 2}}}}`,
		`{"a": [1, null], "b": [[1]], "c": [{"d": 1}], "e": [1e999], "f": ["` + strings.Repeat("m", maxTextBytes+1) + `"], "vision_layers": [-2, -5], "visual": [null]}`,
		`{"a": [` + strings.Repeat("1,", maxValueListLen) + `1], "b": [` + strings.Repeat("1,", maxValueListLen-1) + `1], "architectures": ["A", ["B"], "C"]}`,
		`{"a": [1, 2], "a": 3, "b": 4, "b": ["x"], "text_config": {"l": [1]}, "text_config": {"l": []}, "c": "` + strings.Repeat("m", maxTextBytes+1) + `", "c": 1}`,
	}
	for _, seed := range seeds {
		f.Add([]byte(seed))
	}

	f.Fuzz(func(t *testing.T, text []byte) {
		object := json.Valid(text) && len(bytes.TrimLeft(text, " \t\r\n")) > 0 && bytes.TrimLeft(text, " \t\r\n")[0] == '{'
		// check compares the verdict of one reader with encoding/json. A
		// text that nests deeper than the lexer allows is the one valid
		// text that a reader refuses.
		check := func(name string, err error, strict bool) bool {
			switch {
			case err == nil && !object:
				t.Fatalf("%s accepted a text that is not a JSON object: %q", name, text)
			case err != nil && !errors.Is(err, ErrCorrupt):
				t.Fatalf("%s: the error %q is not ErrCorrupt", name, err)
			case err != nil && object && strict && !errors.Is(err, errTooDeep):
				t.Fatalf("%s refused a JSON object: %v: %q", name, err, text)
			}
			return err == nil
		}

		var cfg config
		accepted := check("config", cfg.read(newLexer(bytes.NewReader(text))), true)
		var tok tokenizerConfig
		check("tokenizer config", tok.read(newLexer(bytes.NewReader(text))), true)
		var sampling Sampling
		check("generation config", sampling.read(newLexer(bytes.NewReader(text))), true)
		var pre processorConfig
		check("processor config", pre.read(newLexer(bytes.NewReader(text))), true)
		var quantize quantizeConfig
		check("quantize config", quantize.read(newLexer(bytes.NewReader(text))), true)
		// The index has rules of its own, so it can refuse a JSON object.
		shards, err := readIndex(newLexer(bytes.NewReader(text)))
		if check("index", err, false) {
			if len(shards) == 0 || len(shards) > maxShards {
				t.Fatalf("the index gave %d shards", len(shards))
			}
			for _, name := range shards {
				if !localShardPath(name) {
					t.Fatalf("the index gave the shard name %q", name)
				}
			}
		}
		l := newLexer(bytes.NewReader(text))
		err = l.skip()
		if err == nil {
			err = l.end()
		}
		if (err == nil) != json.Valid(text) && !errors.Is(err, errTooDeep) {
			t.Fatalf("the lexer says %v, json.Valid says %v: %q", err, json.Valid(text), text)
		}

		if !accepted {
			return
		}
		// The facts of the files, read again with encoding/json. A map takes
		// the last of two members of one key.
		doc, ok := wantObject(text)
		if !ok {
			t.Fatalf("encoding/json does not read the object %q", text)
		}
		checkConfig(t, &cfg, doc, text)
		checkAutoMap(t, "config", cfg.autoMap, doc["auto_map"], false)
		checkAutoMap(t, "tokenizer config", tok.autoMap, doc["auto_map"], true)
		checkAutoMap(t, "processor config", pre.autoMap, doc["auto_map"], false)

		if want := wantLength(doc["model_max_length"]); tok.maxLength != want {
			t.Fatalf("maxLength = %d, encoding/json reads %d", tok.maxLength, want)
		}
		template := bytes.TrimSpace(doc["chat_template"])
		wantTemplate := len(template) > 0 && (template[0] == '[' || template[0] == '{' || (template[0] == '"' && string(template) != `""`))
		if tok.hasTemplate != wantTemplate {
			t.Fatalf("hasTemplate = %v, encoding/json reads %s", tok.hasTemplate, template)
		}
		for key, got := range map[string]bool{
			"image_processor_type": pre.imageType, "image_mean": pre.imageMean, "image_std": pre.imageStd,
			"feature_extractor_type": pre.extractorType, "sampling_rate": pre.samplingRate,
		} {
			raw, has := doc[key]
			if want := has && string(bytes.TrimSpace(raw)) != "null"; got != want {
				t.Fatalf("the processor config says %v for %s, encoding/json reads %s", got, key, raw)
			}
		}
		if want, _ := wantName(doc["quant_method"]); quantize.method != want {
			t.Fatalf("the method of quantize_config.json = %q, encoding/json reads %q", quantize.method, want)
		}
		for key, got := range map[string]*float64{
			"temperature": sampling.Temperature, "top_p": sampling.TopP, "min_p": sampling.MinP, "repetition_penalty": sampling.RepetitionPenalty,
		} {
			want, isNumber := wantFloat(doc[key])
			if (got != nil) != isNumber || (got != nil && *got != want) {
				t.Fatalf("the sampling default %s = %v, encoding/json reads %v (a number: %v)", key, got, want, isNumber)
			}
		}
		topK, isNumber := wantFloat(doc["top_k"])
		isNumber = isNumber && topK == math.Trunc(topK) && math.Abs(topK) <= 1<<53
		if (sampling.TopK != nil) != isNumber || (isNumber && *sampling.TopK != int64(topK)) {
			t.Fatalf("top_k = %v, encoding/json reads %v (a whole number: %v)", sampling.TopK, topK, isNumber)
		}
	})
}

// checkConfig fails the test when c is not what encoding/json reads from the
// text, whose top level is the object doc.
func checkConfig(t *testing.T, c *config, doc map[string]json.RawMessage, text []byte) {
	t.Helper()
	if want, _ := wantName(doc["model_type"]); c.modelType != want {
		t.Fatalf("modelType = %q, encoding/json reads %q", c.modelType, want)
	}
	wantDType, _ := wantName(doc["dtype"])
	if wantDType == "" {
		wantDType, _ = wantName(doc["torch_dtype"])
	}
	if c.dtype != wantDType {
		t.Fatalf("dtype = %q, encoding/json reads %q", c.dtype, wantDType)
	}

	var architectures []string
	var list []json.RawMessage
	if raw := bytes.TrimSpace(doc["architectures"]); len(raw) > 0 && raw[0] == '[' && json.Unmarshal(raw, &list) == nil {
		for _, element := range list {
			if s, ok := wantName(element); ok && len(architectures) < maxListLen {
				architectures = append(architectures, s)
			}
		}
	}
	if !slices.Equal(c.architectures, architectures) {
		t.Fatalf("architectures = %q, encoding/json reads %q", c.architectures, architectures)
	}
	// The draft mark judges every element of the list, not only the names
	// that the reader keeps.
	wantDraft := len(list) > 0 && len(list) <= maxListLen
	for _, element := range list {
		if s, ok := wantName(element); !ok || !isDraftName(s) {
			wantDraft = false
		}
	}
	if c.archElems != len(list) || (c.archElems > 0 && !c.archOther) != wantDraft {
		t.Fatalf("archElems = %d, archOther = %v with %d elements, encoding/json reads draft %v", c.archElems, c.archOther, len(list), wantDraft)
	}

	// The context length: the keys of the model, then those of its text part.
	textConfig, _ := wantObject(doc["text_config"])
	var wantContext int64
	var wantKey string
	for _, part := range []struct {
		prefix string
		object map[string]json.RawMessage
	}{{"", doc}, {"text_config.", textConfig}} {
		for _, key := range []string{"max_position_embeddings", "n_positions", "max_seq_len"} {
			if n := wantLength(part.object[key]); n > 0 && wantContext == 0 {
				wantContext, wantKey = n, part.prefix+key
			}
		}
	}
	if c.context != wantContext || c.contextKey != wantKey {
		t.Fatalf("context = %d from %q, encoding/json reads %d from %q", c.context, c.contextKey, wantContext, wantKey)
	}

	// The quantisation config: the first of the three that is an object.
	var wantQuant quantConfig
	for _, raw := range []json.RawMessage{doc["quantization_config"], doc["compression_config"], textConfig["quantization_config"]} {
		if object, ok := wantObject(raw); ok {
			wantQuant.found = true
			wantQuant.method, _ = wantName(object["quant_method"])
			wantQuant.format, _ = wantName(object["format"])
			break
		}
	}
	if c.quant != wantQuant {
		t.Fatalf("quant = %+v, encoding/json reads %+v", c.quant, wantQuant)
	}

	want := wantValues{values: Values{}}
	want.object(doc, "", 0)
	if _, err := json.Marshal(c.values); err != nil {
		t.Fatalf("the values do not encode as JSON: %v", err)
	}
	held := 0
	for _, value := range c.values {
		held += max(1, len(asList(value)))
	}
	if held > maxValues || c.cut < 0 {
		t.Fatalf("the config has %d values with the elements of its lists, and %d values cut", held, c.cut)
	}
	// What the reader holds is what encoding/json reads. It never misses a
	// sign of a vision part.
	for key, value := range c.values {
		if wantValue, ok := want.values[key]; !ok || !reflect.DeepEqual(wantValue, value) {
			t.Fatalf("values[%q] = %#v, encoding/json reads %#v (present: %v)", key, value, wantValue, ok)
		}
	}
	if want.vision && !c.hasVision {
		t.Fatal("hasVision = false, encoding/json reads a sign of a vision part")
	}
	// The count of the cut values must not be 0 when a value is missing.
	switch {
	case c.cut == 0 && !reflect.DeepEqual(c.values, want.values):
		t.Fatalf("no value is cut, values = %#v, encoding/json reads %#v", c.values, want.values)
	case c.cut == 0 && want.cut > 0:
		t.Fatalf("no value is cut, encoding/json reads %d values above a limit", want.cut)
	case c.cut == 0 && want.places > maxValues:
		t.Fatalf("no value is cut, encoding/json reads %d values", want.places)
	}
	// The reader counts a value when it passes it, and a full Values can
	// report a vision part that a later member took back. A text that has no
	// key twice, and whose values and signs all find room, shows neither: the
	// reader must then count as encoding/json does.
	if !repeatsAKey(text) && want.places+want.marks <= maxValues {
		if c.cut != want.cut || !reflect.DeepEqual(c.values, want.values) || c.hasVision != want.vision {
			t.Fatalf("values = %#v, %d cut, hasVision = %v, encoding/json reads %#v, %d cut, %v",
				c.values, c.cut, c.hasVision, want.values, want.cut, want.vision)
		}
	}
}

// wantValues builds what the reader takes from config.json when no limit on
// the number of values applies.
type wantValues struct {
	values Values
	cut    int // values above a limit of one value
	places int // the places that the values take
	marks  int // the signs of a vision part that are no value
	vision bool
}

// object adds the members of one object, as a loader sees it.
func (w *wantValues) object(doc map[string]json.RawMessage, prefix string, depth int) {
	for key, raw := range doc {
		if len(prefix)+len(key) > maxValueKeyBytes || strings.Contains(key, ".") {
			continue
		}
		raw = bytes.TrimSpace(raw)
		held := false
		switch raw[0] {
		case '{', 'n':
		case '[':
			list, mixed, over := wantList(raw)
			switch {
			case mixed:
			case over:
				w.cut++
			default:
				w.values[prefix+key], held = list, true
				w.places += max(1, len(list))
			}
		default:
			if v, ok := wantScalar(raw); ok {
				w.values[prefix+key], held = v, true
				w.places++
			} else {
				w.cut++
			}
		}
		words := strings.Split(key, "_")
		named := key == "img_processor" || slices.Contains(words, "vision") || slices.Contains(words, "visual")
		if named && depth <= 1 && string(raw) != "null" && string(raw) != "false" {
			w.vision = true
			if !held {
				w.marks++
			}
		}
		if inner, ok := wantObject(raw); ok && depth < maxConfigDepth && (strings.HasSuffix(key, "_config") || key == "rope_scaling" || key == "rope_parameters") {
			w.object(inner, prefix+key+".", depth+1)
		}
	}
}

// wantList returns the list that a Values holds for raw. mixed reports a list
// that is no value: it holds a null, an object or a list. over reports a list
// that is above a limit: its length, or one of its elements.
func wantList(raw json.RawMessage) (list []any, mixed, over bool) {
	var elements []json.RawMessage
	if json.Unmarshal(raw, &elements) != nil {
		return nil, true, false
	}
	list = []any{}
	for _, element := range elements {
		element = bytes.TrimSpace(element)
		if element[0] == '{' || element[0] == '[' || element[0] == 'n' {
			return nil, true, false
		}
		v, ok := wantScalar(element)
		over = over || !ok
		list = append(list, v)
	}
	if over || len(list) > maxValueListLen {
		return nil, false, true
	}
	return list, false, false
}

// repeatsAKey reports whether an object of the JSON text has two members of
// one key. encoding/json keeps the last of them, so it gives fewer members
// than the text has colons outside its strings.
func repeatsAKey(text []byte) bool {
	colons, inString := 0, false
	for n := 0; n < len(text); n++ {
		switch c := text[n]; {
		case inString && c == '\\':
			n++
		case c == '"':
			inString = !inString
		case c == ':' && !inString:
			colons++
		}
	}
	return colons != countMembers(text)
}

// countMembers returns the number of members of all objects of a JSON value,
// as encoding/json decodes them.
func countMembers(raw []byte) int {
	raw = bytes.TrimSpace(raw)
	count := 0
	switch {
	case len(raw) == 0:
	case raw[0] == '{':
		var object map[string]json.RawMessage
		if json.Unmarshal(raw, &object) == nil {
			count = len(object)
			for _, value := range object {
				count += countMembers(value)
			}
		}
	case raw[0] == '[':
		var list []json.RawMessage
		if json.Unmarshal(raw, &list) == nil {
			for _, value := range list {
				count += countMembers(value)
			}
		}
	}
	return count
}

// checkAutoMap fails the test when got is not what encoding/json reads from
// the value raw of auto_map.
func checkAutoMap(t *testing.T, name string, got autoMap, raw json.RawMessage, legacy bool) {
	t.Helper()
	required, exact := false, true
	var want map[string]string
	raw = bytes.TrimSpace(raw)
	var list []json.RawMessage
	if object, ok := wantObject(raw); ok {
		required = len(object) > 0
		short := 0
		for key, value := range object {
			if len(key) > maxTextBytes {
				continue
			}
			if want == nil {
				want = make(map[string]string)
			}
			want[key] = wantTarget(value)
			short++
		}
		// Of more keys than the limit, the reader keeps the first ones. A map
		// does not know which ones those are.
		exact = short <= maxAutoMapEntries
	} else if legacy && len(raw) > 0 && raw[0] == '[' && json.Unmarshal(raw, &list) == nil && len(list) > 0 {
		required, want = true, map[string]string{"AutoTokenizer": wantClasses(list)}
	}

	if (got.members > 0) != required {
		t.Fatalf("%s: auto_map has %d members, encoding/json reads %s", name, got.members, raw)
	}
	if exact && !maps.Equal(got.entries, want) {
		t.Fatalf("%s: auto_map = %q, encoding/json reads %q", name, got.entries, want)
	}
	if !exact && len(got.entries) != maxAutoMapEntries {
		t.Fatalf("%s: auto_map keeps %d entries of more than %d", name, len(got.entries), maxAutoMapEntries)
	}
	for key, target := range got.entries {
		if wantTarget, ok := want[key]; !ok || wantTarget != target {
			t.Fatalf("%s: auto_map[%q] = %q, encoding/json reads %q (present: %v)", name, key, target, wantTarget, ok)
		}
	}
}

// wantTarget returns what the reader keeps of the value of an auto_map entry.
func wantTarget(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	var list []json.RawMessage
	if len(raw) > 0 && raw[0] == '[' && json.Unmarshal(raw, &list) == nil {
		return wantClasses(list)
	}
	if class, ok := wantName(raw); ok && class != "" {
		return class
	}
	return Unreadable
}

// wantClasses returns what the reader keeps of a list of classes and nulls.
func wantClasses(list []json.RawMessage) string {
	var classes []string
	for _, element := range list {
		if string(bytes.TrimSpace(element)) == "null" {
			continue
		}
		class, ok := wantName(element)
		if !ok || class == "" || len(classes) == maxTargets {
			return Unreadable
		}
		classes = append(classes, class)
	}
	if len(classes) == 0 {
		return Unreadable
	}
	return strings.Join(classes, ", ")
}

// wantObject decodes raw as an object. ok is false for any other value.
func wantObject(raw []byte) (object map[string]json.RawMessage, ok bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' || json.Unmarshal(raw, &object) != nil {
		return nil, false
	}
	return object, true
}

// wantName returns the string that raw holds when it has at most
// maxTextBytes bytes. ok is false for a longer string and for any other
// value. The limits of a name and of a string value are the same.
func wantName(raw json.RawMessage) (name string, ok bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &name) != nil || len(name) > maxTextBytes {
		return "", false
	}
	return name, true
}

// wantFloat returns the number that raw holds when the reader takes it: a
// number of at most maxNumberBytes bytes of text that a float64 holds.
func wantFloat(raw json.RawMessage) (f float64, ok bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || len(raw) > maxNumberBytes || (raw[0] != '-' && (raw[0] < '0' || raw[0] > '9')) {
		return 0, false
	}
	// encoding/json refuses a number that is out of the range of a float64.
	if json.Unmarshal(raw, &f) != nil {
		return 0, false
	}
	return f, true
}

// wantLength returns the number of tokens that raw holds, and 0 for a value
// that is not a whole number from 1 to maxLength.
func wantLength(raw json.RawMessage) int64 {
	f, ok := wantFloat(raw)
	if !ok || f < 1 || f > maxLength || f != math.Trunc(f) {
		return 0
	}
	return int64(f)
}

// wantScalar returns the value that a Values holds for raw. ok is false for a
// value that a Values leaves out.
func wantScalar(raw json.RawMessage) (value any, ok bool) {
	switch {
	case len(raw) == 0:
		return nil, false
	case string(raw) == "true":
		return true, true
	case string(raw) == "false":
		return false, true
	case raw[0] == '"':
		// maxValueTextBytes is maxTextBytes.
		return wantNameValue(raw)
	}
	f, ok := wantFloat(raw)
	if !ok {
		return nil, false
	}
	// A whole number that is written without a point and an exponent keeps
	// all its digits when 64 bits hold them.
	if n, whole := new(big.Int).SetString(string(raw), 10); whole {
		switch {
		case n.IsInt64():
			return n.Int64(), true
		case n.IsUint64():
			return n.Uint64(), true
		}
	}
	return f, true
}

// wantNameValue is wantName with a result for a Values.
func wantNameValue(raw json.RawMessage) (any, bool) {
	s, ok := wantName(raw)
	if !ok {
		return nil, false
	}
	return s, true
}
