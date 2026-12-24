// Command pingen writes the converter pins of Basalt versions as Go source.
//
// The pins name each converter file of Basalt at the commit of the signed release
// file of that version: its repository path, its size and its SHA-256. A maintainer
// runs the command from the repository root. It writes to a temporary file first, and
// moves that file onto pins.go only when the run succeeded, so a failed run does not
// empty pins.go:
//
//	go run ./internal/prep/internal/pingen -pin 0.10.0=<commit> -pin 0.11.0=<commit> > "$TMP/pins.go" \
//	  && cp "$TMP/pins.go" internal/prep/pins.go
//
// The command reads only public HTTPS addresses. It sends no token and no header
// that names a machine or a user. It downloads each file only to hash it; it keeps
// no file and runs none.
//
// It does not check the signature of the release file. The maintainer compares the
// commit with the verified manifest of the installed copy before the first
// conversion. The command stops, and writes nothing, when the release file names
// another commit or another version.
//
// The output replaces the whole file, so give every version that Spork supports.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"go/format"
	"io"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	repo        = "jesdga95/basalt"
	releaseBase = "https://github.com/" + repo + "/releases/download/"
	rawBase     = "https://raw.githubusercontent.com/" + repo + "/"
	apiBase     = "https://api.github.com/repos/" + repo + "/contents/"
	userAgent   = "spork-pingen"
)

// singleFiles are the files of tools/ that the converter imports.
var singleFiles = []string{
	"tools/gguf_reader.py",
	"tools/gguf_writer.py",
	"tools/ggufq.py",
	"tools/model_file.py",
	"tools/tokenizer.py",
}

// flatDirs are the folders whose files the pin takes, without their subfolders.
var flatDirs = []string{"tools/convert", "tools/convert/arch"}

// treeDirs are the folders whose files the pin takes, with every subfolder.
var treeDirs = []string{"data/draft-vocab"}

var (
	versionPattern = regexp.MustCompile(`^[0-9]+(\.[0-9]+)*$`)
	commitPattern  = regexp.MustCompile(`^[0-9a-f]{40}$`)
	safeName       = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
)

type releaseFile struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
}

type listing struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Type string `json:"type"`
	Size int64  `json:"size"`
}

type pinnedFile struct {
	Path   string
	Size   int64
	SHA256 string
}

// skippedFolders are the subfolders of the selected folders that the pin leaves out
// on purpose: test data, and the bytecode cache of a Python run. Any other subfolder
// stops the command, so a new folder of the converter is never left out by accident.
var skippedFolders = []string{"testdata", "__pycache__"}

// httpClient follows a redirect only to https, as the addresses of the pin do.
var httpClient = &http.Client{
	Timeout: 10 * time.Minute,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" {
			return fmt.Errorf("refuse a redirect to the scheme %q", req.URL.Scheme)
		}
		if len(via) >= 10 {
			return fmt.Errorf("stop after %d redirects", len(via))
		}
		return nil
	},
}

// pinRequest names one Basalt version and the commit of its signed release file.
type pinRequest struct{ version, commit string }

// pinRequests are the values of the flag -pin, in the order of the command line.
type pinRequests []pinRequest

// String returns the requests as the command line has them.
func (p *pinRequests) String() string {
	var out []string
	for _, r := range *p {
		out = append(out, "-pin "+r.version+"="+r.commit)
	}
	return strings.Join(out, " ")
}

// Set adds one VERSION=COMMIT.
func (p *pinRequests) Set(s string) error {
	version, commit, _ := strings.Cut(s, "=")
	if !versionPattern.MatchString(version) {
		return fmt.Errorf("version %q must hold digits and dots", version)
	}
	if !commitPattern.MatchString(commit) {
		return fmt.Errorf("commit %q must be 40 lower-case hexadecimal characters", commit)
	}
	for _, r := range *p {
		if r.version == version {
			return fmt.Errorf("version %s is given twice", version)
		}
	}
	*p = append(*p, pinRequest{version: version, commit: commit})
	return nil
}

