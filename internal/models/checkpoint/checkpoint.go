// Package checkpoint reads what a safetensors checkpoint is without loading
// it. A checkpoint is a folder: config.json, the files of the tokenizer, and
// the weights in one or more safetensors files.
//
// The reader takes the facts of the model from the JSON files and counts the
// parameters from the headers of the weight files. It never reads tensor
// data. It reads every JSON text as a stream and keeps a bounded part of
// it, so a large or hostile file gives an error and not a large allocation.
// One part grows with a file: ParseHeader keeps up to 16 bytes for each
// tensor of a header, and a header has at most 100 MiB.
package checkpoint

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Errors of Read and ParseHeader. A returned error wraps one of them, so
// errors.Is tells the kinds apart. An error of the file system and the error
// of a context that ended are returned without a kind.
var (
	// ErrNotCheckpoint means the folder is not a safetensors checkpoint: it
	// has no config.json or no weights, or the path is not a folder.
	ErrNotCheckpoint = errors.New("checkpoint: not a safetensors checkpoint")
	// ErrNotSafetensors means a weight file does not start as a safetensors
	// file does.
	ErrNotSafetensors = errors.New("checkpoint: not a safetensors file")
	// ErrTruncated means a file ends before the data that its header names.
	// ParseHeader returns it. Read reports such a weight file in Shards
	// instead.
	ErrTruncated = errors.New("checkpoint: file is truncated")
	// ErrCorrupt means a file holds something impossible, or something above
	// a limit of this reader. The error text says what.
	ErrCorrupt = errors.New("checkpoint: file is corrupt")
)

// Origin says where a reported value came from.
type Origin string

// The origins of a value.
const (
	// OriginHeader marks a value derived from the headers of the weight
	// files.
	OriginHeader Origin = "header"
	// OriginMetadata marks a value read from a JSON file of the checkpoint.
	OriginMetadata Origin = "metadata"
	// OriginFileName marks a value derived from the name of a file.
	OriginFileName Origin = "file name"
	// OriginUnknown marks a value that no source gave.
	OriginUnknown Origin = "unknown"
)

