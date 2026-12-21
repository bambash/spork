package prep

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/fetch"
)

const (
	// defaultConverterBase is the public repository of Basalt. The files of a pin
	// are read from it at the pinned commit.
	defaultConverterBase = "https://raw.githubusercontent.com/jesdga95/basalt"

	// converterScript is the converter, relative to the version folder.
	converterScript = "tools/convert/convert.py"

	// stagingPrefix starts the name of a folder that holds a download before it
	// replaces the version folder. A leftover folder with this prefix is removed
	// at the start of the next call.
	stagingPrefix = ".staging-"
)

var (
	versionPattern    = regexp.MustCompile(`^[0-9]+(\.[0-9]+)*$`)
	commitPattern     = regexp.MustCompile(`^[0-9a-f]{40}$`)
	sha256Pattern     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	windowsDevicePart = regexp.MustCompile(`^(CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])$`)
)

// PinnedFile is one file of the converter of a Basalt version.
type PinnedFile struct {
	// Path is the path of the file in the repository of Basalt. It is relative,
	// with forward slashes.
	Path string
	// Size is the size of the file in bytes.
	Size int64
	// SHA256 is the SHA-256 of the file as lower-case hexadecimal text.
	SHA256 string
}

// ConverterPin names the converter files of one Basalt version.
type ConverterPin struct {
	// Version is the Basalt version. It is also the name of the folder.
	Version string
	// Commit is the commit of the repository of Basalt that holds the files.
	Commit string
	// Files are the files of the converter.
	Files []PinnedFile
}

// PinnedOptions configures PinnedConverters.
type PinnedOptions struct {
	// Dir is the absolute folder of the converters. Each version has a folder
	// in it, named by the version.
	Dir string
	// Pins are the converter pins by Basalt version. Nil means
	// DefaultConverterPins.
	Pins map[string]ConverterPin
	// BaseURL is the address of the repository, without a trailing slash. It
	// must use https. Empty means the public repository of Basalt.
	BaseURL string
	// Download gets one file. Nil means a fetch.Client with its defaults.
	Download func(ctx context.Context, req fetch.DownloadRequest) (fetch.DownloadResult, error)
	// Logger gets the log records. Nil drops them.
	Logger *slog.Logger
	// Sleep waits between two tries of a removal or a rename. Nil means time.Sleep.
	Sleep func(time.Duration)
	// Remove removes a folder tree. Nil means os.RemoveAll.
	Remove func(path string) error
	// Rename moves a folder. Nil means os.Rename.
	Rename func(oldpath, newpath string) error
}

// PinnedConverters makes the converter of a Basalt version ready from the pinned
// files of the public repository of Basalt. It runs no file: it downloads and
// hashes them only. A PinnedConverters serves one Ensure at a time.
type PinnedConverters struct {
	dir      string
	base     string
	pins     map[string]ConverterPin
	download func(ctx context.Context, req fetch.DownloadRequest) (fetch.DownloadResult, error)
	log      *slog.Logger
	sleep    func(time.Duration)
	remove   func(path string) error
	rename   func(oldpath, newpath string) error
	mu       sync.Mutex
}

// NewPinnedConverters checks the pins and returns the converters. It refuses a
// pin whose path is not a plain relative path, whose version is not digits and
// dots, whose commit or hash is malformed, or whose files repeat a path.
func NewPinnedConverters(opts PinnedOptions) (*PinnedConverters, error) {
	if !filepath.IsAbs(opts.Dir) {
		return nil, errors.New("prep: the converter folder must be absolute")
	}
	src := opts.Pins
	if src == nil {
		src = DefaultConverterPins()
	}
	pins := make(map[string]ConverterPin, len(src))
	for key, pin := range src {
		if err := checkPin(key, pin); err != nil {
			return nil, fmt.Errorf("prep: converter pin %q: %w", key, err)
		}
		pins[key] = copyPin(pin)
	}
	base := opts.BaseURL
	if base == "" {
		base = defaultConverterBase
	}
	base = strings.TrimSuffix(base, "/")
	if !strings.HasPrefix(base, "https://") {
		return nil, errors.New("prep: the converter source must use https")
	}
	download := opts.Download
	if download == nil {
		download = fetch.New(fetch.Options{Logger: opts.Logger}).Download
	}
	sleep, remove, rename := opts.Sleep, opts.Remove, opts.Rename
	if sleep == nil {
		sleep = time.Sleep
	}
	if remove == nil {
		remove = os.RemoveAll
	}
	if rename == nil {
		rename = os.Rename
	}
	return &PinnedConverters{
		dir:      opts.Dir,
		base:     base,
		pins:     pins,
		download: download,
		log:      logger(opts.Logger),
		sleep:    sleep,
		remove:   remove,
		rename:   rename,
	}, nil
}

