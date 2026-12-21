package prep

import "slices"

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
	},
}

// clone returns a copy of r whose slices the caller may change.
func (r Recipe) clone() Recipe {
	r.Architectures = slices.Clone(r.Architectures)
	r.EngineVersions = slices.Clone(r.EngineVersions)
	r.FieldNotes = slices.Clone(r.FieldNotes)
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

// ForSource returns the recipes that apply to the source with the Basalt version,
// in table order.
func ForSource(src Source, engineVersion string) []Recipe {
	var out []Recipe
	for _, r := range recipeTable {
		if r.Applies(src, engineVersion) {
			out = append(out, r.clone())
		}
	}
	return out
}
