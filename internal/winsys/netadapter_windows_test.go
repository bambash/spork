package winsys

import (
	"testing"
	"unicode/utf8"
)

// This test lists the network adapters of the real machine and changes
// nothing. It checks only the shape of the result. Its messages name an
// adapter by its index, never by its description.
func TestNetAdapters(t *testing.T) {
	needHardware(t)

	adapters, err := NetAdapters()
	if err != nil {
		t.Fatalf("NetAdapters: %v", err)
	}
	if len(adapters) == 0 {
		t.Error("NetAdapters found no adapter, want at least one")
	}
	if len(adapters) > MaxNetAdapters {
		t.Errorf("NetAdapters returned %d adapters, want at most %d", len(adapters), MaxNetAdapters)
	}
	problems := 0
	for i, a := range adapters {
		if a.Description == "" {
			t.Errorf("adapter %d has an empty description", i)
		}
		if n := utf8.RuneCountInString(a.Description); n > MaxAdapterDescription {
			t.Errorf("adapter %d has a description of %d characters, want at most %d", i, n, MaxAdapterDescription)
		}
		if !a.HasProblem && a.ProblemCode != 0 {
			t.Errorf("adapter %d has the problem code %d without a problem", i, a.ProblemCode)
		}
		if a.HasProblem {
			problems++
		}
	}
	t.Logf("%d network adapters, %d with a problem code", len(adapters), problems)
}
