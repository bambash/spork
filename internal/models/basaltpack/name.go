package basaltpack

import (
	"fmt"
	"regexp"
	"strings"
)

// packExt is the file name extension of a pack.
const packExt = ".basalt"

var (
	// quantToken matches a quantisation name that can end the name of a
	// pack, for example NVFP4, MXFP8, BF16, IQ1_M or Q4_K_M.
	quantToken = regexp.MustCompile(`(?i)^(?:(?:nv|mx)?fp(?:4|8|16|32)|b?f(?:16|32)|i?q[1-8](?:_(?:[01]|k|xxs|xs|s|m|l|xl|xxl|nl))+|tq[12]_0)$`)
	// bpwToken matches a size in bits per weight, for example 3.000bpw.
	bpwToken = regexp.MustCompile(`(?i)^[0-9]+(?:\.[0-9]+)?bpw$`)
)

// quantFromName returns the quantisation at the end of the file name of a
// pack, as the name writes it, or "" when the name does not end in one.
// parts is the number of files of the pack: the name of a pack in parts ends
// in the part number, which is not part of the quantisation.
//
// A quantisation can have a first word that names the scheme, as in
// UD-IQ1_M and STQ-3.000bpw. Only known first words are taken, so the last
// word of the model name is never mistaken for one.
func quantFromName(name string, parts int) string {
	stem := trimExt(name)
	if parts > 1 {
		stem = trimPartNumber(stem)
	}
	rest, last := cutLast(stem)
	var schemes []string
	switch {
	case quantToken.MatchString(last):
		schemes = []string{"UD"}
	case bpwToken.MatchString(last):
		schemes = []string{"STQ", "EXL2", "EXL3"}
	default:
		return ""
	}
	_, before := cutLast(rest)
	for _, s := range schemes {
		if strings.EqualFold(before, s) {
			return before + "-" + last
		}
	}
	return last
}

// splitFirstPartName splits the file name of the first part of a pack into
// the text before the part number and the extension. ok is false when the
// name does not end in the number 01: the engine finds the other parts by
// that number, so without it they have no names.
func splitFirstPartName(base string) (prefix, ext string, ok bool) {
	stem := trimExt(base)
	if !strings.HasSuffix(stem, "-01") {
		return "", "", false
	}
	return stem[:len(stem)-2], base[len(stem):], true
}

// partName returns the file name of the part with the given index. The first
// part has index 0 and the number 01.
func partName(prefix string, index int, ext string) string {
	return fmt.Sprintf("%s%02d%s", prefix, index+1, ext)
}

// trimExt removes the pack extension, in any case, from a file name.
func trimExt(name string) string {
	if n := len(name) - len(packExt); n >= 0 && strings.EqualFold(name[n:], packExt) {
		return name[:n]
	}
	return name
}

// trimPartNumber removes a part number, a hyphen and two digits, from the
// end of a file name without its extension.
func trimPartNumber(stem string) string {
	n := len(stem) - 3
	if n >= 0 && stem[n] == '-' && isDigit(stem[n+1]) && isDigit(stem[n+2]) {
		return stem[:n]
	}
	return stem
}

// cutLast splits s at its last hyphen. Without a hyphen, all of s is the
// last word.
func cutLast(s string) (rest, last string) {
	if i := strings.LastIndexByte(s, '-'); i >= 0 {
		return s[:i], s[i+1:]
	}
	return "", s
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }
