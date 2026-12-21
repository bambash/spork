package prep

import (
	"maps"
	"slices"
)

// The values that every recipe shares. They are not measured yet, so each one
// names its own reason. Change a value here, not in the table.
const (
	// minFreeRAM is the free RAM that a start needs. It is not measured: the
	// hardware run of the owner sets the real value.
	minFreeRAM int64 = 8 << 30
	// checkpointWorkers is the number of converter processes for a
	// checkpoint. It is not measured. The converter's own default is 16, and
	// the RAM of one worker is not known.
	checkpointWorkers = 4
	// sizeFactor is the ratio of the pack to the source. It is not measured.
	sizeFactor = 1.0
	// qwen35SizeFactor is the ratio of the pack to the source for the 27B NVFP4
	// checkpoint, measured on the reference machine with Basalt 0.10.0: 21,583,604,222
	// bytes of a 21,921,697,280-byte source. A size of the family that is not 27B
	// is refused, so the measured ratio is the only one that applies.
	qwen35SizeFactor = 0.985
)

// engineVersions lists the Basalt versions whose converter takes the arguments
// of the recipes. The list is not measured: a version is added only after a run
// on the reference machine.
var engineVersions = []string{"0.10.0"}

// fieldNotes lists the field notes that every recipe depends on.
var fieldNotes = []string{"FN-40", "FN-41", "FN-72"}

// SourceKind says what a source is.
type SourceKind string

const (
	// SourceGGUF is a GGUF model file, or the first file of a split set.
	SourceGGUF SourceKind = "gguf"
	// SourceCheckpoint is a folder of safetensors files with a config.
	SourceCheckpoint SourceKind = "checkpoint"
)

// Vision says how a recipe passes a vision projector to the converter.
type Vision string

const (
	// VisionProjectorOrOff passes --mmproj when the library linked a projector,
	// and --no-vision when it did not. Use it for an architecture with side
	// sections.
	VisionProjectorOrOff Vision = "projector_or_off"
	// VisionProjectorIfPresent passes --mmproj only when the library linked a
	// projector.
	VisionProjectorIfPresent Vision = "projector_if_present"
	// VisionNone passes neither flag.
	VisionNone Vision = "none"
)

// Quant names the quantization that config.json of a checkpoint must state.
type Quant string

const (
	// QuantAny checks no quantization. It is the value of the recipes that
	// take a checkpoint in any form.
	QuantAny Quant = ""
	// QuantNVFP4 accepts a Model Optimizer quant_algo of MIXED_PRECISION or one
	// that holds NVFP4 in any letter case, and compressed-tensors
	// nvfp4-pack-quantized. The converter decides by tensor, so this check is advice.
	QuantNVFP4 Quant = "nvfp4"
	// QuantNVFP4ModelOptMixed accepts Model Optimizer MIXED_PRECISION in the
	// top-level quantization_config only, which is the export that Meta's
	// release uses.
	QuantNVFP4ModelOptMixed Quant = "nvfp4_modelopt_mixed"
)

// Shards names the weight files that the converter reads from a checkpoint folder.
type Shards string

const (
	// ShardsNumbered is the numbered shard pattern model-NNNNN-of-NNNNN.safetensors.
	// The converter reads a folder of these shards and refuses a single model.safetensors.
	ShardsNumbered Shards = "numbered"
)

// FileRule is the files that the converter needs in a checkpoint folder before it
// converts anything. Prep checks the names only. The zero value checks nothing.
type FileRule struct {
	// Shards is the shard pattern that the folder must hold at least one of. The
	// zero value checks no shard.
	Shards Shards
	// Required lists the names of the files that the folder must hold, in the order
	// of the check. A directory with a name does not count.
	Required []string
}

// isZero reports whether the rule checks nothing.
func (f FileRule) isZero() bool {
	return f.Shards == "" && len(f.Required) == 0
}

// ConfigRule is what config.json of a checkpoint must state for the recipe. Prep
// reads it before a job starts. The zero value checks nothing.
type ConfigRule struct {
	// TextModelType is the model_type of the text config: text_config.model_type,
	// or model_type when there is no text_config.
	TextModelType string
	// TextAbsent lists the keys of the text config that must be absent.
	TextAbsent []string
	// TextInts lists the keys of the text config whose value must be this whole
	// number.
	TextInts map[string]int64
	// Quant is the quantization that config.json must state.
	Quant Quant
}

// isZero reports whether the rule checks nothing.
func (c ConfigRule) isZero() bool {
	return c.TextModelType == "" && len(c.TextAbsent) == 0 && len(c.TextInts) == 0 && c.Quant == QuantAny
}

