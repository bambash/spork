package engine

import (
	"fmt"
	"sync"
	"testing"
)

func named(id ID, formats ...Format) stubEngine {
	return stubEngine{id: id, name: string(id), formats: formats}
}

func TestRegistry(t *testing.T) {
	r, err := NewRegistry(
		named(Basalt, FormatBasaltPack),
		named(LlamaCpp, FormatGGUF),
		named(VLLM, FormatSafetensors),
		named("other-gguf", FormatGGUF),
	)
	if err != nil {
		t.Fatal(err)
	}

	e, err := r.Get(LlamaCpp)
	if err != nil || e.ID() != LlamaCpp {
		t.Errorf("Get(llamacpp) = %v, %v", e, err)
	}
	if _, err := r.Get("nope"); CodeOf(err) != CodeEngineUnknown {
		t.Errorf("Get of an unknown engine: code = %q (%v), want %q", CodeOf(err), err, CodeEngineUnknown)
	}

	ids := func(engines []Engine) string {
		out := ""
		for _, e := range engines {
			out += string(e.ID()) + " "
		}
		return out
	}
	if got := ids(r.All()); got != "basalt llamacpp vllm other-gguf " {
		t.Errorf("All() = %q, want the order of registration", got)
	}
	if got := ids(r.ForFormat(FormatGGUF)); got != "llamacpp other-gguf " {
		t.Errorf("ForFormat(gguf) = %q", got)
	}
	if got := r.ForFormat(FormatFake); len(got) != 0 {
		t.Errorf("ForFormat(fake) = %q, want none", ids(got))
	}

	// All returns a copy: a caller cannot change the registry through it.
	all := r.All()
	all[0] = named("changed")
	if r.All()[0].ID() != Basalt {
		t.Error("a change to the result of All reached the registry")
	}
}

func TestRegistryRefusals(t *testing.T) {
	if _, err := NewRegistry(named(Fake), named(Fake)); err == nil {
		t.Error("two adapters with one ID were accepted")
	}
	r, err := NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Register(nil); err == nil {
		t.Error("a nil adapter was accepted")
	}
	if err := r.Register(named("")); err == nil {
		t.Error("an adapter with no ID was accepted")
	}
	if len(r.All()) != 0 {
		t.Error("a refused adapter was registered")
	}
}

func TestRegistryZeroValue(t *testing.T) {
	var r Registry
	if len(r.All()) != 0 {
		t.Error("the zero registry must be empty")
	}
	if _, err := r.Get(Fake); CodeOf(err) != CodeEngineUnknown {
		t.Errorf("Get on the zero registry: code = %q, want %q", CodeOf(err), CodeEngineUnknown)
	}
	if err := r.Register(named(Fake, FormatFake)); err != nil {
		t.Fatal(err)
	}
	if e, err := r.Get(Fake); err != nil || e.ID() != Fake {
		t.Errorf("Get after Register = %v, %v", e, err)
	}
}

func TestRegistryIsSafeForSeveralGoroutines(t *testing.T) {
	r, err := NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			id := ID(fmt.Sprintf("engine-%d", i))
			if err := r.Register(named(id, FormatGGUF)); err != nil {
				t.Errorf("Register(%s): %v", id, err)
			}
			if _, err := r.Get(id); err != nil {
				t.Errorf("Get(%s): %v", id, err)
			}
			r.All()
			r.ForFormat(FormatGGUF)
		})
	}
	wg.Wait()
	if len(r.All()) != 16 {
		t.Errorf("the registry holds %d adapters, want 16", len(r.All()))
	}
}
