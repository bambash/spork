package fetch

import (
	"cmp"
	"errors"
	"fmt"
	"strings"
)

// TagKind is the form of the release tags of one feed. The caller names it:
// only the caller knows how a publisher numbers its releases, and two forms
// have no order between them.
type TagKind int

const (
	// VersionTags are versions: "1.2.3" or "v1.2.3" with any count of
	// numbers, where "1.2" equals "1.2.0". A suffix marks a prerelease,
	// which is older than the version without it: "1.2.3-rc.1" is older
	// than "1.2.3". Text after a plus sign is ignored.
	VersionTags TagKind = iota + 1
	// BuildTags are build numbers: the letter "b" and a number, as in
	// "b1234".
	BuildTags
)

// tagParts is a release tag that was taken apart.
type tagParts struct {
	// numbers holds the numbers of a version, or the one number of a build,
	// as digits without leading zeros.
	numbers []string
	// pre holds the parts of a prerelease suffix, such as "rc" and "1" for
	// "-rc.1". It is nil for a tag without one.
	pre []string
}

// CompareTags compares two release tags of a feed whose tags have the form
// of kind. It returns a negative number when a is older than b, a positive
// number when a is newer, and 0 when they name the same release.
//
// A tag of another form is not ranked: it is older than every tag that has
// the form. Two such tags compare as text, so that a sort has one result.
func CompareTags(kind TagKind, a, b string) int {
	pa, aFits := parseTag(kind, a)
	pb, bFits := parseTag(kind, b)
	switch {
	case aFits && bFits:
		return compareParts(pa, pb)
	case aFits:
		return 1
	case bFits:
		return -1
	default:
		return strings.Compare(a, b)
	}
}

// Newest returns the release with the newest tag, as CompareTags orders the
// tags of kind. It passes over a release whose tag has another form: a
// stray tag must not win over the releases of the feed.
//
// When prereleases is false, Newest also passes over every prerelease. That
// is a release that the publisher marked as one, and a release whose tag
// has a prerelease suffix, whatever the publisher marked.
//
// ok is false when no release is left.
func Newest(releases []Release, kind TagKind, prereleases bool) (newest Release, ok bool) {
	var best tagParts
	for _, r := range releases {
		parts, fits := parseTag(kind, r.Tag)
		if !fits {
			continue
		}
		if !prereleases && (r.Prerelease || parts.pre != nil) {
			continue
		}
		if ok {
			c := compareParts(parts, best)
			// When two tags name one version, the later publication is
			// the newer release.
			if c < 0 || (c == 0 && !r.PublishedAt.After(newest.PublishedAt)) {
				continue
			}
		}
		newest, best, ok = r, parts, true
	}
	return newest, ok
}

// PickAsset returns the one asset whose name fits pattern. A pattern is a
// file name in which one "*" stands for any run of characters, as in
// "engine-*-windows-arm64.zip". Letter case counts.
//
// The error is in the chain of ErrNoAsset when no name fits, and of
// ErrAmbiguousAsset when more than one does: a guess between two files is
// not a safe choice of what to install.
func PickAsset(assets []Asset, pattern string) (Asset, error) {
	prefix, suffix, wildcard := strings.Cut(pattern, "*")
	if pattern == "" || strings.Contains(suffix, "*") {
		return Asset{}, fmt.Errorf("the asset pattern %q must be a name with at most one *", pattern)
	}
	var found []Asset
	for _, a := range assets {
		fits := a.Name == pattern
		if wildcard {
			fits = len(a.Name) >= len(prefix)+len(suffix) &&
				strings.HasPrefix(a.Name, prefix) && strings.HasSuffix(a.Name, suffix)
		}
		if fits {
			found = append(found, a)
		}
	}
	switch len(found) {
	case 0:
		return Asset{}, fmt.Errorf("%w %q", ErrNoAsset, pattern)
	case 1:
		return found[0], nil
	}
	names := make([]string, len(found))
	for i, a := range found {
		names[i] = a.Name
	}
	return Asset{}, fmt.Errorf("%w %q: %s", ErrAmbiguousAsset, pattern, strings.Join(names, ", "))
}