// Info is what a checkpoint folder says about its model.
type Info struct {
	// Architectures is the list "architectures" of config.json, for example
	// ["TernForCausalLM"].
	Architectures []string
	// Draft reports that every name of Architectures is a draft name: the
	// checkpoint is a speculative decoding draft, which runs only beside
	// another model. It is false when the list is empty or missing.
	Draft bool
	// ModelType is "model_type" of config.json.
	ModelType string

	// DType is the type of the weights in the names of PyTorch, for example
	// "bfloat16".
	DType string
	// DTypeOrigin is OriginMetadata when config.json states the type,
	// OriginHeader when DType is the type that most parameters of the weight
	// files have, and OriginUnknown when DType is empty.
	DTypeOrigin Origin

	// QuantMethod is the method of quantisation that the checkpoint states,
	// for example "compressed-tensors", "awq" or "gptq". It is empty when no
	// file states a method. An empty value does not mean that the weights
	// are not quantised: QuantOrigin says what is known.
	QuantMethod string
	// QuantFormat is "format" of the quantisation config that gave
	// QuantMethod, for example "nvfp4-pack-quantized". It is empty when the
	// config states none.
	QuantFormat string
	// QuantOrigin says what the checkpoint holds about quantisation.
	//
	// OriginMetadata: a JSON file holds a quantisation config. The reader
	// takes the first of these: quantization_config of config.json,
	// compression_config of config.json, quantization_config of the
	// text_config of config.json, and the file quantize_config.json when it
	// states a method. QuantMethod is empty when the config states no
	// method.
	//
	// OriginFileName: the folder holds a quantize_config.json that states no
	// method. The GPTQ tools write that file, so QuantMethod is "gptq".
	//
	// OriginUnknown: no file says anything about quantisation. The weights
	// can be quantised all the same.
	QuantOrigin Origin

	// ContextLength is the context length in tokens that config.json
	// states. It is 0 when no key holds a usable number.
	ContextLength int64
	// ContextLengthKey names the key that gave ContextLength, for example
	// "max_position_embeddings" or "text_config.max_position_embeddings".
	ContextLengthKey string
	// TokenizerMaxLength is "model_max_length" of tokenizer_config.json. It
	// is 0 when the file does not say, or holds the placeholder 1e30.
	TokenizerMaxLength int64

	// HasVision reports a sign of a vision part. VisionOrigin says which.
	HasVision bool
	// VisionOrigin says where the sign of a vision part is.
	//
	// OriginMetadata: a JSON file names a vision part. In config.json that
	// is a key with the word "vision" or "visual" in it, such as
	// vision_config, mm_vision_tower or visual, or the key img_processor.
	// The key is at the top level, or in an object of the top level whose
	// values Config holds, such as thinker_config, and its value is not null
	// and not false. In preprocessor_config.json it is one of the keys
	// image_processor_type, image_mean and image_std.
	//
	// OriginFileName: the folder holds a preprocessor_config.json that does
	// not say what it prepares. A file that says it prepares audio is no
	// sign.
	//
	// OriginUnknown: the reader found no sign. HasVision is then false, and
	// the model can have a vision part all the same.
	VisionOrigin Origin
	// HasChatTemplate reports a chat template: the key "chat_template" in
	// tokenizer_config.json, or a chat template file in the folder.
	HasChatTemplate bool
	// CustomCode says which code of its own the checkpoint names.
	CustomCode CustomCode
	// Sampling holds the sampling defaults of generation_config.json.
	Sampling Sampling

	// Config holds the small values of config.json, within the limits of
	// Values: the strings, the numbers, the bools, and the lists of them. A
	// caller finds facts there that this reader has no field for, such as
	// num_hidden_layers, num_attention_heads, num_key_value_heads,
	// hidden_size, head_dim, sliding_window and layer_types.
	//
	// It holds the values of the top level, and the values of each object
	// whose key ends in "_config" or is "rope_scaling" or "rope_parameters",
	// to two such objects deep. The key of a value inside an object has
	// the keys of the objects before it, with a dot after each:
	// "hidden_size",
	// "text_config.hidden_size", "text_config.rope_scaling.factor",
	// "thinker_config.text_config.hidden_size". A key with a dot in it is
	// left out. When a key is in the file twice, the last one counts.
	Config Values
	// ConfigCut is the number of values that Config does not hold because
	// of a limit of Values: a value that found no room in Config, and a
	// value that Values leaves out, such as a string of more than 256 bytes
	// or a list of more than 256 elements. When it is not 0, Config is cut:
	// a key that Config does not hold can be in the file all the same, and
	// a caller must not read it as absent.
	//
	// ConfigCut counts the values under the keys and in the objects that
	// Config covers. It counts a value each time the reader passes it, so a
	// value that a later member of the same key replaces can count too.
	ConfigCut int

	// HasIndex reports the file model.safetensors.index.json.
	HasIndex bool
	// Shards lists the weight files of the model in the order of their
	// names. With an index, they are the files that the index names. A
	// name can hold a subfolder, such as
	// tensors/model-00001-of-00004.safetensors.
	//
	// Without an index, the reader chooses. A folder can hold the same
	// weights twice, as the file model.safetensors and as the files of a
	// numbered set, such as model-00001-of-00004.safetensors: to take both
	// would count the model twice. A set of files is whole when every file
	// is present and none is cut short or damaged. The choice is the first
	// of these that the folder has:
	//
	//   - The numbered set, when it is whole.
	//   - The file model.safetensors, when it is whole: it holds a model
	//     that can be loaded, and the set does not.
	//   - The numbered set. Shards then also names its files that are
	//     missing. A damaged file of the set is an error of Read.
	//   - The file model.safetensors.
	//   - Every safetensors file of the folder: nothing says which of them
	//     are the model.
	//
	// Of several numbered sets, one counts: the set with the name "model",
	// then the set with the most files, then the first by name.
	Shards []Shard
	// OtherWeights lists the safetensors files of the folder that are not
	// shards of the model, in the order of their names: for example one
	// file that holds the weights of all shards again, or the files of a
	// numbered set that gave way to model.safetensors. The reader counts
	// nothing of them.
	OtherWeights []WeightFile
	// DiskBytes is the sum of the sizes of the shards that are present.
	DiskBytes int64
	// StatedBytes is the size that the checkpoint should have: the sum of
	// the sizes that the headers of the shards state. It is 0 when that is
	// not known for every shard, which is so when a shard is missing or
	// ends inside its header.
	StatedBytes int64

	// Tensors is the number of tensors in the shards that are present and
	// whole.
	Tensors int64
	// Params is the number of parameters in the shards that are present and
	// whole.
	Params int64
	// ParamsByDType splits Params by the dtype of the tensor, in the names
	// of the safetensors format: F32, F16, BF16, I64, U8 and so on.
	ParamsByDType map[string]int64
}

