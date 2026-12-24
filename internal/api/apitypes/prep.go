package apitypes

import "time"

// The topics of the prep jobs.
const (
	// TopicPrepJob is the topic of the event that a prep job sends when it
	// changes: a phase starts, the progress moves (at most twice a second), or
	// the output changes. Its data is a PrepJob.
	TopicPrepJob = "prep.job"
	// TopicPrepJobFinished is the topic of the last event of a job, when it is
	// done, failed, cancelled or interrupted. Its data is the PrepJob.
	TopicPrepJobFinished = "prep.job.finished"
)

// The kinds of source that a recipe converts.
const (
	// PrepSourceGGUF is a GGUF model file.
	PrepSourceGGUF = "gguf"
	// PrepSourceCheckpoint is a folder of safetensors files.
	PrepSourceCheckpoint = "checkpoint"
)

// The states of a prep job.
const (
	// PrepJobRunning is a job that has not ended.
	PrepJobRunning = "running"
	// PrepJobDone is a job that published its pack.
	PrepJobDone = "done"
	// PrepJobFailed is a job that stopped on an error. Its code says which.
	PrepJobFailed = "failed"
	// PrepJobCancelled is a job that the user cancelled.
	PrepJobCancelled = "cancelled"
	// PrepJobInterrupted is a job that the daemon found unfinished after a restart.
	PrepJobInterrupted = "interrupted"
)

// The phases of a running prep job.
const (
	// PrepPhasePreflight is the phase before the converter starts.
	PrepPhasePreflight = "preflight"
	// PrepPhaseConverter is the phase in which the converter is made ready.
	PrepPhaseConverter = "converter"
	// PrepPhaseConvert is the phase in which the converter runs.
	PrepPhaseConvert = "convert"
	// PrepPhaseVerify is the phase in which the pack is checked.
	PrepPhaseVerify = "verify"
	// PrepPhasePublish is the phase in which the pack gets its names in the
	// models folder.
	PrepPhasePublish = "publish"
)

// The states of the converter of a Basalt version.
const (
	// PrepConverterReady means that a converter for the version is on disk.
	PrepConverterReady = "ready"
	// PrepConverterDownload means that a converter needs a download first.
	PrepConverterDownload = "download"
	// PrepConverterNotSupported means that Spork has no converter for the version.
	PrepConverterNotSupported = "not_supported"
	// PrepConverterNoEngine means that no Basalt copy is installed.
	PrepConverterNoEngine = "no_engine"
)

// The notices of a plan. A notice does not stop a start.
const (
	// PrepNoticeNoDrafter says that a converted pack has no tuned drafter.
	PrepNoticeNoDrafter = "no_drafter"
	// PrepNoticeUnmeasuredRecipe says that the recipe was not run on the reference machine.
	PrepNoticeUnmeasuredRecipe = "unmeasured_recipe"
	// PrepNoticeConverterDownload says that the converter is downloaded at the start.
	PrepNoticeConverterDownload = "converter_download"
	// PrepNoticeRAMUnknown says that the free RAM could not be read.
	PrepNoticeRAMUnknown = "ram_unknown"
	// PrepNoticeSpaceUnknown says that the free space could not be read.
	PrepNoticeSpaceUnknown = "space_unknown"
	// PrepNoticeRAMFloorUnmeasured says that little RAM is free, on a system where the need of a
	// conversion is not measured. The start is not stopped.
	PrepNoticeRAMFloorUnmeasured = "ram_floor_unmeasured"
)

// The codes of a failed or cancelled job, in PrepJob.Code.
const (
	// PrepFailureCancelled means that the user cancelled the job.
	PrepFailureCancelled = "cancelled"
	// PrepFailureInterrupted means that the daemon stopped during the job.
	PrepFailureInterrupted = "interrupted"
	// PrepFailureConverterMissing means that no converter exists for the version.
	PrepFailureConverterMissing = "converter_missing"
	// PrepFailureConverterDownload means that the converter download failed.
	PrepFailureConverterDownload = "converter_download_failed"
	// PrepFailureConverterVerify means that a downloaded converter file does not match its pin.
	PrepFailureConverterVerify = "converter_verify_failed"
	// PrepFailureConverter means that the converter stopped with an error.
	PrepFailureConverter = "converter_failed"
	// PrepFailureVerify means that the pack did not pass verification.
	PrepFailureVerify = "verify_failed"
	// PrepFailurePublish means that the pack could not get its names in the models folder.
	PrepFailurePublish = "publish_failed"
	// PrepFailureOutputExists means that a pack with the name is already there.
	PrepFailureOutputExists = "output_exists"
	// PrepFailureInternal means that Spork failed for a reason that the user cannot act on.
	PrepFailureInternal = "internal_error"
)

