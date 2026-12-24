package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
)

// installWords are the words of the workbench that an install prints. Each one
// is the English string of its key in web/src/strings/table.ts. The marks are
// put back: {engine} is %[1]s, {version} is %[2]s, {repo} is %[3]s, {size} is
// %[4]s and {minutes} is %[5]s. TestInstallWordsAreTheWordsOfTheWorkbench
// checks each word against the table, so a change on one side fails a test.
var installWords = map[string]string{
	"engines.release.librariesNotice":      "If this machine has no cuBLAS libraries that %[1]s can use, the install downloads NVIDIA's package of them, up to 520 MB. The NVIDIA CUDA licence applies to them.",
	"engines.release.librariesIncluded":    "The release of %[1]s includes NVIDIA CUDA runtime libraries. The NVIDIA CUDA licence applies to them.",
	"engines.release.librariesLicence":     "Read the licence",
	"engines.release.confirm.body":         "%[1]s %[2]s comes from %[3]s. Spork cannot verify this release. It checks only that the download is complete, with a checksum from the same release. It cannot check who published it.",
	"engines.release.confirm.bodyChecksum": "%[1]s %[2]s comes from %[3]s. Spork cannot check who published this release.",
	"engines.release.confirm.runs":         "Installing it runs its code on this machine.",
	"engines.release.confirm.signed":       "The release carries a signed manifest. Spork checks the signature during the install.",
	"engines.release.checksum.forgeDigest": "The checksum comes from GitHub, not from the publisher. It proves the download is complete. It does not prove who built the files.",
	"engines.release.checksum.publisher":   "The checksum comes from the publisher's manifest in the same release. It proves the download is complete. It does not prove who published it.",
	"engines.release.checksum.other":       "Spork checks the download against a checksum.",
	"engines.install.confirm.from":         "%[1]s %[2]s comes from %[3]s.",
	"engines.install.confirm.download":     "Download: about %[4]s.",
	"engines.install.confirm.disk":         "Disk space: about %[4]s.",
	"engines.install.confirm.time":         "Time: about %[5]s minutes.",
	"engines.install.confirm.hosts":        "Spork downloads from:",
	"engines.install.confirm.thirdParty":   "This installs third-party code. No key that Spork pins signs it.",
	"engines.install.confirm.pinned":       "The Python packages are pinned by version, not by hash. Spork cannot check that a package is the file its publisher released.",
	"engines.install.confirm.check":        "The check at the end uses the GPU. Spork skips it while a model is loaded.",
}

// installWord returns the word of the workbench for a key, with its marks
// filled. The values are the engine name, the version, the repository, the size
// and the minutes, in this order. A word that does not use a value ignores it.
func installWord(key string, engine, version, repo, size, minutes string) string {
	format := installWords[key]
	if !strings.Contains(format, "%") {
		return format
	}
	// The indexed marks use some of the values only. fmt would add the rest
	// to the text, so the values are passed as they are named.
	return fmt.Sprintf(format, engine, version, repo, size, minutes)
}

// checksumKey returns the key of the sentence that says where the checksum of a
// release comes from. A release whose checksum comes from a signed manifest has
// no such sentence, and so does a release without a checksum.
func checksumKey(checksum string) string {
	switch checksum {
	case apitypes.EngineChecksumForge:
		return "engines.release.checksum.forgeDigest"
	case apitypes.EngineChecksumPublisher:
		return "engines.release.checksum.publisher"
	case apitypes.EngineChecksumSigned, "":
		return ""
	}
	return "engines.release.checksum.other"
}

// writeInstallNotice prints the facts that the workbench shows before an
// install of the release, on standard error. The order follows the dialogs of
// the workbench. It reports whether the workbench would ask before this install:
// that is the rule of askInstall in ReleaseAction.tsx. A verified release that
// needs no confirmation prints only the notice of the libraries.
func writeInstallNotice(w io.Writer, e apitypes.Engine, rel apitypes.EngineRelease, all apitypes.EngineReleases) bool {
	name, ver, repo := plain(engineName(e)), plain(rel.Version), plain(all.Repository)
	word := func(key string) string { return installWord(key, name, ver, repo, "", "") }
	facts := all.Install
	asks := facts.NeedsConfirm || !rel.Verified

	var lines []string
	if all.LibrariesLicence != "" {
		key := "engines.release.librariesIncluded"
		if e.ID == "basalt" {
			key = "engines.release.librariesNotice"
		}
		lines = append(lines, installWord(key, name, ver, repo, "", "")+" "+word("engines.release.librariesLicence")+": "+plain(all.LibrariesLicence))
	}
	checksum := checksumKey(rel.Checksum)
	if facts.NeedsConfirm {
		origin := "engines.install.confirm.from"
		if !rel.Verified {
			origin = bodyKey(checksum)
		}
		lines = append(lines, word(origin))
		if checksum != "" {
			lines = append(lines, word(checksum))
		}
		lines = append(lines, confirmFactLines(facts, word, repo, ver, name)...)
	} else if !rel.Verified {
		lines = append(lines, word(bodyKey(checksum)), word("engines.release.confirm.runs"))
		if rel.Signed {
			lines = append(lines, word("engines.release.confirm.signed"))
		}
		if checksum != "" {
			lines = append(lines, word(checksum))
		}
	}
	for _, line := range lines {
		fmt.Fprintln(w, line)
	}
	return asks
}

// bodyKey returns the key of the sentence that says what an unverified release
// is. The sentence about the checksum replaces the plain one when a checksum
// sentence follows.
func bodyKey(checksum string) string {
	if checksum != "" {
		return "engines.release.confirm.bodyChecksum"
	}
	return "engines.release.confirm.body"
}

// confirmFactLines returns the lines that state the download, the disk space,
// the time and the hosts of an install that needs a confirmation. A size or a
// time of 0 is left out, as the workbench leaves it out.
func confirmFactLines(facts apitypes.EngineInstallFacts, word func(string) string, repo, ver, name string) []string {
	var lines []string
	if facts.DownloadBytes > 0 {
		lines = append(lines, installWord("engines.install.confirm.download", name, ver, repo, bytesText(facts.DownloadBytes), ""))
	}
	if facts.DiskBytes > 0 {
		lines = append(lines, installWord("engines.install.confirm.disk", name, ver, repo, bytesText(facts.DiskBytes), ""))
	}
	if facts.Minutes > 0 {
		lines = append(lines, installWord("engines.install.confirm.time", name, ver, repo, "", fmt.Sprint(facts.Minutes)))
	}
	if len(facts.Hosts) > 0 {
		lines = append(lines, word("engines.install.confirm.hosts"))
		for _, h := range facts.Hosts {
			lines = append(lines, "  "+plain(h))
		}
	}
	lines = append(lines, word("engines.install.confirm.thirdParty"))
	if facts.UnpinnedPackages {
		lines = append(lines, word("engines.install.confirm.pinned"))
	}
	return append(lines, word("engines.install.confirm.check"))
}
