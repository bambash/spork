package fit

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Coefficients is the table of numbers that the fit model uses beside the
// facts of a model and a machine. The catalog holds the table as data, and
// Validate refuses a table that is incomplete or inconsistent.
type Coefficients struct {
	SchemaVersion int `json:"schema_version"`
	Version       int `json:"version"`
	// TightMargin is the margin below a capacity, when a term is an estimate.
	TightMargin TightMargin `json:"tight_margin"`
	// LockedRAMPoints are the measured points of the page-lock rule.
	LockedRAMPoints []LockedPoint        `json:"locked_ram_points"`
	Engines         []EngineCoefficients `json:"engines"`
}

// TightMargin is the margin, in per mille of a capacity.
type TightMargin struct {
	PerMille   int64      `json:"per_mille"`
	Provenance Provenance `json:"provenance"`
}

// LockedPoint is one measurement of the page-lock rule. Windows RAM is in MiB,
// rounded up, and the locked bytes are in MiB, rounded down, so each ratio
// errs low.
type LockedPoint struct {
	WindowsRAMMiB int64  `json:"windows_ram_mib"`
	LockedMiB     int64  `json:"locked_mib"`
	Loaded        bool   `json:"loaded"`
	FieldNote     string `json:"field_note"`
}

// Coefficient is one number with its provenance. Value is in MiB or in a count,
// as the field name says.
type Coefficient struct {
	Value      int64      `json:"value"`
	Provenance Provenance `json:"provenance"`
}

// Provenance says where a number comes from. It names a field note, or a source
// text, or it says the number is an estimate. An estimate that a measurement
// backs is not an estimate.
type Provenance struct {
	FieldNote string `json:"field_note,omitempty"`
	Source    string `json:"source,omitempty"`
	Estimate  bool   `json:"estimate,omitempty"`
}

// source returns the source of a term that takes its number from the provenance.
func (p Provenance) source() Source {
	switch {
	case p.Estimate:
		return SourceEstimate
	case p.FieldNote != "":
		return SourceMeasured
	}
	return SourceEngine
}

// EngineCoefficients holds the numbers of one engine.
type EngineCoefficients struct {
	Engine           Engine      `json:"engine"`
	GPUOverheadMiB   Coefficient `json:"gpu_overhead_mib"`
	EngineProcessMiB Coefficient `json:"engine_process_mib"`
	RAMFloorMiB      Coefficient `json:"ram_floor_mib"`
	EngineCacheMiB   Coefficient `json:"engine_cache_mib"`
	// DefaultContextTokens is the context of the launch when no setting
	// names one. 0 means the model's stated context.
	DefaultContextTokens int64 `json:"default_context_tokens"`
	// DefaultMaxRunning is Basalt's max-running when no setting names one.
	DefaultMaxRunning int64 `json:"default_max_running"`
	// DefaultKVType names the cache type of the keys and the values when no
	// setting names one.
	DefaultKVType string `json:"default_kv_type"`
	// GPUMemoryUtilizationPerMille is the share of the GPU that vLLM takes
	// when no setting names one. It is 0 for the engines without that setting.
	GPUMemoryUtilizationPerMille int64           `json:"gpu_memory_utilization_per_mille"`
	KVTypes                      []CacheType     `json:"kv_types"`
	ExpertCacheReserves          []ExpertReserve `json:"expert_cache_reserves"`
}

// CacheType is a cache element type. Its size is Num/Den bytes per element.
type CacheType struct {
	Name       string     `json:"name"`
	Num        int64      `json:"num"`
	Den        int64      `json:"den"`
	Provenance Provenance `json:"provenance"`
}

// ExpertReserve is the reserve of the expert cache for the quantizations that
// start with one of the prefixes, in MiB.
type ExpertReserve struct {
	QuantPrefixes []string `json:"quant_prefixes"`
	ReserveMiB    int64    `json:"reserve_mib"`
	FieldNote     string   `json:"field_note"`
}

// The limits of a coefficient table.
const (
	coefSchemaVersion = 1
	maxCoefMiB        = 1 << 30
	maxCoefTokens     = 1 << 30
	maxCacheRatio     = 64
)