// PrepWarningSlowerPack is the warning of a job whose pack the converter says is
// slower than an official pack. It is the upstream form of the drafter notice.
const PrepWarningSlowerPack = "slower_pack"

// PrepRecipe is one recipe of the table.
type PrepRecipe struct {
	// ID names the recipe.
	ID string `json:"id"`
	// Source is PrepSourceGGUF or PrepSourceCheckpoint.
	Source string `json:"source"`
	// Architectures lists the values of the source that the recipe accepts.
	Architectures []string `json:"architectures"`
	// EngineVersions lists the Basalt versions that the recipe supports.
	EngineVersions []string `json:"engine_versions"`
	// Measured is true when the recipe ran to a working pack on the reference machine.
	Measured bool `json:"measured"`
	// FieldNotes lists the field notes that the recipe depends on.
	FieldNotes []string `json:"field_notes"`
}

// PrepSource is a model that prep can convert.
type PrepSource struct {
	// ModelID is the ID of the model in the library.
	ModelID string `json:"model_id"`
	// Title is the name that the workbench shows.
	Title string `json:"title"`
	// Source is PrepSourceGGUF or PrepSourceCheckpoint.
	Source string `json:"source"`
	// SizeBytes is the total size of the files of the model.
	SizeBytes int64 `json:"size_bytes"`
	// Architecture is the architecture of the model as the library reads it.
	Architecture string `json:"architecture"`
	// Recipes lists the IDs of the recipes that apply with the default copy.
	Recipes []string `json:"recipes"`
}

// PrepEngine is the Basalt copy that prep uses.
type PrepEngine struct {
	// Version is the version of the copy. It is empty when there is no copy.
	Version string `json:"version"`
	// Converter is a PrepConverter value.
	Converter string `json:"converter"`
}

// PrepOverview is the state of prep that the workbench shows.
type PrepOverview struct {
	// Engine is the Basalt copy and the state of its converter.
	Engine PrepEngine `json:"engine"`
	// Recipes lists every recipe of the table.
	Recipes []PrepRecipe `json:"recipes"`
	// Sources lists the models that prep can convert.
	Sources []PrepSource `json:"sources"`
	// Jobs lists the jobs, the running one first.
	Jobs []PrepJob `json:"jobs"`
}

// PrepRequest asks for a plan or starts a job.
type PrepRequest struct {
	// ModelID is the ID of the model to convert.
	ModelID string `json:"model_id"`
	// RecipeID is the ID of the recipe to run.
	RecipeID string `json:"recipe_id"`
}

// PrepBlocker is a reason that a start is refused.
type PrepBlocker struct {
	// Code is one of the CodePrep values.
	Code string `json:"code"`
	// Detail holds the values of the code, or an empty object.
	Detail map[string]any `json:"detail"`
}

// PrepPlan is what a start would do. It says what blocks the start.
type PrepPlan struct {
	// ModelID is the ID of the model to convert.
	ModelID string `json:"model_id"`
	// RecipeID is the ID of the recipe to run.
	RecipeID string `json:"recipe_id"`
	// EngineVersion is the version of the Basalt copy. It is empty when there is no copy.
	EngineVersion string `json:"engine_version"`
	// OutputName is the stem of the pack.
	OutputName string `json:"output_name"`
	// OutputPath is the path of the first file of the pack in the models folder.
	OutputPath string `json:"output_path"`
	// SourceBytes is the total size of the source.
	SourceBytes int64 `json:"source_bytes"`
	// EstimateBytes is the expected size of the pack.
	EstimateBytes int64 `json:"estimate_bytes"`
	// NeedFreeBytes is the free space that a start needs.
	NeedFreeBytes int64 `json:"need_free_bytes"`
	// FreeBytes is the free space of the models folder, or null when unknown.
	FreeBytes *int64 `json:"free_bytes" tstype:"number | null,required"`
	// NeedRAMBytes is the free RAM that a start needs, or 0 when the need is not known.
	NeedRAMBytes int64 `json:"need_ram_bytes"`
	// AvailableRAMBytes is the free RAM, or null when unknown.
	AvailableRAMBytes *int64 `json:"available_ram_bytes" tstype:"number | null,required"`
	// EstimateSeconds is the time that earlier jobs of the recipe took, or null when there is none.
	EstimateSeconds *int64 `json:"estimate_seconds" tstype:"number | null,required"`
	// LoadedModels is the number of engine instances that may run.
	LoadedModels int `json:"loaded_models"`
	// Command is the converter command line, without secrets.
	Command []string `json:"command"`
	// Notices lists the notices of the plan.
	Notices []string `json:"notices"`
	// Blockers lists the reasons that a start is refused.
	Blockers []PrepBlocker `json:"blockers"`
}

