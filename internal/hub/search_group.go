package hub

import (
	"cmp"
	"maps"
	"math"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
)

// The name rules here follow the format readers of internal/models, which
// keep their rules unexported. The two must agree: a choice that the Hub
// view groups is a model that the library finds after the download.

const (
	ggufExt          = ".gguf"
	packExt          = ".basalt"
	safetensorsExt   = ".safetensors"
	checkpointConfig = "config.json"

	// maxSplitParts is the largest split set that a choice takes.
	maxSplitParts = 512
)

var (
	// ggufQuantWord is quantWord of models/gguf: a word of a file name that
	// is, or ends in, the name of a quantisation.
	ggufQuantWord = regexp.MustCompile(`(?i)(?:^|_)((?:iq[1-4]|q[1-8])(?:_(?:[01]|k|xxs|xs|s|m|l|xl|xxl|nl))+|bf16|f16|f32|f64|tq[12]_0|mxfp4(?:_moe)?)$`)
	// ggufSplit is a file of a split set: <prefix>-00001-of-00003.gguf.
	ggufSplit = regexp.MustCompile(`(?i)^(.*)-(\d{5})-of-(\d{5})\.gguf$`)
	// packPart is a part of a pack in parts: <prefix>-01.basalt.
	packPart = regexp.MustCompile(`(?i)^(.*)-(\d{2})\.basalt$`)
)

// otherWeightExts are the extensions of weights for other frameworks. A
// checkpoint choice leaves them out: its safetensors files hold the same
// weights.
var otherWeightExts = []string{".bin", ".pt", ".pth", ".ckpt", ".h5", ".msgpack", ".onnx", ".ot", ".tflite"}

// filesOf turns the file list of the Hub into files. A path that
// ValidFilePath refuses is left out and counted. A size comes from the
// large-file record when there is one.
func filesOf(siblings []hubSibling) (files []apitypes.HubFile, skipped int) {
	files = []apitypes.HubFile{}
	for _, s := range siblings {
		if !ValidFilePath(s.Path) {
			skipped++
			continue
		}
		file := apitypes.HubFile{Path: s.Path, Role: apitypes.HubFileOther}
		size := s.Size
		if s.LFS != nil {
			if s.LFS.Size != nil {
				size = s.LFS.Size
			}
			if sha := strings.ToLower(s.LFS.SHA256); sha256Pattern.MatchString(sha) {
				file.SHA256 = sha
			}
		}
		if size != nil && *size >= 0 {
			value := *size
			file.SizeBytes = &value
		}
		files = append(files, file)
	}
	return files, skipped
}

// groupFiles returns the choices of a download from the files of a repo:
// each pack, each GGUF model file or split set with a projector, and the
// whole checkpoint. The packs come first, then the GGUF choices, then the
// checkpoint, each kind by size. The result is never nil.
func groupFiles(files []apitypes.HubFile) []apitypes.HubChoice {
	var ggufs, projectors, packs, others []apitypes.HubFile
	for _, f := range files {
		lower := strings.ToLower(f.Path)
		switch {
		case strings.HasSuffix(lower, ggufExt) && strings.Contains(strings.ToLower(path.Base(f.Path)), "mmproj"):
			projectors = append(projectors, f)
		case strings.HasSuffix(lower, ggufExt):
			ggufs = append(ggufs, f)
		case strings.HasSuffix(lower, packExt):
			packs = append(packs, f)
		default:
			others = append(others, f)
		}
	}
	choices := []apitypes.HubChoice{}
	choices = append(choices, packChoices(packs)...)
	choices = append(choices, ggufChoices(ggufs, projectors)...)
	if checkpoint, ok := checkpointChoice(others); ok {
		choices = append(choices, checkpoint)
	}
	sortChoices(choices)
	return choices
}

