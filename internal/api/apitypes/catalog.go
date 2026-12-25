package apitypes

// Catalog is the answer of GET /api/v1/catalog: the models that Spork knows
// to run, how fast they ran and where, and the source of every claim. It is
// also the form of the catalog file that ships inside Spork.
type Catalog struct {
	// SchemaVersion is the version of this form. Spork reads only the
	// version that it was built with.
	SchemaVersion int `json:"schema_version"`
	// Version is the version of the content, 1 or more. A newer catalog has
	// a higher version.
	Version int `json:"version"`
	// Families are the model families, at most 64.
	Families []CatalogFamily `json:"families"`
}

// CatalogFamily is one model with all its variants.
type CatalogFamily struct {
	// ID names the family, such as "heron-7b": lower-case letters, digits,
	// "-" and ".". It is unique in the catalog.
	ID string `json:"id"`
	// Name is the name that people read.
	Name string `json:"name"`
	// GoodAt says what the model is good at. It is empty when the catalog
	// makes no such claim.
	GoodAt string `json:"good_at"`
	// GoodAtProvenance is the source of GoodAt. It is null when GoodAt is
	// empty.
	GoodAtProvenance *CatalogProvenance `json:"good_at_provenance" tstype:"CatalogProvenance | null,required"`
	// Variants are the variants of the family, 1 to 16.
	Variants []CatalogVariant `json:"variants"`
}

// CatalogVariant is a family in one format and one quantisation, verified
// with one engine.
type CatalogVariant struct {
	// ID names the variant. It is unique in the catalog, among the families
	// too.
	ID string `json:"id"`
	// Format is the format of the files, as in Model.Format: "basalt_pack",
	// "gguf" or "safetensors". It is the format that Engine serves.
	Format string `json:"format"`
	// Quant is the quantisation, such as "Q4_K_M", or empty.
	Quant string `json:"quant"`
	// Engine is the ID of the engine that the variant was verified with, as
	// in Model.Engine.
	Engine string `json:"engine"`
	// EngineProvenance is the source of the claim that the variant runs on
	// Engine.
	EngineProvenance CatalogProvenance `json:"engine_provenance"`
	// Download is where the files come from, in the terms of
	// HubDownloadRequest. It is null when the catalog records no source:
	// the workbench then offers no download.
	Download *CatalogDownload `json:"download" tstype:"CatalogDownload | null,required"`
	// Memory holds the facts that the fit check needs before the files are on
	// the disk. It is null when the catalog does not know them: the variant
	// then gets no fit label before a download.
	Memory *CatalogMemory `json:"memory" tstype:"CatalogMemory | null,required"`
	// Measurements are the speeds that were measured, each on one machine
	// with one engine. At most 8.
	Measurements []CatalogMeasurement `json:"measurements"`
	// Note is a caveat that a reader of the speeds needs, such as a model
	// that is larger than the memory of the machine. It is empty when the
	// catalog has none.
	Note string `json:"note"`
	// NoteProvenance is the source of Note. It is null when Note is empty.
	NoteProvenance *CatalogProvenance `json:"note_provenance" tstype:"CatalogProvenance | null,required"`
	// KnownFailures are the faults that were measured on one kind of GPU memory,
	// at most 4. The field is left out when the catalog knows none.
	KnownFailures []CatalogKnownFailure `json:"known_failures,omitempty"`
}

// CatalogDownload is the source of a variant: one choice of one repo of the
// Hub at one commit.
type CatalogDownload struct {
	// Repo is the repo ID: owner/name.
	Repo string `json:"repo"`
	// Revision is the commit, as 40 lower-case hexadecimal digits. A branch
	// or a tag can move, so the catalog pins a commit.
	Revision string `json:"revision"`
	// Choice is the ID of the choice in the repo, as in HubChoice.ID.
	Choice string `json:"choice"`
	// SizeBytes is the sum of the sizes of the files of the choice.
	SizeBytes int64 `json:"size_bytes"`
	// Provenance is the source of the claim that this choice is the
	// variant.
	Provenance CatalogProvenance `json:"provenance"`
}

// CatalogMemory holds the context length and the cache shape of a variant, as
// the library reads them from its files. A label before a download then agrees
// with the label after it.
type CatalogMemory struct {
	// ContextTokens is the context length that the model states.
	ContextTokens int64 `json:"context_tokens"`
	// Layers is the number of transformer layers.
	Layers int64 `json:"layers"`
	// KVLayers is the number of layers that keep a cache.
	KVLayers int64 `json:"kv_layers"`
	// KVHeads is the number of key and value heads.
	KVHeads int64 `json:"kv_heads"`
	// KeyDim is the size of one key head.
	KeyDim int64 `json:"key_dim"`
	// ValueDim is the size of one value head.
	ValueDim int64 `json:"value_dim"`
	// LatentDim is the size of the latent vector of a model with multi-head
	// latent attention, or 0.
	LatentDim int64 `json:"latent_dim"`
	// GPUOnlyBytes is the least size of the weights that the engine always
	// keeps in the GPU memory, with its default settings. It is 0 when it is
	// not known. The fit check then assumes that a part can stay in RAM.
	GPUOnlyBytes int64 `json:"gpu_only_bytes"`
	// LoadBytes is the size of the weights that the engine loads, when it is
	// smaller than the files. It is 0 when it is not known. The fit check then
	// uses the size of the files.
	LoadBytes int64 `json:"load_bytes"`
	// CacheReads are the measured sizes of the conversation cache, from the
	// shortest conversation to the longest, at most 4. The field is left out
	// when the catalog knows none. The fit check then uses the cache shape.
	CacheReads []CatalogCacheRead `json:"cache_reads,omitempty"`
	// Provenance is the source of the facts.
	Provenance CatalogProvenance `json:"provenance"`
}