// checkPin refuses a pin that the rest of the package cannot use safely.
func checkPin(key string, pin ConverterPin) error {
	switch {
	case !versionPattern.MatchString(key) || len(key) > 64:
		return fmt.Errorf("the version %q must hold digits and dots", key)
	case pin.Version != key:
		return fmt.Errorf("the pin says version %q", pin.Version)
	case !commitPattern.MatchString(pin.Commit):
		return errors.New("the commit must be 40 lower-case hexadecimal characters")
	case len(pin.Files) == 0:
		return errors.New("the pin holds no file")
	}
	seen := make(map[string]bool, len(pin.Files))
	for _, f := range pin.Files {
		if err := checkPinPath(f.Path); err != nil {
			return fmt.Errorf("file %q: %w", f.Path, err)
		}
		folded := strings.ToLower(f.Path)
		if seen[folded] {
			return fmt.Errorf("file %q is named twice", f.Path)
		}
		seen[folded] = true
		if f.Size <= 0 {
			return fmt.Errorf("file %q has no size", f.Path)
		}
		if !sha256Pattern.MatchString(f.SHA256) {
			return fmt.Errorf("file %q has no SHA-256", f.Path)
		}
	}
	// A file cannot also be the folder of another pinned file.
	for _, f := range pin.Files {
		parts := strings.Split(strings.ToLower(f.Path), "/")
		for i := 1; i < len(parts); i++ {
			if seen[strings.Join(parts[:i], "/")] {
				return fmt.Errorf("file %q is also a folder of another file", f.Path)
			}
		}
	}
	return nil
}

// pinElement is the set of characters that a name of a pinned file may hold. The
// generator emits names of this set only.
var pinElement = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// checkPinPath accepts a relative path with forward slashes whose elements are
// plain names on Windows and elsewhere.
func checkPinPath(p string) error {
	switch {
	case p == "":
		return errors.New("the path is empty")
	case strings.HasPrefix(p, "/"):
		return errors.New("the path is absolute")
	case strings.ContainsAny(p, `\:`):
		return errors.New("the path holds a backslash or a colon")
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return errors.New("the path holds a control character")
		}
	}
	for _, el := range strings.Split(p, "/") {
		switch {
		case el == "":
			return errors.New("the path holds an empty element")
		case el == "." || el == "..":
			return errors.New("the path holds a . or .. element")
		case el[0] == ' ' || el[0] == '.' || el[len(el)-1] == ' ' || el[len(el)-1] == '.':
			return errors.New("an element starts or ends with a space or a dot")
		case !pinElement.MatchString(el):
			return errors.New("an element holds a character other than A-Z, a-z, 0-9, dot, underscore and hyphen")
		case windowsDevicePart.MatchString(strings.ToUpper(strings.SplitN(el, ".", 2)[0])):
			return errors.New("an element is a Windows device name")
		}
	}
	return nil
}

// copyPin returns a pin with its own list of files.
func copyPin(pin ConverterPin) ConverterPin {
	pin.Files = append([]PinnedFile(nil), pin.Files...)
	return pin
}

// State says whether the converter of the version is on disk, or needs a download,
// or is not supported. It reads the folder and sends no request. It does not hash
// the files: Ensure does that before each use.
func (p *PinnedConverters) State(version string, e Engine) string {
	pin, ok := p.pinFor(version, e)
	if !ok {
		return apitypes.PrepConverterNotSupported
	}
	ready, err := checkTree(context.Background(), p.versionDir(pin), pin, false)
	if err == nil && ready {
		return apitypes.PrepConverterReady
	}
	return apitypes.PrepConverterDownload
}