// Recipe is one way to convert a source. A recipe holds data only. The argument
// builder turns it into the arguments of the converter.
type Recipe struct {
	// ID names the recipe, such as "gguf-deepseek41". It has lowercase
	// letters, digits and "-" only.
	ID string
	// Source is the kind of source that the recipe converts.
	Source SourceKind
	// Architectures lists the values that the source must have. For a GGUF
	// source it is general.architecture. For a checkpoint it is model_type of
	// config.json.
	Architectures []string
	// EngineVersions lists the Basalt versions whose converter takes the
	// arguments of the recipe.
	EngineVersions []string
	// Vision says how the vision projector is passed.
	Vision Vision
	// Workers is the value of --workers. Zero passes no --workers.
	Workers int
	// SizeFactor is the ratio of the expected pack to the source size. The
	// estimate is the source size times this factor.
	SizeFactor float64
	// MinFreeRAM is the free RAM that a start needs, in bytes.
	MinFreeRAM int64
	// Measured is true when a conversion with this recipe ran to a working pack
	// on an RTX Spark. Until then the workbench says that the recipe is not
	// tested.
	Measured bool
	// FieldNotes lists the field notes that the recipe depends on.
	FieldNotes []string
	// Config is what config.json of a checkpoint must state. The zero value
	// checks nothing.
	Config ConfigRule
	// Files is what the folder of a checkpoint must hold. The zero value checks
	// nothing. A rule is set only where the converter's own code path reads the
	// file, and the source of the rule is named beside the recipe.
	Files FileRule
	// GGUFArchitectures lists the general.architecture values of GGUF files of
	// the family. Such a file is offered the recipe and is always refused with
	// prep_source_not_nvfp4, because the converter takes the family only as a
	// checkpoint.
	GGUFArchitectures []string
}

// recipeTable is the list of the recipes, in the order that the workbench
// shows them. Every row is not measured yet.
var recipeTable = []Recipe{
	{
		ID:             "gguf-deepseek41",
		Source:         SourceGGUF,
		Architectures:  []string{"deepseek41"},
		EngineVersions: engineVersions,
		Vision:         VisionProjectorIfPresent,
		Workers:        0,
		SizeFactor:     sizeFactor,
		MinFreeRAM:     minFreeRAM,
		Measured:       false,
		FieldNotes:     fieldNotes,
	},
	{
		ID:             "gguf-glm5next",
		Source:         SourceGGUF,
		Architectures:  []string{"glm5-next"},
		EngineVersions: engineVersions,
		Vision:         VisionProjectorIfPresent,
		Workers:        0,
		SizeFactor:     sizeFactor,
		MinFreeRAM:     minFreeRAM,
		Measured:       false,
		FieldNotes:     fieldNotes,
	},
	{
		ID:             "checkpoint-qwen4moe",
		Source:         SourceCheckpoint,
		Architectures:  []string{"qwen4_moe", "qwen4_moe_text", "qwen4_exp", "qwen4_exp_text", "qwen4", "qwen4_text"},
		EngineVersions: engineVersions,
		Vision:         VisionNone,
		Workers:        checkpointWorkers,
		SizeFactor:     sizeFactor,
		MinFreeRAM:     minFreeRAM,
		Measured:       false,
		FieldNotes:     fieldNotes,
		// The shards come from Checkpoint, which takes the numbered pattern
		// (checkpoint.py, line 42; convert_sources.py, from_checkpoint, line 77). No
		// tokenizer file is named: tokenizer_kv takes tokenizer.json or tiktoken.model
		// (checkpoint.py, lines 78 to 83).
		Files: FileRule{Shards: ShardsNumbered},
	},
	{
		ID:             "checkpoint-deepseek41",
		Source:         SourceCheckpoint,
		Architectures:  []string{"deepseek_v41"},
		EngineVersions: engineVersions,
		Vision:         VisionNone,
		Workers:        checkpointWorkers,
		SizeFactor:     sizeFactor,
		MinFreeRAM:     minFreeRAM,
		Measured:       false,
		FieldNotes:     fieldNotes,
		// The shards are named by model.safetensors.index.json, which Shards reads
		// (checkpoint_deepseek41.py, lines 167 and 171). The build reads the two
		// tokenizer files without a guard (checkpoint_deepseek41.py, lines 544 and
		// 545, and deepseek41_release.py, lines 98 and 99).
		Files: FileRule{Required: []string{"model.safetensors.index.json", "tokenizer.json", "tokenizer_config.json"}},
	},
	{
		ID:             "checkpoint-qwen35",
		Source:         SourceCheckpoint,
		Architectures:  []string{"qwen3_5", "qwen3_5_text"},
		EngineVersions: engineVersions,
		Vision:         VisionNone,
		Workers:        checkpointWorkers,
		SizeFactor:     qwen35SizeFactor,
		MinFreeRAM:     minFreeRAM,
		Measured:       false,
		FieldNotes:     fieldNotes,
		// The GDN geometry is the 27B one. The converter refuses any other
		// size of the family, so the check names the key that differs.
		Config: ConfigRule{
			TextModelType: "qwen3_5_text",
			TextAbsent:    []string{"num_experts", "hc_count"},
			TextInts: map[string]int64{
				"linear_num_key_heads":   16,
				"linear_num_value_heads": 48,
				"linear_key_head_dim":    128,
				"linear_value_head_dim":  128,
			},
			Quant: QuantNVFP4,
		},
		// The shards come from Checkpoint (checkpoint.py, line 42). tokenizer_kv
		// (checkpoint.py, lines 81, 84 and 85) reads tokenizer.json and
		// tokenizer_config.json at the folder root.
		Files:             FileRule{Shards: ShardsNumbered, Required: []string{"tokenizer.json", "tokenizer_config.json"}},
		GGUFArchitectures: []string{"qwen35"},
	},
	{
		ID:             "checkpoint-museglimmer",
		Source:         SourceCheckpoint,
		Architectures:  []string{"muse_glimmer"},
		EngineVersions: engineVersions,
		Vision:         VisionNone,
		// The converter's Muse Glimmer build has no worker pool, so the recipe
		// passes no --workers.
		Workers:    0,
		SizeFactor: sizeFactor,
		MinFreeRAM: minFreeRAM,
		Measured:   false,
		FieldNotes: fieldNotes,
		// The converter reads the top-level quantization_config only.
		Config: ConfigRule{
			TextModelType: "muse_glimmer_text",
			Quant:         QuantNVFP4ModelOptMixed,
		},
		// The shards come from Checkpoint (checkpoint.py, line 42), and the tokenizer
		// from tokenizer_kv, as for the Qwen3.5 recipe (checkpoint_museglimmer.py,
		// line 315).
		Files: FileRule{Shards: ShardsNumbered, Required: []string{"tokenizer.json", "tokenizer_config.json"}},
	},
}

