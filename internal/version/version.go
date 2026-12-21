// Package version holds the identity of this build. The values are set at link
// time; a build without them is a development build.
package version

import "runtime"

var (
	// Version is the release version, without a leading "v".
	Version = "0.0.0-dev"
	// Commit is the full source commit ID, or empty.
	Commit = ""
	// Date is the build time in RFC 3339, or empty.
	Date = ""
)

// Info is the build identity in a form the API and the CLI can print.
type Info struct {
	Version string `json:"version"`
	Commit  string `json:"commit,omitempty"`
	Date    string `json:"date,omitempty"`
	Go      string `json:"go"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
}

// Get returns the identity of the running binary.
func Get() Info {
	return Info{
		Version: Version,
		Commit:  Commit,
		Date:    Date,
		Go:      runtime.Version(),
		OS:      runtime.GOOS,
		Arch:    runtime.GOARCH,
	}
}

// String is the one-line form: "spork 0.1.0 (abc1234, windows/arm64)".
func (i Info) String() string {
	s := "spork " + i.Version
	commit := i.Commit
	if len(commit) > 7 {
		commit = commit[:7]
	}
	if commit != "" {
		return s + " (" + commit + ", " + i.OS + "/" + i.Arch + ")"
	}
	return s + " (" + i.OS + "/" + i.Arch + ")"
}

// ReleaseOwner and ReleaseRepo name the GitHub repository whose releases are
// the releases of Spork. The daily check reads its release list, and the notice
// of a newer release links to its release page. A fork that publishes its own
// releases changes them.
const (
	// ReleaseOwner is the owner of the repository of the releases of Spork.
	ReleaseOwner = "bambash"
	// ReleaseRepo is the name of the repository of the releases of Spork.
	ReleaseRepo = "spork"
)

// ReleasePageURL returns the address of the release page of a tag, such as
// "https://github.com/bambash/spork/releases/tag/v0.2.0". The tag comes from
// the release list. The caller passes it as the list gives it, and the
// address is built here, never copied from the list.
func ReleasePageURL(tag string) string {
	return "https://github.com/" + ReleaseOwner + "/" + ReleaseRepo + "/releases/tag/" + tag
}

// NewIssueURL returns the address of the new-issue page of the repository of
// the releases of Spork. It has no query and no prefilled text: the person
// writes the report, and Spork sends nothing.
func NewIssueURL() string {
	return "https://github.com/" + ReleaseOwner + "/" + ReleaseRepo + "/issues/new"
}
