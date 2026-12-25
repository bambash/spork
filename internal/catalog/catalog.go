// Package catalog holds the curated catalog of models: the models that Spork
// knows to run, how fast they ran and where, and the source of every claim.
// The catalog is data. One JSON file ships inside the binary, and Parse
// checks it before Spork uses it.
//
// The package sits below the Hub client in the package table, so it does not
// import it. The daemon passes the name rules of the Hub client in Names, so
// a download source of the catalog is one that the download route takes.
package catalog

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/fit"
)

// embedded is the catalog file that ships inside the binary.
//
//go:embed catalog.json
var embedded string

// SchemaVersion is the version of the catalog form that this build reads.
const SchemaVersion = 1

// MaxFileBytes is the largest catalog file that Parse reads.
const MaxFileBytes = 1 << 20

// The limits of a catalog. They bound the answer of the catalog route.
const (
	maxFamilies           = 64
	maxVariants           = 16
	maxMeasurements       = 8
	maxKnownFailures      = 4
	maxCacheReads         = 4
	maxSpeeds             = 8
	maxIDBytes            = 64
	maxNameBytes          = 80
	maxGoodAtBytes        = 300
	maxNoteBytes          = 200
	maxQuantBytes         = 32
	maxDeviceBytes        = 120
	maxSourceBytes        = 200
	maxEngineVersionBytes = 64
	maxTokensPerSecond    = 1_000_000
	// maxSizeBytes is 1 PiB. It is typed, so it is an int64 on every
	// system.
	maxSizeBytes int64 = 1 << 50
	// maxContextTokens is the largest context length that a memory fact may state.
	maxContextTokens int64 = 1 << 30
	// maxMemoryValue is the largest layer, head or dimension count of a memory fact.
	maxMemoryValue int64 = 1 << 20
)

var (
	// idPattern is the ID of a family or a variant.
	idPattern = regexp.MustCompile(`^[a-z0-9]+(?:[.-][a-z0-9]+)*$`)
	// fieldNotePattern is the ID of a field note, such as FN-39.
	fieldNotePattern = regexp.MustCompile(`^FN-[0-9]{2,3}$`)
	// commitPattern is a full commit hash. The Hub client has the same rule
	// for a commit, but does not export it.
	commitPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)
	// quantPattern is the name of a quantisation, such as Q4_K_M.
	quantPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
	// versionPattern is the version of an engine, such as 0.8.0 or b0001.
	versionPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)
)

// Names checks the names of a download source. The daemon passes the rules
// of the Hub client. Both functions are needed.
type Names struct {
	// RepoID reports whether a repo ID is one that the Hub client sends.
	RepoID func(id string) bool
	// FilePath reports whether a path in a repo is one that the Hub client
	// accepts.
	FilePath func(path string) bool
}

// Catalog is a catalog that passed every check. It does not change after
// Parse, so it is safe for use by several goroutines.
type Catalog struct {
	data apitypes.Catalog
}

// Embedded parses and checks the catalog that ships inside the binary.
func Embedded(names Names) (*Catalog, error) {
	return Parse([]byte(embedded), names)
}