var (
	fieldNotePattern = regexp.MustCompile(`^FN-[0-9]{2,3}$`)
)

// requiredEngines returns the three engines that a table must hold once each.
func requiredEngines() []Engine {
	return []Engine{EngineBasalt, EngineLlamaCpp, EngineVLLM}
}

// knownEngine reports whether a name is one of the three engines.
func knownEngine(e Engine) bool {
	for _, k := range requiredEngines() {
		if k == e {
			return true
		}
	}
	return false
}

// engine returns the coefficients of an engine, and reports false when the table
// has none.
func (c Coefficients) engine(e Engine) (EngineCoefficients, bool) {
	for _, ec := range c.Engines {
		if ec.Engine == e {
			return ec, true
		}
	}
	return EngineCoefficients{}, false
}

// Validate reports whether a table is complete and consistent. It checks the
// schema version, the margin, the page-lock points and each engine, and it
// requires a provenance on every number. The first failure is returned.
func (c Coefficients) Validate() error {
	if c.SchemaVersion != coefSchemaVersion {
		return fmt.Errorf("schema version %d is not %d", c.SchemaVersion, coefSchemaVersion)
	}
	if c.Version < 1 {
		return errors.New("version is not positive")
	}
	if err := checkProvenance("tight_margin", c.TightMargin.Provenance); err != nil {
		return err
	}
	if c.TightMargin.PerMille < 1 || c.TightMargin.PerMille > 1000 {
		return fmt.Errorf("tight_margin per_mille %d is not from 1 to 1000", c.TightMargin.PerMille)
	}
	if err := c.validateLockedPoints(); err != nil {
		return err
	}
	seen := map[Engine]bool{}
	for _, ec := range c.Engines {
		if seen[ec.Engine] {
			return fmt.Errorf("engine %q is listed twice", ec.Engine)
		}
		if !knownEngine(ec.Engine) {
			return fmt.Errorf("engine %q is not basalt, llamacpp or vllm", ec.Engine)
		}
		seen[ec.Engine] = true
		if err := ec.validate(); err != nil {
			return fmt.Errorf("engine %q: %w", ec.Engine, err)
		}
	}
	for _, e := range requiredEngines() {
		if !seen[e] {
			return fmt.Errorf("engine %q is missing", e)
		}
	}
	return nil
}

// validateLockedPoints checks the page-lock points. The best loaded ratio must
// be below the least failed ratio, or the two limits would cross.
func (c Coefficients) validateLockedPoints() error {
	var haveLoaded, haveFailed bool
	var loaded, failed LockedPoint
	for i, p := range c.LockedRAMPoints {
		if p.WindowsRAMMiB < 1 || p.WindowsRAMMiB > maxCoefMiB {
			return fmt.Errorf("locked_ram_points[%d] windows_ram_mib is not from 1 to 2^30", i)
		}
		if p.LockedMiB < 0 || p.LockedMiB > maxCoefMiB {
			return fmt.Errorf("locked_ram_points[%d] locked_mib is not from 0 to 2^30", i)
		}
		if !fieldNotePattern.MatchString(p.FieldNote) {
			return fmt.Errorf("locked_ram_points[%d] field_note %q is not FN-nn", i, p.FieldNote)
		}
		if p.Loaded {
			if !haveLoaded || p.LockedMiB*loaded.WindowsRAMMiB > loaded.LockedMiB*p.WindowsRAMMiB {
				loaded, haveLoaded = p, true
			}
		} else {
			if !haveFailed || p.LockedMiB*failed.WindowsRAMMiB < failed.LockedMiB*p.WindowsRAMMiB {
				failed, haveFailed = p, true
			}
		}
	}
	if !haveLoaded || !haveFailed {
		return errors.New("locked_ram_points needs a loaded point and a failed point")
	}
	if loaded.LockedMiB*failed.WindowsRAMMiB >= failed.LockedMiB*loaded.WindowsRAMMiB {
		return errors.New("the best loaded ratio is not below the least failed ratio")
	}
	return nil
}