// Ensure returns the converter of the version. It hashes every file of the version
// folder first. When a file is missing, changed or extra, or the folder is not
// plain, it downloads every file into a staging folder beside the version folder,
// checks each one, and then replaces the version folder with the staging folder.
// onBytes gets the bytes downloaded so far and the sum of the pinned sizes.
func (p *PinnedConverters) Ensure(ctx context.Context, version string, e Engine, onBytes func(done, total int64)) (Converter, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	pin, ok := p.pinFor(version, e)
	if !ok {
		return Converter{}, &Error{
			Code:    apitypes.PrepFailureConverterMissing,
			Message: "Spork has no converter for this version of Basalt.",
			Detail:  map[string]any{"version": version},
		}
	}
	if err := p.prepareDir(); err != nil {
		return Converter{}, err
	}
	p.removeStaging()
	target := p.versionDir(pin)
	// A link or a junction at the version folder is refused before any request.
	if err := plainDir(target); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Converter{}, p.downloadFailed("check the version folder", err)
	}
	ready, err := checkTree(ctx, target, pin, true)
	if ctx.Err() != nil {
		return Converter{}, fmt.Errorf("check the converter: %w", ctx.Err())
	}
	if err != nil {
		// A folder that cannot be read is replaced below: removeOldVersion
		// refuses a link, and the download then fails with its code.
		p.log.Warn("check the converter folder", "error", err)
		ready = false
	}
	if !ready {
		if err := p.fetchInto(ctx, pin, target, onBytes); err != nil {
			return Converter{}, err
		}
	}
	return Converter{
		Script:  filepath.Join(target, filepath.FromSlash(converterScript)),
		Version: pin.Version,
		Commit:  pin.Commit,
	}, nil
}

// pinFor returns the pin of the version. A fork of Basalt, and a version without a
// pin, have none.
func (p *PinnedConverters) pinFor(version string, e Engine) (ConverterPin, bool) {
	if !e.Default {
		return ConverterPin{}, false
	}
	pin, ok := p.pins[version]
	return pin, ok
}

// versionDir returns the folder of the version. The version is a key of the pins,
// so it holds digits and dots only.
func (p *PinnedConverters) versionDir(pin ConverterPin) string {
	return filepath.Join(p.dir, pin.Version)
}

// prepareDir makes the converter folder when it is missing. It refuses a folder
// that is a link or another reparse point.
func (p *PinnedConverters) prepareDir() error {
	err := plainDir(p.dir)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, fs.ErrNotExist):
		if err := os.MkdirAll(p.dir, 0o700); err != nil {
			return p.downloadFailed("make the converter folder", err)
		}
		return nil
	default:
		return p.downloadFailed("check the converter folder", err)
	}
}

// removeStaging removes the staging folders that an earlier call left. A link with
// the prefix is not removed.
func (p *PinnedConverters) removeStaging() {
	entries, err := os.ReadDir(p.dir)
	if err != nil {
		return
	}
	for _, en := range entries {
		if !strings.HasPrefix(en.Name(), stagingPrefix) {
			continue
		}
		full := filepath.Join(p.dir, en.Name())
		if plainDir(full) != nil {
			continue
		}
		if err := os.RemoveAll(full); err != nil {
			p.log.Warn("remove a leftover converter folder", "error", err)
		}
	}
}

// fetchInto downloads every file of the pin into a staging folder, and then puts the
// staging folder in place of target. The staging folder is removed on every failure.
func (p *PinnedConverters) fetchInto(ctx context.Context, pin ConverterPin, target string, onBytes func(done, total int64)) error {
	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return p.downloadFailed("make a staging folder name", err)
	}
	staging := filepath.Join(p.dir, stagingPrefix+hex.EncodeToString(suffix[:]))
	if err := os.Mkdir(staging, 0o700); err != nil {
		return p.downloadFailed("make the staging folder", err)
	}
	placed := false
	defer func() {
		if !placed {
			if err := os.RemoveAll(staging); err != nil {
				p.log.Warn("remove the staging folder", "error", err)
			}
		}
	}()

	var total int64
	for _, f := range pin.Files {
		total += f.Size
	}
	var completed atomic.Int64
	for _, f := range pin.Files {
		dest := filepath.Join(staging, filepath.FromSlash(f.Path))
		if !insideDir(staging, dest) {
			return p.downloadFailed("place a file", errors.New("the path leaves the staging folder"))
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
			return p.downloadFailed("make a folder of the converter", err)
		}
		_, err := p.download(ctx, fetch.DownloadRequest{
			URL:    p.base + "/" + pin.Commit + "/" + f.Path,
			Dest:   dest,
			SHA256: f.SHA256,
			Size:   f.Size,
			Progress: func(n, _ int64) {
				if onBytes != nil {
					onBytes(completed.Load()+n, total)
				}
			},
		})
		if err != nil {
			if ctx.Err() != nil {
				return fmt.Errorf("download %s: %w", f.Path, ctx.Err())
			}
			var hm *fetch.HashMismatchError
			var sm *fetch.SizeMismatchError
			var tl *fetch.TooLargeError
			if errors.As(err, &hm) || errors.As(err, &sm) || errors.As(err, &tl) {
				p.log.Warn("a converter file does not match its pin", "file", f.Path, "error", err)
				return &Error{
					Code:    apitypes.PrepFailureConverterVerify,
					Message: "A file of the converter did not match its hash.",
				}
			}
			p.log.Warn("download a converter file", "file", f.Path, "error", err)
			return p.downloadFailed("download a converter file", err)
		}
		completed.Add(f.Size)
	}

	if err := plainDir(staging); err != nil {
		return p.downloadFailed("check the staging folder", err)
	}
	// Only a staging folder that passes the same check as the version folder is
	// swapped in. A file that a download left behind makes it fail here.
	staged, err := checkTree(ctx, staging, pin, true)
	if ctx.Err() != nil {
		return fmt.Errorf("check the staging folder: %w", ctx.Err())
	}
	if err != nil || !staged {
		p.log.Warn("the staging folder does not match the pin", "error", err)
		return &Error{
			Code:    apitypes.PrepFailureConverterVerify,
			Message: "The downloaded converter did not match its pin, so Spork did not use it.",
		}
	}
	if err := p.removeVersion(target); err != nil {
		p.log.Warn("remove the old converter folder", "error", err)
		return &Error{
			Code:    apitypes.PrepFailureConverterDownload,
			Message: "Spork could not remove the old converter folder. The old folder is kept as it was.",
		}
	}
	if err := p.retry(func() error { return p.rename(staging, target) }); err != nil {
		p.log.Warn("put the converter in place", "error", err)
		return &Error{
			Code:    apitypes.PrepFailureConverterDownload,
			Message: "Spork could not put the converter in its folder. The old converter folder was removed, so the next prep downloads it again.",
		}
	}
	placed = true
	return nil
}