// ggufChoices returns one choice for each GGUF model file that is not part
// of a split set, and one for each split set.
func ggufChoices(models, projectors []apitypes.HubFile) []apitypes.HubChoice {
	type set struct {
		prefix string
		count  int
		parts  map[int]apitypes.HubFile
	}
	sets := map[string]*set{}
	var order []string
	var choices []apitypes.HubChoice
	for _, f := range models {
		if m := ggufSplit.FindStringSubmatch(f.Path); m != nil {
			no, _ := strconv.Atoi(m[2])
			count, _ := strconv.Atoi(m[3])
			if no >= 1 && no <= count && count <= maxSplitParts {
				key := m[1] + "\x00" + m[3]
				s := sets[key]
				if s == nil {
					s = &set{prefix: m[1], count: count, parts: map[int]apitypes.HubFile{}}
					sets[key] = s
					order = append(order, key)
				}
				s.parts[no] = f
				continue
			}
		}
		stem := trimExt(path.Base(f.Path), ggufExt)
		choices = append(choices, ggufChoice(stem, []apitypes.HubFile{asWeights(f)}, true, projectors))
	}
	for _, key := range order {
		s := sets[key]
		var files []apitypes.HubFile
		for _, no := range slices.Sorted(maps.Keys(s.parts)) {
			files = append(files, asWeights(s.parts[no]))
		}
		choices = append(choices, ggufChoice(path.Base(s.prefix), files, len(s.parts) == s.count, projectors))
	}
	return choices
}

// ggufChoice returns the choice of a GGUF model whose files are files, with
// the projector of its folder. name is the file name without the extension
// and without the part numbers.
func ggufChoice(name string, files []apitypes.HubFile, complete bool, projectors []apitypes.HubFile) apitypes.HubChoice {
	first := files[0].Path
	if projector, ok := pickProjector(projectors, path.Dir(first)); ok {
		projector.Role = apitypes.HubFileProjector
		files = append(files, projector)
	}
	quant := ggufQuant(name)
	label := quant
	if label == "" {
		label = name
	}
	return newChoice(apitypes.HubChoiceGGUF, "gguf:"+first, label, quant, complete, files)
}

// pickProjector returns the projector for a model in the folder dir: one in
// the same folder, or else one at the top of the repo. Of several it takes
// F16, then BF16, then F32, then the first by path: llama.cpp loads each of
// them, and F16 is the usual one.
func pickProjector(projectors []apitypes.HubFile, dir string) (apitypes.HubFile, bool) {
	var candidates []apitypes.HubFile
	for _, p := range projectors {
		if path.Dir(p.Path) == dir {
			candidates = append(candidates, p)
		}
	}
	if len(candidates) == 0 {
		for _, p := range projectors {
			if path.Dir(p.Path) == "." {
				candidates = append(candidates, p)
			}
		}
	}
	if len(candidates) == 0 {
		return apitypes.HubFile{}, false
	}
	slices.SortFunc(candidates, func(a, b apitypes.HubFile) int { return strings.Compare(a.Path, b.Path) })
	for _, want := range []string{"F16", "BF16", "F32"} {
		for _, p := range candidates {
			if ggufQuant(trimExt(path.Base(p.Path), ggufExt)) == want {
				return p, true
			}
		}
	}
	return candidates[0], true
}

// ggufQuant returns the quantisation that a GGUF file name without its
// extension states, in upper case, or "". It is quantFromName of
// models/gguf: the last word that is a quantisation wins, and the word UD
// before it is kept.
func ggufQuant(stem string) string {
	words := strings.FieldsFunc(stem, func(r rune) bool { return r == '-' || r == '.' || r == ' ' })
	for n := len(words) - 1; n >= 0; n-- {
		m := ggufQuantWord.FindStringSubmatch(words[n])
		if m == nil {
			continue
		}
		quant := strings.ToUpper(m[1])
		if n > 0 && len(m[1]) == len(words[n]) && strings.EqualFold(words[n-1], "UD") {
			return "UD-" + quant
		}
		return quant
	}
	return ""
}