// CatalogCacheRead is one measured size of the conversation cache of a variant,
// on a machine whose GPU shares its memory.
type CatalogCacheRead struct {
	// Tokens is the length of the conversation.
	Tokens int64 `json:"tokens"`
	// Slots is the number of requests that the load could run at once.
	Slots int64 `json:"slots"`
	// Bytes is the rise of the GPU memory of the engine over the load.
	Bytes int64 `json:"bytes"`
	// EngineVersion is the version of the engine of the measurement.
	EngineVersion string `json:"engine_version"`
	// Provenance is the source of the measurement.
	Provenance CatalogProvenance `json:"provenance"`
}

// CatalogMeasurement is one set of speeds of a variant, measured on one
// machine with one engine.
type CatalogMeasurement struct {
	// Device names the machine that the speeds were measured on, in words that
	// a reader understands, such as its product name or its setup.
	Device string `json:"device"`
	// Engine is the ID of the engine that served the variant. It serves the
	// format of the variant.
	Engine string `json:"engine"`
	// EngineVersion is the version of the engine, or empty when it was not
	// recorded.
	EngineVersion string `json:"engine_version"`
	// MemoryKind says whether the GPU of the machine shares its memory with
	// the CPU: MachineMemoryUnified or MachineMemoryDiscrete. Setup shows a
	// speed of the kind that the machine of the reader has.
	MemoryKind MachineMemoryKind `json:"memory_kind"`
	// Provenance is the source of the speeds.
	Provenance CatalogProvenance `json:"provenance"`
	// Speeds are the speeds, 1 to 8, at most one for each workload.
	Speeds []CatalogSpeed `json:"speeds"`
}

// CatalogWorkload is the kind of work that a speed was measured on.
type CatalogWorkload string

// The workloads of a speed.
const (
	// CatalogWorkloadConversation is the decode speed of a conversation.
	CatalogWorkloadConversation CatalogWorkload = "conversation"
	// CatalogWorkloadStructured is the decode speed of a structured task.
	CatalogWorkloadStructured CatalogWorkload = "structured"
	// CatalogWorkloadProse is the decode speed of prose.
	CatalogWorkloadProse CatalogWorkload = "prose"
	// CatalogWorkloadPrompt is the speed of prompt processing.
	CatalogWorkloadPrompt CatalogWorkload = "prompt"
)

// CatalogSpeed is one measured speed.
type CatalogSpeed struct {
	// Workload is the kind of work.
	Workload CatalogWorkload `json:"workload"`
	// TokensPerSecond is the speed, or the low end of a range.
	TokensPerSecond float64 `json:"tokens_per_second"`
	// TokensPerSecondHigh is the high end of a range, or 0 for one value.
	TokensPerSecondHigh float64 `json:"tokens_per_second_high"`
}

// CatalogFailure is the code of a fault of a variant. The page writes the words.
type CatalogFailure string

// The codes of CatalogFailure.
const (
	// CatalogFailureLongPrompt: the model loads and answers short prompts, and a
	// long prompt ends with a fault of the engine.
	CatalogFailureLongPrompt CatalogFailure = "long_prompt"
)

// CatalogKnownFailure is one fault of a variant that was measured with one
// version of the engine on one kind of GPU memory. The entry is removed when a
// later version is measured without the fault (D1517-2).
type CatalogKnownFailure struct {
	// Code says what fails.
	Code CatalogFailure `json:"code"`
	// EngineVersion is the version of the engine that had the fault.
	EngineVersion string `json:"engine_version"`
	// MemoryKind is the kind of memory that the fault was measured on:
	// MachineMemoryUnified or MachineMemoryDiscrete.
	MemoryKind MachineMemoryKind `json:"memory_kind"`
	// Provenance is the source of the fault.
	Provenance CatalogProvenance `json:"provenance"`
}

// CatalogProvenance is the source of a claim. Exactly one field is set.
type CatalogProvenance struct {
	// FieldNote is the ID of a note in the field notes of Spork, such as
	// "FN-39", or empty.
	FieldNote string `json:"field_note"`
	// Source is the name of another source, or empty.
	Source string `json:"source"`
}