// Shard is one weight file of a checkpoint.
type Shard struct {
	// Path is the path of the file.
	Path string
	// Present reports that the file is on disk. A shard that is not present
	// is one that the index names, or one that is missing from a numbered
	// set such as model-00002-of-00004.safetensors.
	Present bool
	// DiskBytes is the size of the file when it is present.
	DiskBytes int64
	// StatedBytes is the size that the header of the file states: the
	// length, the header, and the data to the end of the last tensor. It is
	// 0 when the file is not present, and when the file ends inside its
	// header.
	StatedBytes int64
	// Truncated reports that the file is present and ends before the data
	// that its header names: a download or a copy that did not finish. The
	// tensors of such a shard are not counted.
	Truncated bool
}

// WeightFile is a safetensors file of the folder that is not a shard of the
// model.
type WeightFile struct {
	// Path is the path of the file.
	Path string
	// DiskBytes is the size of the file.
	DiskBytes int64
}

// Unreadable stands for the value of an auto_map entry that the reader does
// not keep: a text of more than 256 bytes, or a value that is not the name
// of a class or a short list of such names. The entry still counts, because
// a loader can read what this reader does not keep.
const Unreadable = "(unreadable)"

// CustomCode says which Python code of its own a checkpoint names. An engine
// runs such code only when it is told to trust the checkpoint.
type CustomCode struct {
	// Required reports that a loader needs code of the checkpoint: an
	// auto_map of a JSON file has at least one member. The values of the
	// members do not matter, so a value that this reader cannot keep still
	// counts. Python files alone do not make it true.
	Required bool
	// AutoMap is "auto_map" of config.json: the class that a loader asks
	// for, and the code of the checkpoint that provides it. The reader keeps
	// at most 64 entries, with keys of at most 256 bytes. A value that it
	// cannot keep is Unreadable.
	AutoMap map[string]string
	// TokenizerAutoMap is "auto_map" of tokenizer_config.json, with the same
	// limits. An older tokenizer names its classes in a list: the list is
	// then under the key AutoTokenizer.
	TokenizerAutoMap map[string]string
	// ProcessorAutoMap joins "auto_map" of preprocessor_config.json,
	// processor_config.json and video_preprocessor_config.json, with the
	// same limits. When two of the files have the same key, the first file
	// in that order counts.
	ProcessorAutoMap map[string]string
	// PythonFiles lists the Python files of the folder by name.
	PythonFiles []string
}

// Sampling holds the sampling defaults of a model. A nil field is not set.
type Sampling struct {
	Temperature       *float64
	TopP              *float64
	TopK              *int64
	MinP              *float64
	RepetitionPenalty *float64
}

// Complete reports whether the checkpoint has at least one shard, every
// shard is present, and no shard ends before the data that its header names.
//
// Complete does not read tensor data, so it does not find damage inside a
// shard. It does not compare the tensors of the shards with the tensors that
// the index names.
func (i *Info) Complete() bool {
	return whole(i.Shards)
}