// packChoices returns one choice for each pack: a single file, or all the
// parts of a pack in parts. A pack in parts is complete when its parts are
// numbered from 01 without a gap.
func packChoices(files []apitypes.HubFile) []apitypes.HubChoice {
	sets := map[string]map[int]apitypes.HubFile{}
	var order []string
	var choices []apitypes.HubChoice
	for _, f := range files {
		if m := packPart.FindStringSubmatch(f.Path); m != nil {
			if no, _ := strconv.Atoi(m[2]); no >= 1 {
				if sets[m[1]] == nil {
					sets[m[1]] = map[int]apitypes.HubFile{}
					order = append(order, m[1])
				}
				sets[m[1]][no] = f
				continue
			}
		}
		choices = append(choices, newChoice(apitypes.HubChoicePack, "pack:"+f.Path,
			trimExt(path.Base(f.Path), packExt), "", true, []apitypes.HubFile{asWeights(f)}))
	}
	for _, prefix := range order {
		nos := slices.Sorted(maps.Keys(sets[prefix]))
		var parts []apitypes.HubFile
		for _, no := range nos {
			parts = append(parts, asWeights(sets[prefix][no]))
		}
		complete := nos[0] == 1 && nos[len(nos)-1] == len(nos)
		choices = append(choices, newChoice(apitypes.HubChoicePack, "pack:"+parts[0].Path,
			path.Base(prefix), "", complete, parts))
	}
	return choices
}

// checkpointChoice returns the whole checkpoint at the top of the repo: the
// files outside any folder, without the weights of other frameworks and
// without .gitattributes. There is one only when config.json and a
// safetensors file are at the top.
func checkpointChoice(files []apitypes.HubFile) (apitypes.HubChoice, bool) {
	var picked []apitypes.HubFile
	hasConfig, hasWeights := false, false
	for _, f := range files {
		lower := strings.ToLower(f.Path)
		if strings.Contains(f.Path, "/") || f.Path == ".gitattributes" ||
			slices.ContainsFunc(otherWeightExts, func(ext string) bool { return strings.HasSuffix(lower, ext) }) {
			continue
		}
		if f.Path == checkpointConfig {
			hasConfig = true
		}
		if strings.HasSuffix(lower, safetensorsExt) {
			hasWeights = true
			f = asWeights(f)
		}
		picked = append(picked, f)
	}
	if !hasConfig || !hasWeights {
		return apitypes.HubChoice{}, false
	}
	return newChoice(apitypes.HubChoiceCheckpoint, "checkpoint", "", "", true, picked), true
}

// newChoice returns a choice with the sum of the sizes of its files. The
// size is null when a file has no size or when the sum does not fit.
func newChoice(kind apitypes.HubChoiceKind, id, label, quant string, complete bool, files []apitypes.HubFile) apitypes.HubChoice {
	choice := apitypes.HubChoice{ID: id, Kind: kind, Label: label, Quant: quant, Complete: complete, Files: files}
	var total int64
	for _, f := range files {
		if f.SizeBytes == nil || *f.SizeBytes > math.MaxInt64-total {
			return choice
		}
		total += *f.SizeBytes
	}
	choice.SizeBytes = &total
	return choice
}

// sortChoices orders the choices: packs, then GGUF, then the checkpoint;
// in each kind the smallest first, a choice without a size last, and then
// by ID.
func sortChoices(choices []apitypes.HubChoice) {
	rank := func(kind apitypes.HubChoiceKind) int {
		switch kind {
		case apitypes.HubChoicePack:
			return 0
		case apitypes.HubChoiceGGUF:
			return 1
		}
		return 2
	}
	slices.SortStableFunc(choices, func(a, b apitypes.HubChoice) int {
		if d := cmp.Compare(rank(a.Kind), rank(b.Kind)); d != 0 {
			return d
		}
		switch {
		case a.SizeBytes == nil && b.SizeBytes != nil:
			return 1
		case a.SizeBytes != nil && b.SizeBytes == nil:
			return -1
		case a.SizeBytes != nil && b.SizeBytes != nil && *a.SizeBytes != *b.SizeBytes:
			return cmp.Compare(*a.SizeBytes, *b.SizeBytes)
		}
		return strings.Compare(a.ID, b.ID)
	})
}

// asWeights returns f with the role of weights.
func asWeights(f apitypes.HubFile) apitypes.HubFile {
	f.Role = apitypes.HubFileWeights
	return f
}

// trimExt removes the extension ext, in any case, from a file name.
func trimExt(name, ext string) string {
	if n := len(name) - len(ext); n >= 0 && strings.EqualFold(name[n:], ext) {
		return name[:n]
	}
	return name
}
