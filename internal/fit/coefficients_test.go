package fit

import (
	"strings"
	"testing"
)

func TestCoefficientsValidate(t *testing.T) {
	if err := testCoefficients().Validate(); err != nil {
		t.Fatalf("the test table is invalid: %v", err)
	}
	// engine returns the entry with the name, in a copy of the table.
	withEngine := func(c Coefficients, name Engine, edit func(*EngineCoefficients)) Coefficients {
		for i := range c.Engines {
			if c.Engines[i].Engine == name {
				edit(&c.Engines[i])
			}
		}
		return c
	}
	tests := []struct {
		name   string
		mutate func(Coefficients) Coefficients
	}{
		{"schema version 2", func(c Coefficients) Coefficients { c.SchemaVersion = 2; return c }},
		{"version 0", func(c Coefficients) Coefficients { c.Version = 0; return c }},
		{"margin 0", func(c Coefficients) Coefficients { c.TightMargin.PerMille = 0; return c }},
		{"margin above 1000", func(c Coefficients) Coefficients { c.TightMargin.PerMille = 1001; return c }},
		{"margin without provenance", func(c Coefficients) Coefficients {
			c.TightMargin.Provenance = Provenance{}
			return c
		}},
		{"no engine", func(c Coefficients) Coefficients {
			c.Engines = c.Engines[1:]
			return c
		}},
		{"an engine listed twice", func(c Coefficients) Coefficients {
			c.Engines = append(c.Engines, c.Engines[0])
			return c
		}},
		{"overhead without provenance", func(c Coefficients) Coefficients {
			return withEngine(c, EngineBasalt, func(e *EngineCoefficients) { e.GPUOverheadMiB.Provenance = Provenance{} })
		}},
		{"overhead negative", func(c Coefficients) Coefficients {
			return withEngine(c, EngineBasalt, func(e *EngineCoefficients) { e.GPUOverheadMiB.Value = -1 })
		}},
		{"overhead above 2^30 MiB", func(c Coefficients) Coefficients {
			return withEngine(c, EngineBasalt, func(e *EngineCoefficients) { e.GPUOverheadMiB.Value = 1<<30 + 1 })
		}},
		{"basalt without max-running", func(c Coefficients) Coefficients {
			return withEngine(c, EngineBasalt, func(e *EngineCoefficients) { e.DefaultMaxRunning = 0 })
		}},
		{"max-running on llama.cpp", func(c Coefficients) Coefficients {
			return withEngine(c, EngineLlamaCpp, func(e *EngineCoefficients) { e.DefaultMaxRunning = 1 })
		}},
		{"vllm without utilization", func(c Coefficients) Coefficients {
			return withEngine(c, EngineVLLM, func(e *EngineCoefficients) { e.GPUMemoryUtilizationPerMille = 0 })
		}},
		{"utilization on basalt", func(c Coefficients) Coefficients {
			return withEngine(c, EngineBasalt, func(e *EngineCoefficients) { e.GPUMemoryUtilizationPerMille = 920 })
		}},
		{"repeated cache type", func(c Coefficients) Coefficients {
			return withEngine(c, EngineBasalt, func(e *EngineCoefficients) { e.KVTypes = append(e.KVTypes, e.KVTypes[0]) })
		}},
		{"cache type with zero num", func(c Coefficients) Coefficients {
			return withEngine(c, EngineBasalt, func(e *EngineCoefficients) { e.KVTypes[0].Num = 0 })
		}},
		{"cache type with num above 64", func(c Coefficients) Coefficients {
			return withEngine(c, EngineBasalt, func(e *EngineCoefficients) { e.KVTypes[0].Num = 65 })
		}},
		{"cache type without provenance", func(c Coefficients) Coefficients {
			return withEngine(c, EngineBasalt, func(e *EngineCoefficients) { e.KVTypes[0].Provenance = Provenance{} })
		}},
		{"no cache types", func(c Coefficients) Coefficients {
			return withEngine(c, EngineLlamaCpp, func(e *EngineCoefficients) { e.KVTypes = nil })
		}},
		{"default type not in the table", func(c Coefficients) Coefficients {
			return withEngine(c, EngineBasalt, func(e *EngineCoefficients) { e.DefaultKVType = "fp4" })
		}},
		{"reserve without prefix", func(c Coefficients) Coefficients {
			return withEngine(c, EngineLlamaCpp, func(e *EngineCoefficients) { e.ExpertCacheReserves[0].QuantPrefixes = nil })
		}},
		{"reserve with a bad prefix", func(c Coefficients) Coefficients {
			return withEngine(c, EngineLlamaCpp, func(e *EngineCoefficients) { e.ExpertCacheReserves[0].QuantPrefixes = []string{"IQ 1"} })
		}},
		{"reserve without field note", func(c Coefficients) Coefficients {
			return withEngine(c, EngineLlamaCpp, func(e *EngineCoefficients) { e.ExpertCacheReserves[0].FieldNote = "" })
		}},
		{"locked point windows RAM zero", func(c Coefficients) Coefficients {
			c.LockedRAMPoints[0].WindowsRAMMiB = 0
			return c
		}},
		{"locked point without field note", func(c Coefficients) Coefficients {
			c.LockedRAMPoints[0].FieldNote = ""
			return c
		}},
		{"locked point with a short note", func(c Coefficients) Coefficients {
			c.LockedRAMPoints[0].FieldNote = "FN-1"
			return c
		}},
		{"no loaded point", func(c Coefficients) Coefficients {
			var kept []LockedPoint
			for _, p := range c.LockedRAMPoints {
				if !p.Loaded {
					kept = append(kept, p)
				}
			}
			c.LockedRAMPoints = kept
			return c
		}},
		{"no failed point", func(c Coefficients) Coefficients {
			var kept []LockedPoint
			for _, p := range c.LockedRAMPoints {
				if p.Loaded {
					kept = append(kept, p)
				}
			}
			c.LockedRAMPoints = kept
			return c
		}},
		{"a failed point below the best loaded ratio", func(c Coefficients) Coefficients {
			// 8,192 of 31,222 MiB is a failed ratio of 0.262, below the loaded 0.344.
			c.LockedRAMPoints = append(c.LockedRAMPoints, LockedPoint{WindowsRAMMiB: 31222, LockedMiB: 8192, Loaded: false, FieldNote: "FN-46"})
			return c
		}},
		{"a source with a backslash", func(c Coefficients) Coefficients {
			return withEngine(c, EngineBasalt, func(e *EngineCoefficients) { e.RAMFloorMiB.Provenance = Provenance{Source: `models\cache`} })
		}},
		{"a source with an address", func(c Coefficients) Coefficients {
			return withEngine(c, EngineBasalt, func(e *EngineCoefficients) { e.RAMFloorMiB.Provenance = Provenance{Source: "see https://example.com"} })
		}},
		{"a field note with a short number", func(c Coefficients) Coefficients {
			return withEngine(c, EngineBasalt, func(e *EngineCoefficients) { e.GPUOverheadMiB.Provenance = Provenance{FieldNote: "FN-1"} })
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.mutate(cloneCoefficients(testCoefficients())).Validate(); err == nil {
				t.Errorf("Validate accepted the table, want an error")
			}
		})
	}
}

// TestCoefficientsValidateNamesTheProblem checks that the error names the field.
func TestCoefficientsValidateNamesTheProblem(t *testing.T) {
	c := cloneCoefficients(testCoefficients())
	c.TightMargin.PerMille = 0
	err := c.Validate()
	if err == nil || !strings.Contains(err.Error(), "tight_margin") {
		t.Errorf("error %v does not name tight_margin", err)
	}
}

// cloneCoefficients returns a deep copy, so a mutation does not reach the shared table.
func cloneCoefficients(c Coefficients) Coefficients {
	out := c
	out.LockedRAMPoints = append([]LockedPoint(nil), c.LockedRAMPoints...)
	out.Engines = make([]EngineCoefficients, len(c.Engines))
	for i, e := range c.Engines {
		e.KVTypes = append([]CacheType(nil), e.KVTypes...)
		e.ExpertCacheReserves = append([]ExpertReserve(nil), e.ExpertCacheReserves...)
		out.Engines[i] = e
	}
	return out
}