// compareParts orders two tags of one form.
func compareParts(a, b tagParts) int {
	if c := compareNumberLists(a.numbers, b.numbers); c != 0 {
		return c
	}
	return comparePrerelease(a.pre, b.pre)
}

// parseTag takes a release tag apart. ok is false when the tag does not
// have the form of kind.
func parseTag(kind TagKind, tag string) (parts tagParts, ok bool) {
	switch kind {
	case BuildTags:
		rest, found := cutLetter(tag, 'b')
		if !found || !isDigits(rest) {
			return tagParts{}, false
		}
		return tagParts{numbers: []string{trimZeros(rest)}}, true
	case VersionTags:
		version, _ := cutLetter(tag, 'v')
		numbers, rest, err := leadingNumbers(version)
		if err != nil {
			return tagParts{}, false
		}
		// Text after a plus sign names a build of the same version.
		rest, _, _ = strings.Cut(rest, "+")
		if rest == "" {
			return tagParts{numbers: numbers}, true
		}
		// "1.2.3-rc.1", "1.2.3rc1" and "1.2.rc1" all carry a suffix.
		suffix := strings.TrimLeft(rest, "-.")
		if suffix == "" {
			return tagParts{}, false
		}
		return tagParts{numbers: numbers, pre: strings.Split(suffix, ".")}, true
	}
	return tagParts{}, false
}

// cutLetter removes one leading letter from text, in either case.
func cutLetter(text string, letter byte) (string, bool) {
	if text != "" && (text[0] == letter || text[0] == letter-'a'+'A') {
		return text[1:], true
	}
	return text, false
}

// leadingNumbers reads numbers that dots separate from the start of text.
// It returns the numbers without leading zeros and the text after them.
func leadingNumbers(text string) (numbers []string, rest string, err error) {
	for {
		end := 0
		for end < len(text) && text[end] >= '0' && text[end] <= '9' {
			end++
		}
		if end == 0 {
			return nil, "", errors.New("no number")
		}
		numbers = append(numbers, trimZeros(text[:end]))
		text = text[end:]
		// A dot goes on to the next number only when a digit follows it.
		// In "1.2.rc1" the suffix starts at the second dot.
		if len(text) < 2 || text[0] != '.' || text[1] < '0' || text[1] > '9' {
			return numbers, text, nil
		}
		text = text[1:]
	}
}

func isDigits(text string) bool {
	if text == "" {
		return false
	}
	for i := range len(text) {
		if text[i] < '0' || text[i] > '9' {
			return false
		}
	}
	return true
}

// trimZeros removes leading zeros from digits and keeps one digit.
func trimZeros(digits string) string {
	for len(digits) > 1 && digits[0] == '0' {
		digits = digits[1:]
	}
	return digits
}

// compareNumbers compares two numbers that are digits without leading
// zeros. It does not convert them, so a number of any length is in order.
func compareNumbers(a, b string) int {
	if len(a) != len(b) {
		return cmp.Compare(len(a), len(b))
	}
	return strings.Compare(a, b)
}

// compareNumberLists compares the numbers of two versions. A missing number
// counts as zero.
func compareNumberLists(a, b []string) int {
	for i := range max(len(a), len(b)) {
		x, y := "0", "0"
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if c := compareNumbers(x, y); c != 0 {
			return c
		}
	}
	return 0
}

// comparePrerelease compares two prerelease suffixes by the rule of
// semantic versioning: no suffix is newest, a number is older than a word,
// and a suffix with fewer parts is older when the parts they share are
// equal.
func comparePrerelease(a, b []string) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return 1
	case b == nil:
		return -1
	}
	for i := range min(len(a), len(b)) {
		x, y := a[i], b[i]
		xNumber, yNumber := isDigits(x), isDigits(y)
		var c int
		switch {
		case xNumber && yNumber:
			c = compareNumbers(trimZeros(x), trimZeros(y))
		case xNumber:
			c = -1
		case yNumber:
			c = 1
		default:
			c = strings.Compare(x, y)
		}
		if c != 0 {
			return c
		}
	}
	return cmp.Compare(len(a), len(b))
}