// clone returns a copy of r whose slices and maps the caller may change.
func (r Recipe) clone() Recipe {
	r.Architectures = slices.Clone(r.Architectures)
	r.EngineVersions = slices.Clone(r.EngineVersions)
	r.FieldNotes = slices.Clone(r.FieldNotes)
	r.GGUFArchitectures = slices.Clone(r.GGUFArchitectures)
	r.Config.TextAbsent = slices.Clone(r.Config.TextAbsent)
	r.Config.TextInts = maps.Clone(r.Config.TextInts)
	r.Files.Required = slices.Clone(r.Files.Required)
	return r
}

// Recipes returns a fresh copy of the recipe table. A change to the result does
// not change the table.
func Recipes() []Recipe {
	out := make([]Recipe, len(recipeTable))
	for i, r := range recipeTable {
		out[i] = r.clone()
	}
	return out
}

// RecipeByID returns the recipe with the ID, and false when there is none.
func RecipeByID(id string) (Recipe, bool) {
	for _, r := range recipeTable {
		if r.ID == id {
			return r.clone(), true
		}
	}
	return Recipe{}, false
}

// Applies reports whether the recipe converts the source with the Basalt version.
func (r Recipe) Applies(src Source, engineVersion string) bool {
	return r.Source == src.Kind &&
		slices.Contains(r.Architectures, src.Architecture) &&
		slices.Contains(r.EngineVersions, engineVersion)
}

// Offers reports whether the workbench offers the recipe for the source. That is
// when the recipe converts the source, or when it refuses a GGUF file of its family.
func (r Recipe) Offers(src Source, engineVersion string) bool {
	return r.Applies(src, engineVersion) || r.refusesGGUF(src, engineVersion)
}

// refusesGGUF reports whether the source is a GGUF file whose architecture the
// recipe names in GGUFArchitectures, with a Basalt version the recipe lists.
func (r Recipe) refusesGGUF(src Source, engineVersion string) bool {
	return src.Kind == SourceGGUF &&
		slices.Contains(r.GGUFArchitectures, src.Architecture) &&
		slices.Contains(r.EngineVersions, engineVersion)
}

// ForSource returns the recipes that are offered for the source with the Basalt
// version, in table order.
func ForSource(src Source, engineVersion string) []Recipe {
	var out []Recipe
	for _, r := range recipeTable {
		if r.Offers(src, engineVersion) {
			out = append(out, r.clone())
		}
	}
	return out
}