// whole reports whether a set of weight files has a file, every file is
// present, and no file is cut short.
func whole(shards []Shard) bool {
	for _, s := range shards {
		if !s.Present || s.Truncated {
			return false
		}
	}
	return len(shards) > 0
}

// Read reads the checkpoint in the folder dir. It lists the folder, reads
// the JSON files, and reads the headers of the weight files of the model
// that are present. It lists no other folder: it reads a file in a
// subfolder only when the index names it as a shard.
//
// A folder without config.json or without weights gives ErrNotCheckpoint. A
// shard that is missing or cut short is reported in Shards and is not an
// error: Complete then reports false. Any other damage to a file of the
// model is an error that names the file. Info.Shards says which weight files
// are the model.
//
// Read walks at most 256 MiB of headers for one checkpoint, and 100 MiB of
// each JSON file. It stops with the error of ctx when ctx ends.
func Read(ctx context.Context, dir string) (*Info, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("read checkpoint: %w", err)
	}
	st, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("stat the checkpoint folder: %w", err)
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("%w: %s is not a folder", ErrNotCheckpoint, filepath.Base(dir))
	}
	// The cheap test comes first: most folders that are not checkpoints
	// have no config.json, and need no listing.
	_, hasConfig, err := statRegular(filepath.Join(dir, configName))
	if err != nil {
		return nil, fmt.Errorf("stat %s: %w", configName, err)
	}
	if !hasConfig {
		return nil, fmt.Errorf("%w: the folder has no %s", ErrNotCheckpoint, configName)
	}
	names, err := listFolder(ctx, dir)
	if err != nil {
		return nil, err
	}

	// The weights are looked for before config.json is read. Many folders
	// hold a config.json of another kind, and those are not checkpoints,
	// whatever that file holds.
	info := &Info{DTypeOrigin: OriginUnknown, QuantOrigin: OriginUnknown, VisionOrigin: OriginUnknown}
	shards, present, err := info.findShards(ctx, dir, names)
	if err != nil {
		return nil, err
	}
	dtype, err := info.readConfigs(ctx, dir, names)
	if err != nil {
		return nil, err
	}
	if err := info.readWeights(ctx, dir, shards, present, maxHeadersBytes); err != nil {
		return nil, err
	}
	switch {
	case dtype != "":
		info.DType, info.DTypeOrigin = dtype, OriginMetadata
	case info.Params > 0:
		info.DType, info.DTypeOrigin = torchName(mostParams(info.ParamsByDType)), OriginHeader
	}
	return info, nil
}

// readConfigs reads the JSON files of the folder dir, whose entries are
// names. It returns the type of the weights that config.json states.
func (i *Info) readConfigs(ctx context.Context, dir string, names []string) (dtype string, err error) {
	var cfg config
	if _, err := readJSONFile(ctx, dir, configName, cfg.read); err != nil {
		return "", err
	}
	i.Architectures = cfg.architectures
	i.Draft = cfg.archElems > 0 && !cfg.archOther
	i.ModelType = cfg.modelType
	i.ContextLength, i.ContextLengthKey = cfg.context, cfg.contextKey
	i.Config, i.ConfigCut = cfg.values, cfg.cut

	var tok tokenizerConfig
	if _, err := readJSONFile(ctx, dir, tokenizerConfigName, tok.read); err != nil {
		return "", err
	}
	i.TokenizerMaxLength = tok.maxLength
	i.HasChatTemplate = tok.hasTemplate ||
		slices.Contains(names, templateName) || slices.Contains(names, templateJSONName)

	if _, err := readJSONFile(ctx, dir, generationConfigName, i.Sampling.read); err != nil {
		return "", err
	}

	code := &i.CustomCode
	code.AutoMap, code.TokenizerAutoMap = cfg.autoMap.entries, tok.autoMap.entries
	code.Required = cfg.autoMap.members > 0 || tok.autoMap.members > 0
	var pre processorConfig
	hasPre := false
	for _, name := range processorConfigNames() {
		var p processorConfig
		found, err := readJSONFile(ctx, dir, name, p.read)
		if err != nil {
			return "", err
		}
		if name == preprocessorName {
			pre, hasPre = p, found
		}
		code.Required = code.Required || p.autoMap.members > 0
		for key, target := range p.autoMap.entries {
			if _, known := code.ProcessorAutoMap[key]; known || len(code.ProcessorAutoMap) == maxAutoMapEntries {
				continue
			}
			if code.ProcessorAutoMap == nil {
				code.ProcessorAutoMap = make(map[string]string)
			}
			code.ProcessorAutoMap[key] = target
		}
	}
	for _, name := range names {
		if strings.HasSuffix(name, pythonExt) {
			code.PythonFiles = append(code.PythonFiles, name)
		}
	}

	switch {
	case cfg.hasVision, hasPre && pre.image():
		i.HasVision, i.VisionOrigin = true, OriginMetadata
	case hasPre && !pre.audio():
		i.HasVision, i.VisionOrigin = true, OriginFileName
	}

	var quantize quantizeConfig
	hasQuantize, err := readJSONFile(ctx, dir, quantizeConfigName, quantize.read)
	if err != nil {
		return "", err
	}
	switch {
	case cfg.quant.found:
		i.QuantMethod, i.QuantFormat, i.QuantOrigin = cfg.quant.method, cfg.quant.format, OriginMetadata
	case hasQuantize && quantize.method != "":
		i.QuantMethod, i.QuantOrigin = quantize.method, OriginMetadata
	case hasQuantize:
		i.QuantMethod, i.QuantOrigin = gptqMethod, OriginFileName
	}
	return cfg.dtype, nil
}