// PrepJob is one prep job, running or ended.
type PrepJob struct {
	// ID names the job.
	ID string `json:"id"`
	// ModelID is the ID of the source model.
	ModelID string `json:"model_id"`
	// SourceTitle is the name of the source model.
	SourceTitle string `json:"source_title"`
	// RecipeID is the ID of the recipe that the job runs.
	RecipeID string `json:"recipe_id"`
	// EngineVersion is the version of the Basalt copy that the job used.
	EngineVersion string `json:"engine_version"`
	// OutputName is the stem of the pack.
	OutputName string `json:"output_name"`
	// OutputPath is the path of the first file of the pack, once it is published.
	OutputPath string `json:"output_path"`
	// State is a PrepJob state.
	State string `json:"state"`
	// Phase is a PrepPhase value. It is empty when the job has ended.
	Phase string `json:"phase"`
	// DoneBytes is the work done in the phase.
	DoneBytes int64 `json:"done_bytes"`
	// TotalBytes is the work of the phase: the estimate in convert, the pack
	// bytes in verify, and the download size in converter.
	TotalBytes int64 `json:"total_bytes"`
	// Section is the name of the section that the converter wrote last.
	Section string `json:"section"`
	// LogTail holds the last lines of the converter output, without the lines that hold the path of a folder.
	LogTail []string `json:"log_tail"`
	// Warnings lists the warnings of the job, such as PrepWarningSlowerPack.
	Warnings []string `json:"warnings"`
	// Code is a PrepFailure value. It is empty when the job did not fail.
	Code string `json:"code"`
	// Message is the reason for people. A failure of Spork has a fixed text. A
	// failure of the converter carries its last error line, at most 300 characters.
	// The line can name a file of the model and never the path of a folder. The
	// workbench shows it as plain text.
	Message string `json:"message"`
	// Detail holds the last lines of the converter output of a failure, without the
	// lines that hold the path of a folder. It is empty for a job from the history.
	Detail string `json:"detail"`
	// PackBytes is the size of the pack when it was verified.
	PackBytes int64 `json:"pack_bytes"`
	// StartedAt is when the job started.
	StartedAt time.Time `json:"started_at"`
	// EndedAt is when the job ended, or null while it runs.
	EndedAt *time.Time `json:"ended_at" tstype:"string /* RFC 3339 */ | null,required"`
}

// PrepJobList lists the jobs of prep.
type PrepJobList struct {
	// Jobs lists the jobs, newest first, at most 20. The running job comes first.
	Jobs []PrepJob `json:"jobs"`
}