func (ec EngineCoefficients) validate() error {
	coefs := []struct {
		name string
		c    Coefficient
	}{
		{"gpu_overhead_mib", ec.GPUOverheadMiB},
		{"engine_process_mib", ec.EngineProcessMiB},
		{"ram_floor_mib", ec.RAMFloorMiB},
		{"engine_cache_mib", ec.EngineCacheMiB},
	}
	for _, x := range coefs {
		if x.c.Value < 0 || x.c.Value > maxCoefMiB {
			return fmt.Errorf("%s is not from 0 to 2^30", x.name)
		}
		if err := checkProvenance(x.name, x.c.Provenance); err != nil {
			return err
		}
	}
	if ec.DefaultContextTokens < 0 || ec.DefaultContextTokens > maxCoefTokens {
		return errors.New("default_context_tokens is not from 0 to 2^30")
	}
	if ec.Engine == EngineBasalt && ec.DefaultMaxRunning < 1 {
		return errors.New("default_max_running is not positive")
	}
	if ec.Engine != EngineBasalt && ec.DefaultMaxRunning != 0 {
		return errors.New("default_max_running is set for an engine without max-running")
	}
	if ec.Engine == EngineVLLM && (ec.GPUMemoryUtilizationPerMille < 1 || ec.GPUMemoryUtilizationPerMille > 1000) {
		return errors.New("gpu_memory_utilization_per_mille is not from 1 to 1000")
	}
	if ec.Engine != EngineVLLM && ec.GPUMemoryUtilizationPerMille != 0 {
		return errors.New("gpu_memory_utilization_per_mille is set for an engine without it")
	}
	names := map[string]bool{}
	for _, t := range ec.KVTypes {
		if t.Name == "" || names[t.Name] {
			return fmt.Errorf("cache type name %q is empty or repeated", t.Name)
		}
		names[t.Name] = true
		if t.Num < 1 || t.Num > maxCacheRatio || t.Den < 1 || t.Den > maxCacheRatio {
			return fmt.Errorf("cache type %q: num and den are not from 1 to 64", t.Name)
		}
		if err := checkProvenance("kv_types "+t.Name, t.Provenance); err != nil {
			return err
		}
	}
	if len(ec.KVTypes) == 0 {
		return errors.New("kv_types is empty")
	}
	if ec.DefaultKVType != "" && !names[ec.DefaultKVType] {
		return fmt.Errorf("default_kv_type %q is not a cache type", ec.DefaultKVType)
	}
	for i, r := range ec.ExpertCacheReserves {
		if len(r.QuantPrefixes) == 0 {
			return fmt.Errorf("expert_cache_reserves[%d] has no quant prefix", i)
		}
		for _, p := range r.QuantPrefixes {
			if p == "" || strings.ContainsAny(p, " \t\\/") {
				return fmt.Errorf("expert_cache_reserves[%d] has a bad quant prefix", i)
			}
		}
		if r.ReserveMiB < 0 || r.ReserveMiB > maxCoefMiB {
			return fmt.Errorf("expert_cache_reserves[%d] reserve_mib is not from 0 to 2^30", i)
		}
		if !fieldNotePattern.MatchString(r.FieldNote) {
			return fmt.Errorf("expert_cache_reserves[%d] field_note %q is not FN-nn", i, r.FieldNote)
		}
	}
	return nil
}

// checkProvenance requires a field note, a source text or an estimate flag. It
// also checks that a source text names no path and no address.
func checkProvenance(name string, p Provenance) error {
	if p.FieldNote != "" && !fieldNotePattern.MatchString(p.FieldNote) {
		return fmt.Errorf("%s: field_note %q is not FN-nn", name, p.FieldNote)
	}
	if p.FieldNote == "" && p.Source == "" && !p.Estimate {
		return fmt.Errorf("%s has no provenance", name)
	}
	if strings.Contains(p.Source, `\`) || strings.Contains(p.Source, "://") {
		return fmt.Errorf("%s: source holds a backslash or an address", name)
	}
	return nil
}
