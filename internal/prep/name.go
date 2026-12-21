package prep

import (
	"regexp"
	"strings"
)

// maxOutputName is the longest stem of a pack.
const maxOutputName = 100

// splitPart matches the "-00001-of-00004" part of a split GGUF name.
var splitPart = regexp.MustCompile(`-\d+-of-\d+$`)

// unsafeRun matches a run of characters that a pack name does not keep.
var unsafeRun = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// OutputName returns the stem of the pack: the GGUF file name without ".gguf" and
// without a "-00001-of-00004" style suffix, or the checkpoint folder name. Letters,
// digits, ".", "_" and "-" stay. Every other run of characters becomes one "-".
// Leading and trailing "-", "_" and "." go. The stem has at most 100 characters.
// An empty stem gives "model".
func OutputName(src Source) string {
	base := lastElement(src.Path)
	if src.Kind == SourceGGUF {
		base = strings.TrimSuffix(base, ".gguf")
		base = splitPart.ReplaceAllString(base, "")
	}
	name := unsafeRun.ReplaceAllString(base, "-")
	name = strings.Trim(name, "-_.")
	if len(name) > maxOutputName {
		name = strings.Trim(name[:maxOutputName], "-_.")
	}
	if name == "" {
		return "model"
	}
	return name
}

// lastElement returns the last element of a path that uses "/" or "\" as the
// separator, without trailing separators.
func lastElement(p string) string {
	p = strings.TrimRight(p, `/\`)
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		return p[i+1:]
	}
	return p
}