// retry calls op until it succeeds. It makes at most removeTries tries, and waits
// removeWait between two tries, as the work folders of a job do. A held file is
// often free after a moment.
func (p *PinnedConverters) retry(op func() error) error {
	var err error
	for i := 0; i < removeTries; i++ {
		if err = op(); err == nil {
			return nil
		}
		if i < removeTries-1 {
			p.sleep(removeWait)
		}
	}
	return err
}

// insideDir reports whether path is a file below dir. Both must be absolute.
func insideDir(dir, path string) bool {
	if !filepath.IsAbs(dir) || !filepath.IsAbs(path) {
		return false
	}
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != "." && filepath.IsLocal(rel)
}

// removeVersion removes the version folder, with retries. It removes nothing that is
// not a real folder.
func (p *PinnedConverters) removeVersion(target string) error {
	if _, err := os.Lstat(target); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err := plainDir(target); err != nil {
		return err
	}
	return p.retry(func() error { return p.remove(target) })
}

// downloadFailed returns the error of a download step. The cause goes to the log
// only, because it can hold a path.
func (p *PinnedConverters) downloadFailed(step string, cause error) *Error {
	p.log.Warn("converter step failed", "step", step, "error", cause)
	return &Error{
		Code:    apitypes.PrepFailureConverterDownload,
		Message: "Spork could not download the converter.",
	}
}

// checkTree reports whether dir holds exactly the files of the pin, each with its
// size and, when hash is set, its SHA-256. A link, a file that the pin does not
// name, and a folder that the pin does not need, make it not ready. A missing
// folder is not ready and not an error. The error is set when ctx ends, or when
// the folder cannot be read or is not a plain folder.
func checkTree(ctx context.Context, dir string, pin ConverterPin, hash bool) (bool, error) {
	if err := plainDir(dir); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	want := make(map[string]PinnedFile, len(pin.Files))
	folders := map[string]bool{}
	for _, f := range pin.Files {
		want[f.Path] = f
		for d := path.Dir(f.Path); d != "." && d != "/"; d = path.Dir(d) {
			folders[d] = true
		}
	}
	found := 0
	ok := true
	err := filepath.WalkDir(dir, func(full string, d fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if walkErr != nil {
			ok = false
			return fs.SkipAll
		}
		if full == dir {
			return nil
		}
		rel, err := filepath.Rel(dir, full)
		if err != nil {
			ok = false
			return fs.SkipAll
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if d.Type() != fs.ModeDir || !folders[rel] {
				ok = false
				return fs.SkipAll
			}
			return nil
		}
		f, named := want[rel]
		if !named || d.Type() != 0 {
			ok = false
			return fs.SkipAll
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() != f.Size {
			ok = false
			return fs.SkipAll
		}
		if hash {
			sum, err := fetch.HashFile(ctx, full)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil || sum != f.SHA256 {
				ok = false
				return fs.SkipAll
			}
		}
		found++
		return nil
	})
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err != nil {
		return false, err
	}
	return ok && found == len(pin.Files), nil
}
