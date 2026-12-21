package catalog

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/bambash/spork/internal/fit"
)

// fitJSON is the coefficient table of the fit model that ships inside the
// binary.
//
//go:embed fit.json
var fitJSON []byte

// FitCoefficients parses and checks the coefficient table that ships inside
// the binary.
func FitCoefficients() (fit.Coefficients, error) {
	return ParseFitCoefficients(fitJSON)
}

// ParseFitCoefficients reads a coefficient table and checks it. It refuses a
// file over MaxFileBytes, a field that the schema does not have, more than one
// JSON value, a scalar without provenance, and any table that fit.Validate
// refuses.
func ParseFitCoefficients(data []byte) (fit.Coefficients, error) {
	if len(data) > MaxFileBytes {
		return fit.Coefficients{}, fmt.Errorf("fit coefficients: the file has %d bytes, more than %d", len(data), MaxFileBytes)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var f fitFile
	if err := dec.Decode(&f); err != nil {
		return fit.Coefficients{}, fmt.Errorf("fit coefficients: decode the file: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return fit.Coefficients{}, errors.New("fit coefficients: the file holds more than one JSON value")
	}
	c, err := f.coefficients()
	if err != nil {
		return fit.Coefficients{}, fmt.Errorf("fit coefficients: %w", err)
	}
	if err := c.Validate(); err != nil {
		return fit.Coefficients{}, fmt.Errorf("fit coefficients: %w", err)
	}
	return c, nil
}

// fitFile is the schema of the coefficient file. Its types are the types of
// the fit package, except for the scalars of an engine. The fit package holds
// no provenance for them, so the file gives each one a provenance and this
// package checks it.
type fitFile struct {
	SchemaVersion   int               `json:"schema_version"`
	Version         int               `json:"version"`
	TightMargin     fit.TightMargin   `json:"tight_margin"`
	LockedRAMPoints []fit.LockedPoint `json:"locked_ram_points"`
	Engines         []fitEngine       `json:"engines"`
}

// fitEngine is the schema of the numbers of one engine.
type fitEngine struct {
	Engine                       fit.Engine             `json:"engine"`
	GPUOverheadMiB               fit.Coefficient        `json:"gpu_overhead_mib"`
	EngineProcessMiB             fit.Coefficient        `json:"engine_process_mib"`
	RAMFloorMiB                  fit.Coefficient        `json:"ram_floor_mib"`
	EngineCacheMiB               fit.Coefficient        `json:"engine_cache_mib"`
	DefaultContextTokens         withProvenance[int64]  `json:"default_context_tokens"`
	DefaultMaxRunning            withProvenance[int64]  `json:"default_max_running"`
	DefaultKVType                withProvenance[string] `json:"default_kv_type"`
	GPUMemoryUtilizationPerMille withProvenance[int64]  `json:"gpu_memory_utilization_per_mille"`
	KVTypes                      []fit.CacheType        `json:"kv_types"`
	ExpertCacheReserves          []fit.ExpertReserve    `json:"expert_cache_reserves"`
}

// withProvenance is a scalar of the file with the provenance of its value.
type withProvenance[T any] struct {
	Value      T              `json:"value"`
	Provenance fit.Provenance `json:"provenance"`
}

// coefficients maps the file to the table of the fit package. It checks the
// provenance of each scalar, which the fit package does not hold.
func (f fitFile) coefficients() (fit.Coefficients, error) {
	c := fit.Coefficients{
		SchemaVersion:   f.SchemaVersion,
		Version:         f.Version,
		TightMargin:     f.TightMargin,
		LockedRAMPoints: f.LockedRAMPoints,
	}
	for _, e := range f.Engines {
		scalars := []struct {
			name string
			p    fit.Provenance
		}{
			{"default_context_tokens", e.DefaultContextTokens.Provenance},
			{"default_max_running", e.DefaultMaxRunning.Provenance},
			{"default_kv_type", e.DefaultKVType.Provenance},
			{"gpu_memory_utilization_per_mille", e.GPUMemoryUtilizationPerMille.Provenance},
		}
		for _, s := range scalars {
			if err := checkSourced(string(e.Engine)+"."+s.name, s.p); err != nil {
				return fit.Coefficients{}, err
			}
		}
		c.Engines = append(c.Engines, fit.EngineCoefficients{
			Engine:                       e.Engine,
			GPUOverheadMiB:               e.GPUOverheadMiB,
			EngineProcessMiB:             e.EngineProcessMiB,
			RAMFloorMiB:                  e.RAMFloorMiB,
			EngineCacheMiB:               e.EngineCacheMiB,
			DefaultContextTokens:         e.DefaultContextTokens.Value,
			DefaultMaxRunning:            e.DefaultMaxRunning.Value,
			DefaultKVType:                e.DefaultKVType.Value,
			GPUMemoryUtilizationPerMille: e.GPUMemoryUtilizationPerMille.Value,
			KVTypes:                      e.KVTypes,
			ExpertCacheReserves:          e.ExpertCacheReserves,
		})
	}
	return c, nil
}

// checkSourced requires a provenance on a scalar: a field note, a source or an
// estimate. A source names no path and no address.
func checkSourced(path string, p fit.Provenance) error {
	switch {
	case p.FieldNote == "" && p.Source == "" && !p.Estimate:
		return fmt.Errorf("%s has no provenance", path)
	case p.FieldNote != "" && !fieldNotePattern.MatchString(p.FieldNote):
		return fmt.Errorf("%s: field_note %q is not the ID of a field note", path, p.FieldNote)
	case strings.Contains(p.Source, `\`) || strings.Contains(p.Source, "://"):
		return fmt.Errorf("%s: source holds a backslash or an address", path)
	}
	return nil
}
