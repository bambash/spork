package hub

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/bambash/spork/internal/api/apitypes"
)

// The limits of the input that the client accepts.
const (
	// maxRepoIDBytes is the longest repo ID that the Hub allows.
	maxRepoIDBytes = 96
	// maxRevisionBytes is the longest revision.
	maxRevisionBytes = 128
	// maxQueryBytes is the longest search text.
	maxQueryBytes = 200
	// maxTaskBytes is the longest task name.
	maxTaskBytes = 64
	// maxFilePathBytes is the longest path of a file in a repo.
	maxFilePathBytes = 1024
	// maxTokenBytes is the longest token. It is the size of the token file
	// that is read (maxTokenFileBytes), because the Hub can give a token
	// longer than 512 characters.
	maxTokenBytes = 4096
)

var (
	// repoPart is the owner or the name of a repo, by the rules of the Hub:
	// letters, digits, "-", "_" and ".", and a letter or digit at each end.
	repoPart = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9._-]*[A-Za-z0-9])?$`)
	// revisionPattern is a branch, a tag or a commit without a slash.
	revisionPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	// taskPattern is a task of the Hub, such as "text-generation".
	taskPattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	// commitPattern is a commit ID.
	commitPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)
	// sha256Pattern is a SHA-256 in lower-case hexadecimal.
	sha256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
	// reservedName is a device name of Windows, which a file of that name
	// would open in place of a file.
	reservedName = regexp.MustCompile(`(?i)^(?:con|prn|aux|nul|com[1-9]|lpt[1-9])$`)
)

// ValidRepoID reports whether id is a repo ID that the client sends:
// owner/name, each part of letters, digits, "-", "_" and "." with a letter
// or digit at each end, without "--" or "..", and at most 96 bytes in all.
// Such an ID needs no escaping in an address.
func ValidRepoID(id string) bool {
	if id == "" || len(id) > maxRepoIDBytes {
		return false
	}
	owner, name, ok := strings.Cut(id, "/")
	if !ok || strings.Contains(name, "/") {
		return false
	}
	for _, part := range []string{owner, name} {
		if !repoPart.MatchString(part) || strings.Contains(part, "--") || strings.Contains(part, "..") {
			return false
		}
	}
	return true
}

// ValidRevision reports whether rev is a revision that the client sends: a
// branch, a tag or a commit of letters, digits, "-", "_" and ".", without a
// slash and without "..", at most 128 bytes.
func ValidRevision(rev string) bool {
	return rev != "" && len(rev) <= maxRevisionBytes && revisionPattern.MatchString(rev) && !strings.Contains(rev, "..")
}

// ValidFilePath reports whether p is a path in a repo that is safe to show
// and to write below a folder on Windows and on Linux: folders split by
// "/", no empty part, no "." or "..", no part that ends in a dot or a space,
// no device name of Windows, no control character, and none of the
// characters \ : * ? " < > |.
func ValidFilePath(p string) bool {
	if p == "" || len(p) > maxFilePathBytes || !utf8.ValidString(p) {
		return false
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`\:*?"<>|`, r) {
			return false
		}
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return false
		}
		stem, _, _ := strings.Cut(part, ".")
		if reservedName.MatchString(strings.TrimSpace(stem)) {
			return false
		}
	}
	return true
}

// validQueryText reports whether text is a search text that the client
// sends: UTF-8, at most 200 bytes, and no control character.
func validQueryText(text string) bool {
	if len(text) > maxQueryBytes || !utf8.ValidString(text) {
		return false
	}
	return strings.IndexFunc(text, unicode.IsControl) < 0
}

// validTask reports whether task is a task name of the Hub.
func validTask(task string) bool {
	return len(task) <= maxTaskBytes && taskPattern.MatchString(task)
}

// taskOf returns the task that the Hub gave when it is a valid task name,
// and "" otherwise.
func taskOf(task string) string {
	if validTask(task) {
		return task
	}
	return ""
}

// validToken reports whether token can be sent in a header: printable ASCII
// characters without a space, and no longer than maxTokenBytes.
func validToken(token string) bool {
	if token == "" || len(token) > maxTokenBytes {
		return false
	}
	for i := range len(token) {
		if token[i] < 0x21 || token[i] > 0x7e {
			return false
		}
	}
	return true
}

// checkRepo validates a repo ID and a revision, and returns the revision
// with its default.
func checkRepo(repo, revision string) (string, error) {
	if !ValidRepoID(repo) {
		return "", invalid(apitypes.HubRepoParameter,
			"The repo ID is not valid. It has the form owner/name, with letters, digits, '-', '_' and '.'.")
	}
	if revision == "" {
		return defaultRevision, nil
	}
	if !ValidRevision(revision) {
		return "", invalid(apitypes.HubRevisionParameter,
			"The revision is not valid. Give a branch, a tag or a commit, with letters, digits, '-', '_' and '.'.")
	}
	return revision, nil
}