// Parse reads a catalog file and checks it. It refuses a file over
// MaxFileBytes, a field that the form does not have, more than one JSON
// value, another schema version, and any value that breaks a rule of the
// form. A list that the file leaves out or sets to null becomes an empty
// list, except known_failures, which stays left out.
func Parse(data []byte, names Names) (*Catalog, error) {
	if names.RepoID == nil || names.FilePath == nil {
		return nil, errors.New("catalog: the name checks are missing")
	}
	if len(data) > MaxFileBytes {
		return nil, fmt.Errorf("catalog: the file has %d bytes, more than %d", len(data), MaxFileBytes)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var c apitypes.Catalog
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("catalog: decode the file: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("catalog: the file holds more than one JSON value")
	}
	if err := check(&c, names); err != nil {
		return nil, err
	}
	return &Catalog{data: c}, nil
}

// Read returns the catalog. The answer shares its lists with the catalog, so
// the caller must not change them.
func (c *Catalog) Read(context.Context) apitypes.Catalog {
	return c.data
}

// GPUOnlyBytes returns the least size of the weights that the engine always
// keeps in the GPU memory, for a model of the catalog. It returns 0 for any
// other model, which means not known. A model is the one of the catalog when
// its format, its quantization, its exact size, its context length and its
// cache shape are the same. The name of the file itself is not compared. The
// quantization is compared, and the library reads it from the end of the file
// name. A file renamed so that its quantization differs gets no number. That
// is the safe direction: the label then stays as it is.
func (c *Catalog) GPUOnlyBytes(m fit.Model) int64 {
	if c == nil {
		return 0
	}
	for _, f := range c.data.Families {
		for _, v := range f.Variants {
			if v.Download == nil || v.Memory == nil || v.Memory.GPUOnlyBytes <= 0 {
				continue
			}
			if sameModel(v, m) {
				return v.Memory.GPUOnlyBytes
			}
		}
	}
	return 0
}

// KnownFailures returns the known failures of a model of the catalog, for
// every kind of GPU memory. It returns none for any other model. A model is
// matched as GPUOnlyBytes does it. The caller keeps the entries of its own
// kind of memory (D1517-2).
func (c *Catalog) KnownFailures(m fit.Model) []apitypes.CatalogKnownFailure {
	if c == nil {
		return nil
	}
	for _, f := range c.data.Families {
		for _, v := range f.Variants {
			if len(v.KnownFailures) == 0 || v.Download == nil || v.Memory == nil {
				continue
			}
			if sameModel(v, m) {
				return slices.Clone(v.KnownFailures)
			}
		}
	}
	return nil
}

// LoadBytes returns the size of the weights that the engine loads, for a model
// of the catalog. It returns 0 for any other model, which means not known. The
// model must match the variant as GPUOnlyBytes does.
func (c *Catalog) LoadBytes(m fit.Model) int64 {
	if c == nil {
		return 0
	}
	for _, f := range c.data.Families {
		for _, v := range f.Variants {
			if v.Download == nil || v.Memory == nil || v.Memory.LoadBytes <= 0 {
				continue
			}
			if sameModel(v, m) {
				return v.Memory.LoadBytes
			}
		}
	}
	return 0
}

// CacheReads returns the measured sizes of the conversation cache of a model of
// the catalog, from the shortest conversation to the longest. It returns nil for
// any other model, which means not known. The model must match the variant as
// GPUOnlyBytes does (D1749).
func (c *Catalog) CacheReads(m fit.Model) []fit.CacheRead {
	if c == nil {
		return nil
	}
	for _, f := range c.data.Families {
		for _, v := range f.Variants {
			if v.Download == nil || v.Memory == nil || len(v.Memory.CacheReads) == 0 {
				continue
			}
			if sameModel(v, m) {
				out := make([]fit.CacheRead, 0, len(v.Memory.CacheReads))
				for _, r := range v.Memory.CacheReads {
					out = append(out, fit.CacheRead{Tokens: r.Tokens, Slots: r.Slots, Bytes: r.Bytes})
				}
				return out
			}
		}
	}
	return nil
}

// sameModel reports whether the model m has the facts of the variant v, as the
// fleet reads them from the catalog: the same fields, with the same values.
func sameModel(v apitypes.CatalogVariant, m fit.Model) bool {
	mem := v.Memory
	geom := fit.Geometry{
		Layers: mem.Layers, KVLayers: mem.KVLayers, KVHeads: mem.KVHeads,
		KeyDim: mem.KeyDim, ValueDim: mem.ValueDim, LatentDim: mem.LatentDim,
	}
	return m.Format == v.Format && m.Quant == v.Quant && m.SizeBytes == v.Download.SizeBytes &&
		m.ContextTokens == mem.ContextTokens && m.Geometry == geom
}

// checker checks a decoded catalog. It keeps the first problem, with the
// path of the field in the file.
type checker struct {
	names Names
	ids   map[string]bool
	err   error
}

// fail keeps a problem unless the checker has one already.
func (k *checker) fail(path, format string, args ...any) {
	if k.err == nil {
		k.err = fmt.Errorf("catalog: %s: %s", path, fmt.Sprintf(format, args...))
	}
}

// check checks the whole catalog and gives each left-out list that the answer
// always holds a value.
func check(c *apitypes.Catalog, names Names) error {
	k := &checker{names: names, ids: map[string]bool{}}
	if c.SchemaVersion != SchemaVersion {
		k.fail("schema_version", "is %d, want %d", c.SchemaVersion, SchemaVersion)
	}
	if c.Version < 1 {
		k.fail("version", "is %d, want 1 or more", c.Version)
	}
	if c.Families == nil {
		c.Families = []apitypes.CatalogFamily{}
	}
	if len(c.Families) > maxFamilies {
		k.fail("families", "has %d entries, more than %d", len(c.Families), maxFamilies)
	}
	for i := range c.Families {
		k.family(fmt.Sprintf("families[%d]", i), &c.Families[i])
	}
	return k.err
}

func (k *checker) family(path string, f *apitypes.CatalogFamily) {
	k.id(path+".id", f.ID)
	k.text(path+".name", f.Name, maxNameBytes, true)
	k.text(path+".good_at", f.GoodAt, maxGoodAtBytes, false)
	switch {
	case f.GoodAt != "" && f.GoodAtProvenance == nil:
		k.fail(path+".good_at_provenance", "is missing: every claim names its source")
	case f.GoodAt == "" && f.GoodAtProvenance != nil:
		k.fail(path+".good_at_provenance", "is set, but good_at makes no claim")
	case f.GoodAtProvenance != nil:
		k.provenance(path+".good_at_provenance", *f.GoodAtProvenance)
	}
	if len(f.Variants) == 0 || len(f.Variants) > maxVariants {
		k.fail(path+".variants", "has %d entries, want 1 to %d", len(f.Variants), maxVariants)
	}
	for i := range f.Variants {
		k.variant(fmt.Sprintf("%s.variants[%d]", path, i), &f.Variants[i])
	}
}

func (k *checker) variant(path string, v *apitypes.CatalogVariant) {
	k.id(path+".id", v.ID)
	if format, ok := engineFormat(v.Engine); !ok {
		k.fail(path+".engine", "%q is not an engine that Spork knows", v.Engine)
	} else if v.Format != format {
		k.fail(path+".format", "%q is not the format that %s serves, %s", v.Format, v.Engine, format)
	}
	if v.Quant != "" && (len(v.Quant) > maxQuantBytes || !quantPattern.MatchString(v.Quant)) {
		k.fail(path+".quant", "%q is not the name of a quantisation", v.Quant)
	}
	k.provenance(path+".engine_provenance", v.EngineProvenance)
	if v.Download != nil {
		k.download(path+".download", *v.Download, v.Format)
	}
	if v.Memory != nil {
		k.memory(path+".memory", *v.Memory)
		if v.Download != nil && v.Memory.GPUOnlyBytes > v.Download.SizeBytes {
			k.fail(path+".memory.gpu_only_bytes", "is %d, more than the %d bytes of the download", v.Memory.GPUOnlyBytes, v.Download.SizeBytes)
		}
		if v.Download != nil && v.Memory.LoadBytes > v.Download.SizeBytes {
			k.fail(path+".memory.load_bytes", "is %d, more than the %d bytes of the download", v.Memory.LoadBytes, v.Download.SizeBytes)
		}
		if v.Memory.LoadBytes > 0 && v.Memory.LoadBytes < v.Memory.GPUOnlyBytes {
			k.fail(path+".memory.load_bytes", "is %d, less than the %d GPU-only bytes", v.Memory.LoadBytes, v.Memory.GPUOnlyBytes)
		}
		k.cacheReads(path+".memory.cache_reads", v)
	}
	if v.Measurements == nil {
		v.Measurements = []apitypes.CatalogMeasurement{}
	}
	if len(v.Measurements) > maxMeasurements {
		k.fail(path+".measurements", "has %d entries, more than %d", len(v.Measurements), maxMeasurements)
	}
	for i := range v.Measurements {
		k.measurement(fmt.Sprintf("%s.measurements[%d]", path, i), &v.Measurements[i], v.Format)
	}
	k.knownFailures(path+".known_failures", v.KnownFailures)
	k.text(path+".note", v.Note, maxNoteBytes, false)
	switch {
	case v.Note != "" && v.NoteProvenance == nil:
		k.fail(path+".note_provenance", "is missing: every claim names its source")
	case v.Note == "" && v.NoteProvenance != nil:
		k.fail(path+".note_provenance", "is set, but note makes no claim")
	case v.NoteProvenance != nil:
		k.provenance(path+".note_provenance", *v.NoteProvenance)
	}
}

// cacheReads checks the measured sizes of the conversation cache of a variant:
// at most maxCacheReads, for Basalt, each conversation longer than the one
// before and inside the context, with a larger size, and each with the version
// of the engine and a source (D1749).
func (k *checker) cacheReads(path string, v *apitypes.CatalogVariant) {
	reads := v.Memory.CacheReads
	if len(reads) > maxCacheReads {
		k.fail(path, "has %d entries, more than %d", len(reads), maxCacheReads)
	}
	if len(reads) > 0 && v.Engine != "basalt" {
		k.fail(path, "is set for the engine %q, and only Basalt measures it", v.Engine)
	}
	for i, r := range reads {
		at := fmt.Sprintf("%s[%d]", path, i)
		if r.Tokens < 1 || r.Tokens > v.Memory.ContextTokens {
			k.fail(at+".tokens", "is %d, want 1 to %d", r.Tokens, v.Memory.ContextTokens)
		}
		if i > 0 && r.Tokens <= reads[i-1].Tokens {
			k.fail(at+".tokens", "is %d, not more than the %d of the entry before", r.Tokens, reads[i-1].Tokens)
		}
		if r.Slots < 1 || r.Slots > 64 {
			k.fail(at+".slots", "is %d, want 1 to 64", r.Slots)
		}
		if r.Bytes < 1 || r.Bytes > maxSizeBytes {
			k.fail(at+".bytes", "is %d, want 1 to %d", r.Bytes, maxSizeBytes)
		} else if i > 0 && r.Bytes < reads[i-1].Bytes {
			k.fail(at+".bytes", "is %d, less than the %d of the entry before", r.Bytes, reads[i-1].Bytes)
		}
		if len(r.EngineVersion) > maxEngineVersionBytes || !versionPattern.MatchString(r.EngineVersion) {
			k.fail(at+".engine_version", "%q is not the version of an engine", r.EngineVersion)
		}
		k.provenance(at+".provenance", r.Provenance)
	}
}

// knownFailures checks the faults of a variant: known codes, each once for a
// kind of memory, with the version of the engine and a source.
func (k *checker) knownFailures(path string, list []apitypes.CatalogKnownFailure) {
	if len(list) > maxKnownFailures {
		k.fail(path, "has %d entries, more than %d", len(list), maxKnownFailures)
	}
	type fault struct {
		code apitypes.CatalogFailure
		kind apitypes.MachineMemoryKind
	}
	seen := map[fault]bool{}
	for i, f := range list {
		at := fmt.Sprintf("%s[%d]", path, i)
		key := fault{f.Code, f.MemoryKind}
		switch {
		case f.Code != apitypes.CatalogFailureLongPrompt:
			k.fail(at+".code", "%q is not a failure that Spork knows", f.Code)
		case seen[key]:
			k.fail(at+".code", "%q is there twice for the memory kind %q", f.Code, f.MemoryKind)
		}
		seen[key] = true
		if len(f.EngineVersion) > maxEngineVersionBytes || !versionPattern.MatchString(f.EngineVersion) {
			k.fail(at+".engine_version", "%q is not the version of an engine", f.EngineVersion)
		}
		if f.MemoryKind != apitypes.MachineMemoryUnified && f.MemoryKind != apitypes.MachineMemoryDiscrete {
			k.fail(at+".memory_kind", "%q is not %q or %q", f.MemoryKind, apitypes.MachineMemoryUnified, apitypes.MachineMemoryDiscrete)
		}
		k.provenance(at+".provenance", f.Provenance)
	}
}

func (k *checker) download(path string, d apitypes.CatalogDownload, format string) {
	if !k.names.RepoID(d.Repo) {
		k.fail(path+".repo", "%q is not a repo ID of the form owner/name", d.Repo)
	}
	if !commitPattern.MatchString(d.Revision) {
		k.fail(path+".revision", "is not a full commit hash of 40 lower-case hexadecimal digits")
	}
	if !choiceFits(format, d.Choice, k.names) {
		k.fail(path+".choice", "%q is not the ID of a choice of the format %s", d.Choice, format)
	}
	if d.SizeBytes <= 0 || d.SizeBytes > maxSizeBytes {
		k.fail(path+".size_bytes", "is %d, want 1 to %d", d.SizeBytes, maxSizeBytes)
	}
	k.provenance(path+".provenance", d.Provenance)
}

// memory checks the facts for the fit check. A shape with a gap is refused:
// the catalog leaves the facts out when it does not know all of them.
func (k *checker) memory(path string, m apitypes.CatalogMemory) {
	if m.ContextTokens < 1 || m.ContextTokens > maxContextTokens {
		k.fail(path+".context_tokens", "is %d, want 1 to %d", m.ContextTokens, maxContextTokens)
	}
	fields := []struct {
		name  string
		value int64
		least int64
	}{
		{"layers", m.Layers, 1}, {"kv_layers", m.KVLayers, 1}, {"kv_heads", m.KVHeads, 1},
		{"key_dim", m.KeyDim, 1}, {"value_dim", m.ValueDim, 1}, {"latent_dim", m.LatentDim, 0},
	}
	for _, f := range fields {
		if f.value < f.least || f.value > maxMemoryValue {
			k.fail(path+"."+f.name, "is %d, want %d to %d", f.value, f.least, maxMemoryValue)
		}
	}
	if m.KVLayers > m.Layers {
		k.fail(path+".kv_layers", "is %d, more than the %d layers", m.KVLayers, m.Layers)
	}
	if m.GPUOnlyBytes < 0 || m.GPUOnlyBytes > maxSizeBytes {
		k.fail(path+".gpu_only_bytes", "is %d, want 0 to %d", m.GPUOnlyBytes, maxSizeBytes)
	}
	if m.LoadBytes < 0 || m.LoadBytes > maxSizeBytes {
		k.fail(path+".load_bytes", "is %d, want 0 to %d", m.LoadBytes, maxSizeBytes)
	}
	k.provenance(path+".provenance", m.Provenance)
}

func (k *checker) measurement(path string, m *apitypes.CatalogMeasurement, format string) {
	k.text(path+".device", m.Device, maxDeviceBytes, true)
	if f, ok := engineFormat(m.Engine); !ok || f != format {
		k.fail(path+".engine", "%q is not an engine that serves the format %s", m.Engine, format)
	}
	if m.EngineVersion != "" && (len(m.EngineVersion) > maxEngineVersionBytes || !versionPattern.MatchString(m.EngineVersion)) {
		k.fail(path+".engine_version", "%q is not the version of an engine", m.EngineVersion)
	}
	if m.MemoryKind != apitypes.MachineMemoryUnified && m.MemoryKind != apitypes.MachineMemoryDiscrete {
		k.fail(path+".memory_kind", "%q is not %q or %q", m.MemoryKind, apitypes.MachineMemoryUnified, apitypes.MachineMemoryDiscrete)
	}
	k.provenance(path+".provenance", m.Provenance)
	if len(m.Speeds) == 0 || len(m.Speeds) > maxSpeeds {
		k.fail(path+".speeds", "has %d entries, want 1 to %d", len(m.Speeds), maxSpeeds)
	}
	seen := map[apitypes.CatalogWorkload]bool{}
	for i, s := range m.Speeds {
		at := fmt.Sprintf("%s.speeds[%d]", path, i)
		switch {
		case !validWorkload(s.Workload):
			k.fail(at+".workload", "%q is not a workload", s.Workload)
		case seen[s.Workload]:
			k.fail(at+".workload", "%q is there twice", s.Workload)
		}
		seen[s.Workload] = true
		if s.TokensPerSecond <= 0 || s.TokensPerSecond > maxTokensPerSecond {
			k.fail(at+".tokens_per_second", "is %g, want more than 0 and at most %d", s.TokensPerSecond, maxTokensPerSecond)
		}
		if s.TokensPerSecondHigh != 0 && (s.TokensPerSecondHigh <= s.TokensPerSecond || s.TokensPerSecondHigh > maxTokensPerSecond) {
			k.fail(at+".tokens_per_second_high", "is %g, want 0, or more than tokens_per_second and at most %d", s.TokensPerSecondHigh, maxTokensPerSecond)
		}
	}
}

// id checks the ID of a family or a variant. The IDs of the families and of
// the variants share one namespace.
func (k *checker) id(path, id string) {
	if len(id) > maxIDBytes || !idPattern.MatchString(id) {
		k.fail(path, "%q is not an ID of lower-case letters, digits, '-' and '.'", id)
		return
	}
	if k.ids[id] {
		k.fail(path, "%q is used twice", id)
		return
	}
	k.ids[id] = true
}

// text checks a text for people: UTF-8, no control character, at most limit
// bytes, and neither a backslash nor an address. The catalog is published,
// and a backslash or an address would name a path or a host of one machine.
func (k *checker) text(path, s string, limit int, required bool) {
	switch {
	case s == "" && required:
		k.fail(path, "is empty")
	case len(s) > limit:
		k.fail(path, "has %d bytes, more than %d", len(s), limit)
	case !utf8.ValidString(s) || strings.IndexFunc(s, unicode.IsControl) >= 0:
		k.fail(path, "holds a control character or bytes that are not UTF-8")
	case strings.Contains(s, `\`) || strings.Contains(s, "://"):
		k.fail(path, "holds a backslash or an address")
	}
}

// provenance checks the source of a claim: a field note or the name of a
// source, exactly one.
func (k *checker) provenance(path string, p apitypes.CatalogProvenance) {
	switch {
	case p.FieldNote == "" && p.Source == "":
		k.fail(path, "names no source: give a field note or the name of a source")
	case p.FieldNote != "" && p.Source != "":
		k.fail(path, "names a field note and a source: give one")
	case p.FieldNote != "" && !fieldNotePattern.MatchString(p.FieldNote):
		k.fail(path+".field_note", "%q is not the ID of a field note, such as FN-39", p.FieldNote)
	case p.Source != "":
		k.text(path+".source", p.Source, maxSourceBytes, true)
	}
}

// validWorkload reports whether w is one of the workloads of the form.
func validWorkload(w apitypes.CatalogWorkload) bool {
	switch w {
	case apitypes.CatalogWorkloadConversation, apitypes.CatalogWorkloadStructured,
		apitypes.CatalogWorkloadProse, apitypes.CatalogWorkloadPrompt:
		return true
	}
	return false
}

// engineFormat returns the model format that an engine serves. It matches
// the formats of the engine adapters, which this package does not import.
func engineFormat(engine string) (string, bool) {
	switch engine {
	case "basalt":
		return "basalt_pack", true
	case "llamacpp":
		return "gguf", true
	case "vllm":
		return "safetensors", true
	}
	return "", false
}

// choiceFits reports whether choice is the ID of a Hub choice of the format.
// The Hub client builds the IDs so: "pack:" and the path of a .basalt file,
// "gguf:" and the path of a .gguf file, or "checkpoint".
func choiceFits(format, choice string, names Names) bool {
	var prefix, ext string
	switch format {
	case "basalt_pack":
		prefix, ext = "pack:", ".basalt"
	case "gguf":
		prefix, ext = "gguf:", ".gguf"
	case "safetensors":
		return choice == "checkpoint"
	default:
		return false
	}
	p, ok := strings.CutPrefix(choice, prefix)
	return ok && strings.HasSuffix(strings.ToLower(p), ext) && names.FilePath(p)
}