// The codes of the routes of prep. Each comment gives the status and the detail.
const (
	// CodePrepRecipeNotFound means that no recipe has the ID. It is a 404.
	CodePrepRecipeNotFound = "prep_recipe_not_found"
	// CodePrepSourceNotFound means that the library holds no model with the ID. It is a 404.
	CodePrepSourceNotFound = "prep_source_not_found"
	// CodePrepRecipeNotForSource means that the recipe does not convert the source. It is a 409.
	CodePrepRecipeNotForSource = "prep_recipe_not_for_source"
	// CodePrepJobRunning means that a job runs. It is a 409 with the detail "job".
	CodePrepJobRunning = "prep_job_running"
	// CodePrepJobNotFound means that no job has the ID. It is a 404.
	CodePrepJobNotFound = "prep_job_not_found"
	// CodePrepJobEnded means that the job has already ended. It is a 409.
	CodePrepJobEnded = "prep_job_ended"
	// CodePrepModelLoaded means that an engine instance may run. It is a 409 with the detail "instances".
	CodePrepModelLoaded = "prep_model_loaded"
	// CodePrepRAMLow means that the free RAM is below the need. It is a 409 with the details "available_bytes" and "need_bytes".
	CodePrepRAMLow = "prep_ram_low"
	// CodePrepNoSpace means that the free space is below the need. It is a 409 with the details "free_bytes" and "need_bytes".
	CodePrepNoSpace = "prep_no_space"
	// CodePrepNoModelsFolder means that no models folder is set. It is a 409.
	CodePrepNoModelsFolder = "prep_no_models_folder"
	// CodePrepOutputExists means that a pack with the name is already there. It is a 409 with the detail "name".
	CodePrepOutputExists = "prep_output_exists"
	// CodePrepNoEngine means that no Basalt copy is installed. It is a 409.
	CodePrepNoEngine = "prep_no_engine"
	// CodePrepSourceUnreadable means that a file of the model is missing or cannot be read. It is a 409 with the detail "file", the base name of the file.
	CodePrepSourceUnreadable = "prep_source_unreadable"
	// CodePrepNameReserved means that the pack name is a Windows device name. It is a 409 with the detail "name".
	CodePrepNameReserved = "prep_name_reserved"
	// CodePrepNoHardLink means that the models folder cannot hold a pack that Spork publishes safely, because a hard link fails there. It is a 409.
	CodePrepNoHardLink = "prep_no_hard_link"
	// CodePrepConverterMissing means that Spork has no converter for the version. It is a 409 with the detail "version".
	CodePrepConverterMissing = "prep_converter_missing"
	// CodePrepSourceNotNVFP4 means that config.json of the checkpoint does not name the quantization that the recipe takes, or the source is a GGUF file. It is a 409 with the details "need" and "found". The values are PrepNeedNVFP4, PrepNeedNVFP4ModelOptMixed, and PrepFoundGGUF, PrepFoundNone or PrepFoundOther.
	CodePrepSourceNotNVFP4 = "prep_source_not_nvfp4"
	// CodePrepSourceShapeUnsupported means that the checkpoint is a size of the model family that the converter does not take. It is a 409 with the detail "key", the name of the config key that differs.
	CodePrepSourceShapeUnsupported = "prep_source_shape_unsupported"
	// CodePrepSourceFileMissing means that the checkpoint folder lacks a file that the converter needs. It is a 409 with the details "file" and "need". The value of "file" is the name of the file, or PrepFileShardPattern for the numbered shards. The values of "need" are PrepNeedNumberedShards and PrepNeedFile.
	CodePrepSourceFileMissing = "prep_source_file_missing"
	// CodePrepSourceDraftHeadUnused means that the draft head of the checkpoint is in a weights file that the converter does not use. It is a 409 with the detail "file", the name of that file relative to the checkpoint folder.
	CodePrepSourceDraftHeadUnused = "prep_source_draft_head_unused"
	// CodePrepSourceVisionMissing means that config.json of the checkpoint has no vision_config object, and the converter needs one. It is a 409.
	CodePrepSourceVisionMissing = "prep_source_vision_missing"
	// CodePrepSourceVisionUnsupported means that a key of vision_config is missing or has a value that the converter does not take. It is a 409 with the detail "key", the name of the key in vision_config.
	CodePrepSourceVisionUnsupported = "prep_source_vision_unsupported"
	// CodePrepSourcePreprocessorInvalid means that the converter cannot use preprocessor_config.json of the checkpoint. It is a 409 with the details "file" and "key". The value of "key" is the key that is missing or wrong, or "" when the file is not a JSON object.
	CodePrepSourcePreprocessorInvalid = "prep_source_preprocessor_invalid"
	// CodePrepSourceVisionTensor means that the converter cannot use a vision tensor of the checkpoint. It is a 409 with the details "tensor", "problem" and "file". The values of "problem" are PrepTensorMissing, PrepTensorType and PrepTensorShape. The value of "file" is the weights file relative to the checkpoint folder, or "" for a missing tensor.
	CodePrepSourceVisionTensor = "prep_source_vision_tensor"
)

// The values of the "problem" detail of CodePrepSourceVisionTensor.
const (
	// PrepTensorMissing means that no weights file holds the tensor.
	PrepTensorMissing = "missing"
	// PrepTensorType means that the converter does not read the type of the tensor.
	PrepTensorType = "type"
	// PrepTensorShape means that the converter does not take the shape of the tensor.
	PrepTensorShape = "shape"
)

// PrepFileShardPattern is the "file" detail of a missing numbered shard. It names the pattern of the shards
// that the converter reads, with N for each digit.
const PrepFileShardPattern = "model-NNNNN-of-NNNNN.safetensors"

// The values of the "need" detail of CodePrepSourceFileMissing.
const (
	// PrepNeedNumberedShards names the numbered weight shards that the converter reads.
	PrepNeedNumberedShards = "numbered_shards"
	// PrepNeedFile names a file that the converter reads by its name.
	PrepNeedFile = "file"
)

// The values of the details of CodePrepSourceNotNVFP4. Each is a fixed word, so no
// text of a file reaches the answer.
const (
	// PrepNeedNVFP4 names an NVFP4 checkpoint of any exporter that the recipe accepts.
	PrepNeedNVFP4 = "nvfp4"
	// PrepNeedNVFP4ModelOptMixed names a checkpoint that NVIDIA Model Optimizer exported with MIXED_PRECISION.
	PrepNeedNVFP4ModelOptMixed = "nvfp4_modelopt_mixed"
	// PrepFoundGGUF means that the source is a GGUF file.
	PrepFoundGGUF = "gguf"
	// PrepFoundNone means that config.json names no quantization.
	PrepFoundNone = "none"
	// PrepFoundOther means that config.json names a quantization that the recipe does not take.
	PrepFoundOther = "other"
)
