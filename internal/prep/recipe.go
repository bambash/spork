package prep

import (
	"maps"
	"slices"
)

// The values that every recipe shares. They are not measured yet, so each one
// names its own reason. Change a value here, not in the table.
const (
	// minFreeRAM is the free RAM that a start needs. It is not measured: the
	// hardware run of the owner sets the real value. On Linux it gives a
	// notice and stops no start.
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
// of the recipes. The list goes from the oldest version to the newest, and the
// workbench shows it in this order. The list is not measured: a version is added
// only after a run on the reference machine.
var engineVersions = []string{"0.10.0", "0.11.0"}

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
	// of the check. A name is a path relative to the folder, with "/" between the
	// parts. A directory with a name does not count.
	Required []string
	// Tokenizer lists the layouts that the converter takes for the tokenizer. A layout
	// is met when every name in it is a file. One layout must be met. Each name is a
	// path relative to the folder, with "/" between the parts. The layouts are tried in
	// order, so a subfolder is read only when the layouts before it are not met.
	Tokenizer [][]string
}

// isZero reports whether the rule checks nothing.
func (f FileRule) isZero() bool {
	return f.Shards == "" && len(f.Required) == 0 && len(f.Tokenizer) == 0
}

// tokenizerLayouts returns the tokenizer layouts that tokenizer_kv takes
// (checkpoint.py, lines 78 to 85), in the order that the function tries them:
//
//   - tokenizer.json and tokenizer_config.json in the top folder: the first branch,
//     with the top folder as the tokenizer folder.
//   - tiktoken.model and tokenizer_config.json in the top folder: the branch that runs
//     when the top folder has no tokenizer.json and has tiktoken.model.
//   - tokenizer-compat/tokenizer.json and tokenizer-compat/tokenizer_config.json: the
//     first branch with tokenizer-compat/ as the tokenizer folder.
//   - tokenizer-compat/tokenizer.json and tokenizer_config.json in the top folder: the
//     same branch, where the config falls back to the top folder.
//
// The function returns a new slice each time, so a recipe owns its copy.
func tokenizerLayouts() [][]string {
	return [][]string{
		{"tokenizer.json", "tokenizer_config.json"},
		{"tiktoken.model", "tokenizer_config.json"},
		{"tokenizer-compat/tokenizer.json", "tokenizer-compat/tokenizer_config.json"},
		{"tokenizer-compat/tokenizer.json", "tokenizer_config.json"},
	}
}

// cloneLayouts returns a copy of the layouts.
func cloneLayouts(layouts [][]string) [][]string {
	if layouts == nil {
		return nil
	}
	out := make([][]string, len(layouts))
	for i, l := range layouts {
		out[i] = slices.Clone(l)
	}
	return out
}

// PinnedRule is what the converter code of the listed Basalt versions needs from a
// checkpoint beyond its FileRule. Each part was read in the code of these versions. A
// later converter can need less, so no part is checked for another version (D1643-2).
type PinnedRule struct {
	// Versions lists the Basalt versions whose converter code was read for the rule.
	Versions []string
	// WithVision lists the files that the top folder must hold when config.json has a
	// vision_config. The converter reads them after it wrote the largest section.
	WithVision []string
	// DraftHead is the start of the names of the draft-head tensors. When a weights file
	// that is no numbered shard holds such a tensor, a numbered shard must hold one too.
	// The converter skips these tensors in any other file, and then stops.
	DraftHead string
	// Vision is what the converter needs for the vision part. A checkpoint without a vision
	// part is refused when it is set (D1661).
	Vision VisionRule
}

// appliesTo reports whether the rule was read for the Basalt version.
func (p PinnedRule) appliesTo(version string) bool { return slices.Contains(p.Versions, version) }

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
	// Pinned is the rule of the converter code that the listed Basalt versions were read
	// for. The zero value checks nothing.
	Pinned PinnedRule
	// GGUFArchitectures lists the general.architecture values of GGUF files of
	// the family. Such a file is offered the recipe and is always refused with
	// prep_source_not_nvfp4, because the converter takes the family only as a
	// checkpoint.
	GGUFArchitectures []string
}

// recipeTable is the list of the recipes, in the order that the workbench
// shows them. Every row is not measured yet. The line numbers are the same in
// every listed Basalt version, unless a comment gives one for each.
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
		// The shards come from Checkpoint, in the top folder or in tensors/
		// (checkpoint_file.py, lines 41 and 42). Checkpoint reads config.json
		// (checkpoint_file.py, lines 36 to 38). The tokenizer comes from model_kv, which
		// calls tokenizer_kv (checkpoint.py, lines 177 and 278, and 70 to 86).
		Files: FileRule{
			Shards:    ShardsNumbered,
			Required:  []string{"config.json"},
			Tokenizer: tokenizerLayouts(),
		},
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
		// Shards reads config.json and model.safetensors.index.json in the top folder
		// only (checkpoint_deepseek41.py, lines 167 and 171). The build and the release
		// reader read tokenizer.json and tokenizer_config.json in the top folder only,
		// with no alternative layout (checkpoint_deepseek41.py, lines 544 and 545;
		// deepseek41_release.py, lines 98 and 99).
		Files: FileRule{Required: []string{"config.json", "model.safetensors.index.json", "tokenizer.json", "tokenizer_config.json"}},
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
		// The shards come from Checkpoint (checkpoint_file.py, lines 41 and 42). The
		// tokenizer comes from tokenizer_kv (checkpoint.py, lines 70 to 86).
		Files: FileRule{Shards: ShardsNumbered, Tokenizer: tokenizerLayouts()},
		// mmproj reads preprocessor_config.json after the gguf section
		// (checkpoint_qwen35.py, line 587). Checkpoint keeps only the tensors of the
		// shards in its order (checkpoint_file.py), and _check_complete always needs
		// mtp.* tensors (checkpoint_qwen35.py, lines 224 to 238). mmproj runs for every
		// checkpoint of the recipe, and no option skips it (checkpoint_qwen35.py, lines 582
		// to 626 and 862).
		Pinned: PinnedRule{
			// The versions are written out, because each one needs its own read of the code
			// (D1677).
			Versions:   []string{"0.10.0", "0.11.0"},
			WithVision: []string{"preprocessor_config.json"},
			DraftHead:  "mtp.",
			Vision:     qwen35Vision(),
		},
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
		// The converter of 0.11.0 also takes an unquantized checkpoint and writes an 8-bit
		// pack. This recipe is for the NVFP4 one only (D1677).
		// The converter reads the top-level quantization_config only.
		Config: ConfigRule{
			TextModelType: "muse_glimmer_text",
			Quant:         QuantNVFP4ModelOptMixed,
		},
		// The shards come from Checkpoint (checkpoint_file.py, lines 41 and 42). The
		// tokenizer comes from tokenizer_kv (checkpoint.py, lines 70 to 86), called at
		// checkpoint_museglimmer.py, line 315 in 0.10.0 and line 403 in 0.11.0.
		Files: FileRule{Shards: ShardsNumbered, Tokenizer: tokenizerLayouts()},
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
	r.Files.Tokenizer = cloneLayouts(r.Files.Tokenizer)
	r.Pinned.Versions = slices.Clone(r.Pinned.Versions)
	r.Pinned.WithVision = slices.Clone(r.Pinned.WithVision)
	r.Pinned.Vision = r.Pinned.Vision.clone()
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