// readWeights reads the headers of the weight files of the model and fills
// in what they say. names is the first choice of the files, in order, and
// present lists the safetensors files of the folder. Info.Shards states the
// rule of the choice. budget is how many bytes of headers the reader may
// walk for all files together.
func (i *Info) readWeights(ctx context.Context, dir string, names []string, present []WeightFile, budget int64) error {
	set, err := readShards(ctx, dir, names, &budget)
	if err != nil && !damaged(err) {
		return err
	}
	if (err != nil || !whole(set.shards)) && i.standardFileCanReplace(names, present) {
		one, oneErr := readShards(ctx, dir, []string{standardWeightsName}, &budget)
		switch {
		case oneErr == nil && whole(one.shards):
			set, names, err = one, []string{standardWeightsName}, nil
		case oneErr != nil && !damaged(oneErr):
			return oneErr
		}
	}
	if err != nil {
		return err
	}
	i.Shards, i.DiskBytes, i.StatedBytes = set.shards, set.diskBytes, set.statedBytes
	i.Tensors, i.Params, i.ParamsByDType = set.tensors, set.params, set.paramsByDType
	// Both lists are in the order of the names.
	for _, file := range present {
		if _, isShard := slices.BinarySearch(names, filepath.Base(file.Path)); !isShard {
			i.OtherWeights = append(i.OtherWeights, file)
		}
	}
	return nil
}

// standardFileCanReplace reports whether the file model.safetensors can take
// the place of the first choice names: the folder has no index, the choice
// is a numbered set, and the file is among the present files.
func (i *Info) standardFileCanReplace(names []string, present []WeightFile) bool {
	if i.HasIndex || len(names) == 0 {
		return false
	}
	if _, _, numbered := numberedSet(names[0]); !numbered {
		return false
	}
	return slices.ContainsFunc(present, func(file WeightFile) bool {
		return filepath.Base(file.Path) == standardWeightsName
	})
}

// damaged reports whether err says that the content of a weight file is
// damaged. Any other error comes from the file system or from the context.
func damaged(err error) bool {
	return errors.Is(err, ErrCorrupt) || errors.Is(err, ErrNotSafetensors)
}

// weights is what the headers of a set of weight files say.
type weights struct {
	shards    []Shard
	diskBytes int64
	// statedBytes is 0 when not every shard states a size.
	statedBytes   int64
	tensors       int64
	params        int64
	paramsByDType map[string]int64
}

