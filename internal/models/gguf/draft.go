package gguf

import "slices"

// draftArchitectures are the values of general.architecture that the
// llama.cpp converter writes for a draft head: a head that only a speculative
// decoding draft uses, and that the engine cannot serve alone. The list was
// read on 2026-12-21 from the table LLM_ARCH_NAMES in src/llama-arch.cpp of
// llama.cpp. A name that is not in this list is a model, so a new head shows
// as a model until the list gains it.
var draftArchitectures = []string{
	"eagle3",
	"dflash",
}

// IsDraftArchitecture reports whether name is the architecture of a draft
// head. The match is exact and case-sensitive. A name that only contains a
// draft name, an empty name and a name in another case are not drafts.
func IsDraftArchitecture(name string) bool {
	return name != "" && slices.Contains(draftArchitectures, name)
}
