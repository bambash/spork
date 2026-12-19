package gguf

import (
	"fmt"
	"regexp"
	"strings"
)

// ggufExt is the file name extension of a GGUF file.
const ggufExt = ".gguf"

// quantWord matches a word of a file name that is, or ends in, the name of a
// quantisation: Q4_K_M, IQ1_M, Q8_0, BF16, F16. The parts after the bit
// width are a closed list, so a word of the model name does not match.
var quantWord = regexp.MustCompile(`(?i)(?:^|_)((?:iq[1-4]|q[1-8])(?:_(?:[01]|k|xxs|xs|s|m|l|xl|xxl|nl))+|bf16|f16|f32|f64|tq[12]_0|mxfp4(?:_moe)?)$`)

// quantFromName returns the quantisation that the name of a GGUF file
// states, in upper case, or "" when the name states none. The last word of
// the name that is a quantisation wins. The word UD before it marks a
// dynamic quantisation and is kept: UD-Q4_K_XL.
func quantFromName(name string) string {
	words := strings.FieldsFunc(trimExt(name), func(r rune) bool {
		return r == '-' || r == '.' || r == ' '
	})
	for n := len(words) - 1; n >= 0; n-- {
		m := quantWord.FindStringSubmatch(words[n])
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

// nameSaysProjector reports the word that marks the file of a vision
// projector.
func nameSaysProjector(name string) bool {
	return strings.Contains(strings.ToLower(name), "mmproj")
}

// splitNames returns the file names of a split set, in order, from the name
// of one of its files. no is the index of that file and count is the size of
// the set, both from the key-value block.
//
// llama.cpp finds the files of a set by the end of the name, which is
// -00001-of-00003.gguf for the first of three. ok is false when the file is
// not part of a set, and when its name does not end that way: the other
// files then have no names.
func splitNames(name string, no, count int) (names []string, ok bool) {
	if count <= 1 {
		return nil, false
	}
	stem := trimExt(name)
	if len(stem) == len(name) {
		return nil, false
	}
	prefix, found := strings.CutSuffix(stem, splitSuffix(no, count))
	if !found {
		return nil, false
	}
	ext := name[len(stem):]
	names = make([]string, count)
	for n := range names {
		names[n] = prefix + splitSuffix(n, count) + ext
	}
	return names, true
}

// splitSuffix returns the end of the name of file number index, counted
// from 0, in a set of count files, without the extension.
func splitSuffix(index, count int) string {
	return fmt.Sprintf("-%05d-of-%05d", index+1, count)
}

// trimExt removes the GGUF extension, in any case, from a file name.
func trimExt(name string) string {
	if n := len(name) - len(ggufExt); n >= 0 && strings.EqualFold(name[n:], ggufExt) {
		return name[:n]
	}
	return name
}