// checkNoArgs refuses an argument that is not a flag. The flag package stops at the first
// such argument, so a second -pin written without the flag would otherwise be ignored.
func checkNoArgs(args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("argument %q is not a flag: give each version as -pin VERSION=COMMIT", args[0])
	}
	return nil
}

func main() {
	var reqs pinRequests
	flag.Var(&reqs, "pin", "VERSION=COMMIT of a signed release file; repeat it for each version")
	flag.Parse()
	if err := checkNoArgs(flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, "pingen:", err)
		os.Exit(1)
	}
	if len(reqs) == 0 {
		fmt.Fprintln(os.Stderr, "pingen: give at least one -pin VERSION=COMMIT")
		os.Exit(1)
	}
	src, err := generate(reqs)
	if err != nil {
		fmt.Fprintln(os.Stderr, "pingen:", err)
		os.Exit(1)
	}
	if _, err := os.Stdout.Write(src); err != nil {
		fmt.Fprintln(os.Stderr, "pingen: write:", err)
		os.Exit(1)
	}
}

// versionPin is the pin of one Basalt version: its commit and the files of its converter.
type versionPin struct {
	version string
	commit  string
	files   []pinnedFile
}

// generate pins each version that the requests name, and returns the Go source of all
// of them, in the order of the requests.
func generate(reqs pinRequests) ([]byte, error) {
	var pins []versionPin
	for _, r := range reqs {
		pin, err := pinVersion(r)
		if err != nil {
			return nil, err
		}
		pins = append(pins, pin)
	}
	return render(reqs, pins)
}