// readShards reads the header of every named weight file of the folder dir
// that is present, and adds up what the headers say. budget is how many
// bytes of headers the reader may still walk for the checkpoint: the call
// takes the headers that it walks from it.
func readShards(ctx context.Context, dir string, names []string, budget *int64) (weights, error) {
	w := weights{shards: make([]Shard, 0, len(names)), paramsByDType: make(map[string]int64)}
	stated, statedKnown := int64(0), true
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return weights{}, fmt.Errorf("read the shards: %w", err)
		}
		shard := Shard{Path: filepath.Join(dir, name)}
		var h *Header
		var err error
		// A shard below a folder that is a link counts as missing, as a shard
		// that is not there does: the reader does not follow the link.
		if realFolders(dir, name) {
			h, err = shard.read(ctx, budget)
		}
		if err != nil {
			return weights{}, fmt.Errorf("shard %s: %w", name, err)
		}
		w.shards = append(w.shards, shard)
		if shard.DiskBytes > math.MaxInt64-w.diskBytes || shard.StatedBytes > math.MaxInt64-stated {
			return weights{}, fmt.Errorf("shard %s: %w: the shards hold more bytes than 63 bits count", name, ErrCorrupt)
		}
		w.diskBytes += shard.DiskBytes
		stated += shard.StatedBytes
		statedKnown = statedKnown && shard.StatedBytes > 0
		if h == nil {
			continue
		}
		if h.Params > math.MaxInt64-w.params {
			return weights{}, fmt.Errorf("shard %s: %w: the shards hold more parameters than 63 bits count", name, ErrCorrupt)
		}
		w.tensors += h.Tensors
		w.params += h.Params
		for dtype, params := range h.ParamsByDType {
			w.paramsByDType[dtype] += params
		}
		// The limit of one file also holds for all of them, so many
		// hostile shards cannot make the table large.
		if len(w.paramsByDType) > maxDTypes {
			return weights{}, fmt.Errorf("shard %s: %w: the shards hold more than %d different dtypes", name, ErrCorrupt, maxDTypes)
		}
	}
	if statedKnown {
		w.statedBytes = stated
	}
	return w, nil
}

// read reads the header of the shard at s.Path and fills in the rest of s.
// It returns no header when the file is not there, and when it is cut short:
// such a shard is a state of the checkpoint, as a missing shard is, and the
// caller can still show the model.
//
// budget is how many bytes of headers the reader may still walk for the
// checkpoint. The call takes the header of the shard from it.
func (s *Shard) read(ctx context.Context, budget *int64) (*Header, error) {
	f, size, err := openRegular(s.Path)
	if err != nil || f == nil {
		return nil, err
	}
	defer f.Close()
	s.Present, s.DiskBytes = true, size
	n, err := headerLength(f, size)
	var h *Header
	if err == nil {
		if n > *budget {
			return nil, fmt.Errorf("%w: the headers of the shards are longer than the reader walks for one checkpoint", ErrCorrupt)
		}
		*budget -= n
		h, s.StatedBytes, err = walkHeader(ctx, f, size, n)
	}
	if errors.Is(err, ErrTruncated) {
		s.Truncated = true
		return nil, nil
	}
	return h, err
}

// mostParams returns the dtype that most parameters have. On a tie, the name
// that sorts first wins, so the result does not depend on the map order.
func mostParams(byDType map[string]int64) string {
	best, most := "", int64(-1)
	for dtype, params := range byDType {
		if params > most || (params == most && dtype < best) {
			best, most = dtype, params
		}
	}
	return best
}

// torchName returns the PyTorch name of a safetensors dtype, as config.json
// writes it. A dtype without a known name is returned as it is.
func torchName(dtype string) string {
	switch dtype {
	case "F64":
		return "float64"
	case "F32":
		return "float32"
	case "F16":
		return "float16"
	case "BF16":
		return "bfloat16"
	case "I64":
		return "int64"
	case "I32":
		return "int32"
	case "I16":
		return "int16"
	case "I8":
		return "int8"
	case "U8":
		return "uint8"
	case "BOOL":
		return "bool"
	}
	return dtype
}
