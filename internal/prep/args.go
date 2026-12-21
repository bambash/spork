package prep

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// Inputs holds the values that the argument builder needs for one job.
type Inputs struct {
	// Source is the model to convert.
	Source Source
	// Out is the absolute path of the pack to write. It ends in ".basalt".
	Out string
	// Name is the served name of the pack. See OutputName.
	Name string
}

// nameRule is the rule of a served name.
var nameRule = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)

// allowedFlags lists the flags that prep passes to the converter. Every other
// flag is refused, including every flag of a mode that changes a pack.
var allowedFlags = map[string]bool{
	"--gguf":       true,
	"--checkpoint": true,
	"--out":        true,
	"--name":       true,
	"--mmproj":     true,
	"--workers":    true,
	"--no-vision":  true,
}

// valueFlags lists the allowed flags that take a value. A flag that is not in
// this set takes none.
var valueFlags = map[string]bool{
	"--gguf":       true,
	"--checkpoint": true,
	"--out":        true,
	"--name":       true,
	"--mmproj":     true,
	"--workers":    true,
}

// refusedFlags lists the flags that prep never passes, each with its reason.
var refusedFlags = map[string]string{
	"--force":         "overwrites a pack (FN-41)",
	"--stream-shards": "deletes the source files (FN-41)",
	"--into":          "changes a pack that exists",
	"--undo-dir":      "changes a pack that exists",
	"--roll-back":     "changes a pack that exists",
	"--splice":        "changes a pack that exists",
	"--expert-device": "needs torch or the GPU",
	"--expert-stats":  "needs torch or the GPU",
}

// RefusedFlags returns the flags that prep never passes, each with its reason. The
// result is a copy.
func RefusedFlags() map[string]string {
	out := make(map[string]string, len(refusedFlags))
	for k, v := range refusedFlags {
		out[k] = v
	}
	return out
}

// BuildArgs returns the arguments of the converter for the recipe and the inputs.
// It refuses an input that is not safe. The result always passes CheckArgs.
func BuildArgs(r Recipe, in Inputs) ([]string, error) {
	src := in.Source
	if r.Source != src.Kind {
		return nil, fmt.Errorf("recipe %s converts %s sources, not %s", r.ID, r.Source, src.Kind)
	}
	if !filepath.IsAbs(src.Path) {
		return nil, fmt.Errorf("source path %q is not absolute", src.Path)
	}
	if !filepath.IsAbs(in.Out) {
		return nil, fmt.Errorf("output path %q is not absolute", in.Out)
	}
	if !strings.HasSuffix(in.Out, ".basalt") {
		return nil, fmt.Errorf("output path %q does not end in .basalt", in.Out)
	}
	if !nameRule.MatchString(in.Name) {
		return nil, fmt.Errorf("pack name %q is not valid", in.Name)
	}
	if isDeviceName(in.Name) {
		return nil, fmt.Errorf("pack name %q is a Windows device name", in.Name)
	}
	var args []string
	switch r.Source {
	case SourceGGUF:
		args = []string{"--gguf", src.Path, "--out", in.Out, "--name", in.Name}
		if r.Vision == VisionProjectorOrOff || r.Vision == VisionProjectorIfPresent {
			if src.Projector != "" {
				if !filepath.IsAbs(src.Projector) {
					return nil, fmt.Errorf("projector path %q is not absolute", src.Projector)
				}
				args = append(args, "--mmproj", src.Projector)
			} else if r.Vision == VisionProjectorOrOff {
				args = append(args, "--no-vision")
			}
		}
	case SourceCheckpoint:
		args = []string{"--checkpoint", src.Path, "--out", in.Out, "--name", in.Name}
		if r.Workers > 0 {
			args = append(args, "--workers", fmt.Sprint(r.Workers))
		}
	default:
		return nil, fmt.Errorf("recipe %s has the unknown source %q", r.ID, r.Source)
	}
	return args, CheckArgs(args)
}

// CheckArgs refuses an argument list that the converter must not get. A flag
// is refused when it holds "=", when it is a refused flag or an abbreviation of
// one (argparse takes "--forc" as "--force"), and when it is not an allowed
// flag. A value must follow each flag that takes one, and it must not start with
// "-". A token that is neither a flag nor a value is refused. Each error names
// the token.
func CheckArgs(args []string) error {
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if !strings.HasPrefix(tok, "-") {
			return fmt.Errorf("argument %q is neither a flag nor the value of a flag", tok)
		}
		if strings.Contains(tok, "=") {
			return fmt.Errorf("flag %q is refused: a flag takes its value as the next argument", tok)
		}
		if reason, ok := refusedFlags[tok]; ok {
			return fmt.Errorf("flag %q is refused: it %s", tok, reason)
		}
		if isRefusedAbbreviation(tok) {
			return fmt.Errorf("flag %q is refused: the converter reads it as a refused flag", tok)
		}
		if !allowedFlags[tok] {
			return fmt.Errorf("flag %q is not allowed", tok)
		}
		if valueFlags[tok] {
			if i+1 >= len(args) {
				return fmt.Errorf("flag %q has no value", tok)
			}
			if strings.HasPrefix(args[i+1], "-") {
				return fmt.Errorf("flag %q has no value: the next argument is %q", tok, args[i+1])
			}
			i++
		}
	}
	return nil
}

// isRefusedAbbreviation reports whether tok is an abbreviation of a refused flag
// that the argument parser would accept. It needs at least three characters.
func isRefusedAbbreviation(tok string) bool {
	if len(tok) < 3 {
		return false
	}
	for flag := range refusedFlags {
		if strings.HasPrefix(flag, tok) {
			return true
		}
	}
	return false
}

// isDeviceName reports whether the name is a Windows device name, in any case and
// with or without an extension: "CON", "nul.basalt" and "COM1" all are. Windows
// reads such a name as the device, so a pack with it cannot be published.
func isDeviceName(name string) bool {
	stem := name
	if i := strings.IndexByte(name, '.'); i >= 0 {
		stem = name[:i]
	}
	upper := strings.ToUpper(stem)
	switch upper {
	case "CON", "PRN", "AUX", "NUL":
		return true
	}
	if len(upper) == 4 && (strings.HasPrefix(upper, "COM") || strings.HasPrefix(upper, "LPT")) {
		return upper[3] >= '1' && upper[3] <= '9'
	}
	return false
}