// pinVersion checks the release file of one version, then lists and hashes its
// converter files.
func pinVersion(r pinRequest) (versionPin, error) {
	var rel releaseFile
	if err := getJSON(releaseBase+"v"+r.version+"/release.json", &rel); err != nil {
		return versionPin{}, fmt.Errorf("read the release file of %s: %w", r.version, err)
	}
	fmt.Fprintf(os.Stderr, "release file: version %s, commit %s\n", rel.Version, rel.Commit)
	fmt.Fprintf(os.Stderr, "given:       version %s, commit %s\n", r.version, r.commit)
	if rel.Version != r.version || rel.Commit != r.commit {
		return versionPin{}, fmt.Errorf("the release file of %s names another version or commit: stop", r.version)
	}

	entries, err := listFiles(r.commit)
	if err != nil {
		return versionPin{}, err
	}
	var files []pinnedFile
	for _, e := range entries {
		pf, err := hashFile(r.commit, e)
		if err != nil {
			return versionPin{}, err
		}
		files = append(files, pf)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	var total int64
	for _, f := range files {
		total += f.Size
	}
	fmt.Fprintf(os.Stderr, "pinned %s: %d files, %d bytes\n", r.version, len(files), total)
	return versionPin{version: r.version, commit: r.commit, files: files}, nil
}

// listFiles returns the files of the pin, in no order.
func listFiles(commit string) ([]listing, error) {
	var out []listing
	for _, dir := range flatDirs {
		items, err := listDir(commit, dir)
		if err != nil {
			return nil, err
		}
		for _, it := range items {
			if it.Type == "dir" {
				// arch is listed by its own entry of flatDirs.
				if dir == "tools/convert" && it.Name == "arch" {
					continue
				}
				if contains(skippedFolders, it.Name) {
					continue
				}
				return nil, fmt.Errorf("%s holds the folder %s, which the selection does not take: add it to the selection or to skippedFolders", dir, it.Name)
			}
			if it.Type != "file" {
				return nil, fmt.Errorf("%s: unexpected entry type %q", it.Path, it.Type)
			}
			if strings.HasPrefix(it.Name, "test_") {
				continue
			}
			out = append(out, it)
		}
	}
	for _, dir := range treeDirs {
		items, err := listTree(commit, dir)
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
	}
	tools, err := listDir(commit, "tools")
	if err != nil {
		return nil, err
	}
	byPath := map[string]listing{}
	for _, it := range tools {
		byPath[it.Path] = it
	}
	for _, p := range singleFiles {
		it, ok := byPath[p]
		if !ok || it.Type != "file" {
			return nil, fmt.Errorf("%s is missing at the commit", p)
		}
		out = append(out, it)
	}
	return out, nil
}

// listTree lists the files of dir and of its subfolders.
func listTree(commit, dir string) ([]listing, error) {
	items, err := listDir(commit, dir)
	if err != nil {
		return nil, err
	}
	var out []listing
	for _, it := range items {
		switch it.Type {
		case "file":
			out = append(out, it)
		case "dir":
			sub, err := listTree(commit, it.Path)
			if err != nil {
				return nil, err
			}
			out = append(out, sub...)
		default:
			return nil, fmt.Errorf("%s: unexpected entry type %q", it.Path, it.Type)
		}
	}
	return out, nil
}

// listDir lists one folder with the contents API at the commit.
func listDir(commit, dir string) ([]listing, error) {
	var items []listing
	if err := getJSON(apiBase+dir+"?ref="+commit, &items); err != nil {
		return nil, fmt.Errorf("list %s: %w", dir, err)
	}
	return items, nil
}

// hashFile downloads one file, counts its bytes and hashes it. The bytes are not
// kept.
func hashFile(commit string, e listing) (pinnedFile, error) {
	if !safeRepoPath(e.Path) {
		return pinnedFile{}, fmt.Errorf("%s: the path is not a plain repository path", e.Path)
	}
	resp, err := get(rawBase + commit + "/" + e.Path)
	if err != nil {
		return pinnedFile{}, fmt.Errorf("download %s: %w", e.Path, err)
	}
	defer resp.Body.Close()
	if e.Size < 0 {
		return pinnedFile{}, fmt.Errorf("%s: the listing gives no size", e.Path)
	}
	h := sha256.New()
	// One byte past the listed size shows a longer body without reading all of it.
	n, err := io.Copy(h, io.LimitReader(resp.Body, e.Size+1))
	if err != nil {
		return pinnedFile{}, fmt.Errorf("download %s: %w", e.Path, err)
	}
	if n != e.Size {
		return pinnedFile{}, fmt.Errorf("%s: %d bytes, the listing says %d", e.Path, n, e.Size)
	}
	return pinnedFile{Path: e.Path, Size: n, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}

// contains reports whether list holds s.
func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// safeRepoPath accepts a relative path with forward slashes and plain names only.
func safeRepoPath(p string) bool {
	if p == "" || strings.HasPrefix(p, "/") || strings.Contains(p, `\`) {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." || part == ".." || !safeName.MatchString(part) {
			return false
		}
	}
	return true
}

// get sends one GET request with the generic User-Agent and no other header.
func get(url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("the server answered %s", resp.Status)
	}
	return resp, nil
}

// getJSON reads one JSON answer into v.
func getJSON(url string, v any) error {
	resp, err := get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// render writes the Go source of the pins of the versions, one map entry for each, in
// the order of the requests.
func render(reqs pinRequests, pins []versionPin) ([]byte, error) {
	var b bytes.Buffer
	fmt.Fprintf(&b, "// Code generated by go run ./internal/prep/internal/pingen %s; DO NOT EDIT.\n\n", reqs.String())
	b.WriteString("package prep\n\n")
	b.WriteString("// DefaultConverterPins returns the converter pins of the Basalt versions that prep\n")
	b.WriteString("// supports. Each file is named by its repository path, with its size and SHA-256.\n")
	b.WriteString("func DefaultConverterPins() map[string]ConverterPin {\n")
	b.WriteString("\treturn map[string]ConverterPin{\n")
	for _, p := range pins {
		fmt.Fprintf(&b, "\t\t%q: {\n", p.version)
		fmt.Fprintf(&b, "\t\t\tVersion: %q,\n", p.version)
		fmt.Fprintf(&b, "\t\t\tCommit:  %q,\n", p.commit)
		b.WriteString("\t\t\tFiles: []PinnedFile{\n")
		for _, f := range p.files {
			fmt.Fprintf(&b, "\t\t\t\t{Path: %q, Size: %d, SHA256: %q},\n", f.Path, f.Size, f.SHA256)
		}
		b.WriteString("\t\t\t},\n\t\t},\n")
	}
	b.WriteString("\t}\n}\n")
	return format.Source(b.Bytes())
}
