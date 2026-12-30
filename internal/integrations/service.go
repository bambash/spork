package integrations

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/gateway"
	"github.com/bambash/spork/internal/store"
)

// PreviewLifetime is how long the token of a preview can apply it.
const PreviewLifetime = 5 * time.Minute

// testTimeout is the time limit of the request of a test.
const testTimeout = 60 * time.Second

// tokenBytes is the number of random bytes in a preview token.
const tokenBytes = 32

// Keys creates and revokes the API keys of the gateway. The daemon's
// gateway host has these methods.
type Keys interface {
	ListKeys(ctx context.Context) ([]apitypes.GatewayKey, error)
	CreateKey(ctx context.Context, req apitypes.GatewayKeyCreateRequest) (apitypes.GatewayKeyCreated, error)
	RevokeKey(ctx context.Context, id string) (apitypes.GatewayKey, error)
}

// Gateway gives the address that clients reach. The daemon's gateway host
// has this method.
type Gateway interface {
	GatewaySettings(ctx context.Context) (apitypes.GatewaySettings, error)
}

// Models lists the instances of the fleet. *fleet.Manager has this method.
type Models interface {
	List() []apitypes.Instance
}

// Deps is what New needs.
type Deps struct {
	// Home is the user's home folder, a full path. The settings files of the
	// tools are under it. Tests pass a temporary folder.
	Home string
	// Layout gives the state folder for the journal.
	Layout config.Layout
	// Tools are the integrations, in the order of the page. Registry gives
	// them.
	Tools   []Tool
	Keys    Keys
	Gateway Gateway
	Models  Models
	// HTTP sends the request of a test. Nil means a client with
	// testTimeout and no proxy.
	HTTP *http.Client
	// LookPath finds a program on the search path. Nil means
	// exec.LookPath. It never runs the program.
	LookPath func(name string) (string, error)
	// Getenv reads the environment. Nil means os.Getenv.
	Getenv func(name string) string
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
	// Rand gives the bytes of the preview tokens. Nil means
	// crypto/rand.Reader.
	Rand io.Reader
	// Logger takes the record of applies and undoes. Nil means
	// slog.Default.
	Logger *slog.Logger
	// ReadOnly refuses Apply, Undo and Test: demo mode.
	ReadOnly bool
}

// Error is an error that a caller can correct. Code is one of the
// apitypes codes of the integration routes.
type Error struct {
	Code    string
	Message string
}

// Error returns the message for people.
func (e *Error) Error() string { return e.Message }

// Service lists, previews, applies, undoes and tests the integrations. It
// is safe for use by many goroutines.
type Service struct {
	home     string
	tools    []Tool
	byID     map[string]Tool
	keys     Keys
	gateway  Gateway
	models   Models
	http     *http.Client
	lookPath func(string) (string, error)
	getenv   func(string) string
	now      func() time.Time
	random   io.Reader
	log      *slog.Logger
	// remove deletes the copy of a settings file. It is os.Remove, and a test
	// replaces it.
	remove   func(path string) error
	readOnly bool
	journal  journal
	// rights reads and restores the access rights of a settings file.
	rights accessRights

	// mu guards previews.
	mu       sync.Mutex
	previews map[string]preview
	// writeMu lets one apply or undo run at a time.
	writeMu sync.Mutex
}

// preview is an open preview.
type preview struct {
	token   string
	expires time.Time
	// before is the SHA-256 of the file at the preview, or "" when the
	// file did not exist.
	before string
	// masked is the new file with the key masked.
	masked []byte
}

// New builds the service. It reads and writes nothing.
func New(deps Deps) (*Service, error) {
	if !filepath.IsAbs(deps.Home) || !filepath.IsAbs(deps.Layout.Home) {
		return nil, fmt.Errorf("build the integrations: the home folder %q and the Spork home %q must be full paths", deps.Home, deps.Layout.Home)
	}
	if deps.Keys == nil || deps.Gateway == nil || deps.Models == nil {
		return nil, errors.New("build the integrations: the keys, the gateway and the models are needed")
	}
	s := &Service{
		home: filepath.Clean(deps.Home), keys: deps.Keys, gateway: deps.Gateway, models: deps.Models,
		http: deps.HTTP, lookPath: deps.LookPath, getenv: deps.Getenv, now: deps.Now, random: deps.Rand,
		log: deps.Logger, readOnly: deps.ReadOnly, journal: journal{layout: deps.Layout},
		rights: systemRights(), byID: make(map[string]Tool), previews: make(map[string]preview),
	}
	if s.http == nil {
		s.http = &http.Client{Timeout: testTimeout, Transport: &http.Transport{Proxy: nil}}
	}
	if s.lookPath == nil {
		s.lookPath = exec.LookPath
	}
	if s.getenv == nil {
		s.getenv = os.Getenv
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.random == nil {
		s.random = rand.Reader
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	s.remove = os.Remove
	for _, t := range deps.Tools {
		if t.ID == "" || t.Title == "" || len(t.File) == 0 || t.Edits == nil || t.TestTarget == nil {
			return nil, fmt.Errorf("build the integrations: the tool %q needs an ID, a title, a file, edits and a test target", t.ID)
		}
		if t.KeyInFile && !launchesWithoutFile(t) {
			return nil, fmt.Errorf("build the integrations: the tool %q writes its key into a file, so it needs a launch without that file", t.ID)
		}
		if _, dup := s.byID[t.ID]; dup {
			return nil, fmt.Errorf("build the integrations: two tools have the ID %q", t.ID)
		}
		s.byID[t.ID] = t
		s.tools = append(s.tools, t)
	}
	return s, nil
}

// view is what Spork knows of one tool now.
type view struct {
	tool    Tool
	path    string
	exists  bool
	content []byte
	state   apitypes.IntegrationState
	reason  string
	entry   journalEntry
	applied bool
	// volume is set only for a tool with its key in the file.
	volume volumeRights
}

func (s *Service) tool(id string) (Tool, error) {
	t, ok := s.byID[id]
	if !ok {
		return Tool{}, &Error{Code: apitypes.CodeIntegrationNotFound, Message: fmt.Sprintf("Spork has no integration with the ID %q.", id)}
	}
	return t, nil
}

// look reads the state of a tool. It changes nothing.
func (s *Service) look(t Tool) (view, error) {
	v := view{tool: t, path: filepath.Join(append([]string{s.home}, t.File...)...)}
	entry, has, err := s.journal.find(t.ID)
	if err != nil {
		return v, err
	}
	v.entry, v.applied = entry, has
	if !has && t.Manual != nil {
		if why := t.Manual(s.home, s.getenv); why != "" {
			v.state, v.reason = apitypes.IntegrationManual, why
			return v, nil
		}
	}
	path, exists, err := resolve(s.home, t.File)
	if err != nil {
		v.state, v.reason = apitypes.IntegrationManual, "Spork does not change this file, because "+refusal(err)+" Copy the settings below by hand."
		return v, nil
	}
	v.path, v.exists = path, exists
	if exists {
		content, err := readLimited(path)
		if err != nil {
			s.log.Debug("an integration cannot read its settings file", "integration", t.ID, "error", causeOf(err))
			v.state, v.reason = apitypes.IntegrationManual, "Spork cannot read the settings file, so it does not change it. Copy the settings below by hand."
			return v, nil
		}
		v.content = content
	}
	if t.KeyInFile {
		v.volume = s.volumeOf(t.ID, path)
	}
	if has {
		if exists && digest(v.content) == entry.Written {
			v.state = apitypes.IntegrationApplied
		} else {
			v.state, v.reason = apitypes.IntegrationChanged,
				"The settings file changed after Spork wrote it, so Undo does not put the old file back. Preview shows a new change."
			if v.volume == rightsAbsent {
				// Preview refuses this volume, so the reason says why.
				v.reason = noRightsText + keyRemedy(t)
			}
		}
		return v, nil
	}
	if !s.found(t) {
		v.state, v.reason = apitypes.IntegrationNotFound,
			fmt.Sprintf("Spork did not find %s on this machine. Install it, or copy the settings below by hand.", t.Title)
		return v, nil
	}
	if v.volume == rightsAbsent {
		v.state, v.reason = apitypes.IntegrationManual, noRightsText+keyRemedy(t)
		return v, nil
	}
	// A trial edit with placeholder values shows whether the editors can
	// change every table and key of the tool in this file. The context length
	// is set, so the trial also writes the key that a real edit writes.
	if _, err := applyEdits(t.Format, v.content, t.Edits(Settings{Key: SnippetKey, Model: SnippetModel, ContextLength: 1})); err != nil {
		s.log.Debug("an integration cannot edit its settings file", "integration", t.ID, "error", causeOf(err))
		v.state, v.reason = apitypes.IntegrationManual, cannotChange(err)
		return v, nil
	}
	v.state = apitypes.IntegrationReady
	return v, nil
}

// cannotChange is the text of a refusal. err comes from the editors: it names
// a line where it can, and holds no text of the file (D1662).
func cannotChange(err error) string {
	return fmt.Sprintf("Spork cannot change this file: %v. Copy the settings below by hand.", err)
}

// found reports whether the tool is on this machine: its program on the
// search path, or its folder under the home folder. It runs no program.
func (s *Service) found(t Tool) bool {
	if t.Program != "" {
		if _, err := s.lookPath(t.Program); err == nil {
			return true
		}
	}
	if len(t.Dir) > 0 {
		info, err := os.Lstat(filepath.Join(append([]string{s.home}, t.Dir...)...))
		return err == nil && info.IsDir()
	}
	return false
}

// settings returns the values to write. key is the key text to use. With
// needModel, no loaded model is an *Error with the code
// integration_no_model; otherwise the model is SnippetModel.
func (s *Service) settings(ctx context.Context, key string, needModel bool) (Settings, error) {
	gw, err := s.gateway.GatewaySettings(ctx)
	if err != nil {
		return Settings{}, fmt.Errorf("read the gateway settings: %w", err)
	}
	out := Settings{Key: key, Model: SnippetModel}
	if len(gw.ClientURLs) > 0 {
		out.Origin = strings.TrimSuffix(gw.ClientURLs[0], "/v1")
	}
	if in, ok := s.loaded(""); ok {
		out.Model, out.ContextLength = servedName(in), in.ContextLength
	} else if needModel {
		return Settings{}, &Error{Code: apitypes.CodeIntegrationNoModel,
			Message: "No model is loaded, so Spork has no model name to write. Load a model on the Models page, then preview again."}
	}
	if needModel && out.Origin == "" {
		return Settings{}, &Error{Code: apitypes.CodeIntegrationCannotApply,
			Message: "The gateway is not listening, so Spork has no address to write. Start Spork again."}
	}
	return out, nil
}

// loaded returns the newest ready instance; with a name, the newest ready
// instance that serves that name or that model.
func (s *Service) loaded(name string) (apitypes.Instance, bool) {
	for _, in := range s.models.List() {
		if in.State != apitypes.InstanceReady {
			continue
		}
		if name == "" || in.ServedName == name || in.Model == name {
			return in, true
		}
	}
	return apitypes.Instance{}, false
}

// servedName is the name under which the gateway serves an instance.
func servedName(in apitypes.Instance) string {
	if in.ServedName != "" {
		return in.ServedName
	}
	return in.Model
}

// snippet returns the settings for a copy by hand: the edits made to an
// empty file, with the placeholder key.
func (s *Service) snippet(t Tool, set Settings) string {
	set.Key = SnippetKey
	doc, err := applyEdits(t.Format, nil, t.Edits(set))
	if err != nil {
		return ""
	}
	return string(doc)
}

// wire returns the integration as the API shows it.
func (s *Service) wire(v view, set Settings) apitypes.Integration {
	t := v.tool
	out := apitypes.Integration{
		ID: t.ID, Title: t.Title, State: v.state, Reason: v.reason,
		File:    apitypes.IntegrationFile{Path: v.path, Exists: v.exists, Format: string(t.Format)},
		DocsURL: t.DocsURL, DocsChecked: t.Checked, Snippet: s.snippet(t, set),
		KeyInFile: t.KeyInFile, KeyVariable: t.KeyVar,
	}
	if t.LaunchEnv != nil {
		out.LaunchCommand = "spork launch " + t.ID
	}
	if v.applied {
		at := v.entry.AppliedAt
		out.AppliedAt = &at
		out.KeyName, out.Backup = v.entry.KeyName, v.entry.Backup
	}
	return out
}

// List returns every integration with its state. It changes nothing.
func (s *Service) List(ctx context.Context) (apitypes.IntegrationList, error) {
	set, err := s.settings(ctx, SnippetKey, false)
	if err != nil {
		return apitypes.IntegrationList{}, err
	}
	out := apitypes.IntegrationList{Integrations: make([]apitypes.Integration, 0, len(s.tools)), GatewayURL: set.Origin, ReadOnly: s.readOnly}
	for _, t := range s.tools {
		v, err := s.look(t)
		if err != nil {
			return apitypes.IntegrationList{}, err
		}
		out.Integrations = append(out.Integrations, s.wire(v, set))
	}
	return out, nil
}

// Preview returns the settings that Apply would write, as a diff that shows
// no other text of the file, and a token for Apply. A new preview replaces
// the token of the one before. Preview changes nothing.
func (s *Service) Preview(ctx context.Context, id string) (apitypes.IntegrationPreview, error) {
	t, err := s.tool(id)
	if err != nil {
		return apitypes.IntegrationPreview{}, err
	}
	v, err := s.look(t)
	if err != nil {
		return apitypes.IntegrationPreview{}, err
	}
	switch v.state {
	case apitypes.IntegrationReady, apitypes.IntegrationChanged:
	case apitypes.IntegrationApplied:
		return apitypes.IntegrationPreview{}, &Error{Code: apitypes.CodeIntegrationApplied,
			Message: fmt.Sprintf("%s is set up already. Undo the change first to set it up again.", t.Title)}
	default:
		return apitypes.IntegrationPreview{}, &Error{Code: apitypes.CodeIntegrationCannotApply, Message: v.reason}
	}
	if v.volume == rightsAbsent {
		return apitypes.IntegrationPreview{}, noRights(t)
	}
	set, err := s.settings(ctx, MaskedKey, true)
	if err != nil {
		return apitypes.IntegrationPreview{}, err
	}
	masked, err := applyEdits(t.Format, v.content, t.Edits(set))
	if err != nil {
		return apitypes.IntegrationPreview{}, &Error{Code: apitypes.CodeIntegrationCannotApply,
			Message: cannotChange(err)}
	}
	diff, err := previewDiff(v.path, t.Format, v.content, v.exists, t.Edits(set))
	if err != nil {
		return apitypes.IntegrationPreview{}, fmt.Errorf("make the preview of %s: %w", t.Title, err)
	}
	raw := make([]byte, tokenBytes)
	if _, err := io.ReadFull(s.random, raw); err != nil {
		return apitypes.IntegrationPreview{}, fmt.Errorf("make the token of a preview: %w", err)
	}
	token := hex.EncodeToString(raw)
	expires := s.now().Add(PreviewLifetime)
	before := ""
	if v.exists {
		before = digest(v.content)
	}
	s.mu.Lock()
	s.previews[id] = preview{token: token, expires: expires, before: before, masked: masked}
	s.mu.Unlock()
	return apitypes.IntegrationPreview{
		Integration: s.wire(v, set), Diff: diff,
		Notes: s.notes(ctx, v), Token: token, ExpiresAt: expires.UTC(),
	}, nil
}

// notes returns the sentences that the preview shows.
func (s *Service) notes(ctx context.Context, v view) []string {
	t := v.tool
	out := []string{}
	if t.Note != "" {
		out = append(out, t.Note)
	}
	if v.exists {
		out = append(out, "The preview shows only the settings that Spork writes. The rest of the file stays as it is. A value that Spork replaces shows as ********.")
		out = append(out, "Spork keeps a copy of the file beside it before the change. Undo puts the copy back while the file still holds what Spork wrote.")
	} else {
		out = append(out, "The file does not exist yet. Spork creates it, and Undo removes it.")
	}
	if t.KeyInFile {
		out = append(out, fmt.Sprintf("Apply creates an API key named %q and writes it into the file. The preview shows it masked. Undo revokes it.", t.Title))
		if keys, err := s.keys.ListKeys(ctx); err == nil && len(keys) == 0 {
			out = append(out, "This is the first API key of the gateway. From then on every program that calls the gateway needs a key.")
		}
		switch {
		case v.volume != rightsKept:
			out = append(out, checkFirstNote)
		case v.exists:
			out = append(out, onlyYouNote)
		}
	}
	return out
}

// takeToken checks the token of a preview and ends it.
func (s *Service) takeToken(id, token string) (preview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.previews[id]
	if !ok || token == "" || subtle.ConstantTimeCompare([]byte(p.token), []byte(token)) != 1 {
		return preview{}, &Error{Code: apitypes.CodeIntegrationTokenInvalid,
			Message: "The token does not belong to the last preview of this integration. Preview the change again, then apply it with the new token."}
	}
	delete(s.previews, id)
	if !s.now().Before(p.expires) {
		return preview{}, &Error{Code: apitypes.CodeIntegrationTokenInvalid,
			Message: fmt.Sprintf("The preview is older than %s. Preview the change again.", PreviewLifetime)}
	}
	return p, nil
}

// staleError says that the inputs of a preview changed.
func staleError() error {
	return &Error{Code: apitypes.CodeIntegrationTokenInvalid,
		Message: "The file, the gateway address or the loaded model changed after the preview. Preview the change again."}
}

// readOnlyError refuses a change in demo mode.
func readOnlyError() error {
	return &Error{Code: apitypes.CodeIntegrationReadOnly,
		Message: "Spork runs in demo mode, so it changes no file of another program and sends no test."}
}

// Apply makes the change of the last preview. The token must be the token
// of that preview, not older than PreviewLifetime, and the file and the
// inputs must give exactly the previewed text. Apply copies the file beside
// itself, creates the API key of the tool, writes the file in one step and
// records it in the journal. When a step fails, the steps before it are
// undone: the file is put back, the key revoked, the copy removed. For a tool
// with its key in the file, Apply first proves that a file in that folder can
// be owner only. Without the proof it creates no key, and the answer is
// integration_cannot_apply.
func (s *Service) Apply(ctx context.Context, id, token string) (apitypes.IntegrationResult, error) {
	t, err := s.tool(id)
	if err != nil {
		return apitypes.IntegrationResult{}, err
	}
	if s.readOnly {
		return apitypes.IntegrationResult{}, readOnlyError()
	}
	p, err := s.takeToken(id, token)
	if err != nil {
		return apitypes.IntegrationResult{}, err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	v, err := s.look(t)
	if err != nil {
		return apitypes.IntegrationResult{}, err
	}
	if v.volume == rightsAbsent {
		return apitypes.IntegrationResult{}, noRights(t)
	}
	if v.state != apitypes.IntegrationReady && v.state != apitypes.IntegrationChanged {
		return apitypes.IntegrationResult{}, staleError()
	}
	before := ""
	if v.exists {
		before = digest(v.content)
	}
	if before != p.before {
		return apitypes.IntegrationResult{}, staleError()
	}
	set, err := s.settings(ctx, MaskedKey, true)
	if err != nil {
		return apitypes.IntegrationResult{}, err
	}
	masked, err := applyEdits(t.Format, v.content, t.Edits(set))
	if err != nil || !bytes.Equal(masked, p.masked) {
		return apitypes.IntegrationResult{}, staleError()
	}

	// A link is refused before anything changes, so a refused apply removes
	// no leftover.
	if _, _, err := resolve(s.home, t.File); err != nil {
		return apitypes.IntegrationResult{}, &Error{Code: apitypes.CodeIntegrationCannotApply, Message: "Spork does not change this file, because " + refusal(err)}
	}
	s.removeLeftovers(id, v.path)
	rights, known := "", true
	if v.exists {
		rights, known = s.recordRights(id, v.path)
	}

	// undo holds the steps that put things back, run in reverse on a
	// failure.
	var undo []func()
	// copyKept is the sentence for a copy that a failed apply could not
	// remove. The copy holds the content of the settings file, so the answer
	// says where it is.
	copyKept := ""
	fail := func(err error) error {
		for i := len(undo) - 1; i >= 0; i-- {
			undo[i]()
		}
		if copyKept == "" {
			return err
		}
		var known *Error
		if errors.As(err, &known) {
			return &Error{Code: known.Code, Message: known.Message + " " + copyKept}
		}
		// An error without a code gets a fixed message from the API, which
		// could not name the copy. The cause goes to the log, and the answer
		// gets a code and the sentence.
		s.log.WarnContext(ctx, "an integration could not be applied, and the copy of its settings file stays", "integration", id, "error", causeOf(err))
		why := "The daemon log has the cause."
		var unread *store.NotReadError
		if errors.As(err, &unread) {
			// The answer for a file that cannot be read names the file. This answer takes its place, so it names the file too.
			why = fmt.Sprintf("Spork cannot read its file %s. Another program may hold the file. Wait a minute, then set up %s again.", unread.File, t.Title)
		}
		return &Error{Code: apitypes.CodeIntegrationCannotApply,
			Message: fmt.Sprintf("Spork could not set up %s. %s %s", t.Title, why, copyKept)}
	}
	dirs, err := ensureDirs(s.home, t.File)
	if err != nil {
		return apitypes.IntegrationResult{}, fail(s.copyFailure(t, err))
	}
	undo = append(undo, func() { removeDirs(dirs) })
	backup := ""
	if v.exists {
		if backup, err = s.writeBackup(v.path, v.content); err != nil {
			return apitypes.IntegrationResult{}, fail(s.copyFailure(t, err))
		}
		undo = append(undo, func() { copyKept = s.removeCopy(id, backup) })
	}
	if t.KeyInFile {
		if err := s.proveOwnerOnly(t, v.path, backup); err != nil {
			return apitypes.IntegrationResult{}, fail(err)
		}
	}
	entry := journalEntry{Integration: id, Path: v.path, Backup: backup, Created: !v.exists,
		CreatedDirs: dirs, AppliedAt: s.now().UTC()}
	if t.KeyInFile {
		// A file with a key is owner only until undo. A second apply keeps
		// the rights that Undo may give back: the first record, or what both
		// records give.
		entry.Access = rights
		if v.applied && v.entry.Access != "" {
			entry.Access = s.undoRecord(id, v.path, v.entry.Access, rights, known)
		}
	}
	written := masked
	if t.KeyInFile {
		created, err := s.keys.CreateKey(ctx, apitypes.GatewayKeyCreateRequest{Name: t.Title, Scope: apitypes.GatewayScopeInferenceModels})
		if err != nil {
			return apitypes.IntegrationResult{}, fail(fmt.Errorf("create the API key of %s: %w", t.Title, err))
		}
		entry.KeyID, entry.KeyName = created.Key.ID, created.Key.Name
		undo = append(undo, func() { s.revoke(context.WithoutCancel(ctx), created.Key.ID, created.Key.Name) })
		set.Key = created.Value
		written, err = applyEdits(t.Format, v.content, t.Edits(set))
		if err != nil {
			return apitypes.IntegrationResult{}, fail(fmt.Errorf("make the settings of %s: %w", t.Title, err))
		}
		if !bytes.Equal(bytes.ReplaceAll(written, []byte(created.Value), []byte(MaskedKey)), masked) {
			return apitypes.IntegrationResult{}, fail(fmt.Errorf("make the settings of %s: the text with the key differs from the preview", t.Title))
		}
	}
	if err := store.WriteSecretFile(v.path, written); err != nil {
		return apitypes.IntegrationResult{}, fail(fmt.Errorf("write %s: %w", v.path, err))
	}
	undo = append(undo, func() { s.putBack(v, rights) })
	lost := ""
	if !t.KeyInFile && v.exists {
		lost = s.restoreRights(id, v.path, rights, written)
	}
	entry.Written = digest(written)
	if err := s.journal.put(entry); err != nil {
		return apitypes.IntegrationResult{}, fail(fmt.Errorf("record %s in the integrations journal: %w", t.Title, err))
	}
	notes := []string{}
	if v.exists && !known {
		notes = append(notes, s.closedNote(id, v.path, rightsLost))
	}
	if lost != "" {
		notes = append(notes, lost)
	}
	if v.applied && v.entry.KeyID != "" {
		if n := s.revoke(ctx, v.entry.KeyID, v.entry.KeyName); n != "" {
			notes = append(notes, n)
		}
	}
	if v.applied && v.entry.Backup != "" {
		notes = append(notes, fmt.Sprintf("The copy from the earlier setup stays at %s.", v.entry.Backup))
	}
	s.log.InfoContext(ctx, "an integration was applied", "integration", id, "key", entry.KeyID)
	return s.result(ctx, t, notes)
}

// result returns the answer of an apply or an undo.
func (s *Service) result(ctx context.Context, t Tool, notes []string) (apitypes.IntegrationResult, error) {
	v, err := s.look(t)
	if err != nil {
		return apitypes.IntegrationResult{}, err
	}
	set, err := s.settings(ctx, SnippetKey, false)
	if err != nil {
		return apitypes.IntegrationResult{}, err
	}
	return apitypes.IntegrationResult{Integration: s.wire(v, set), Notes: notes}, nil
}

// writeBackup writes the copy of a file beside it and returns its path.
func (s *Service) writeBackup(path string, content []byte) (string, error) {
	base := path + ".spork-backup-" + s.now().UTC().Format("20060102T150405Z")
	name := base
	for n := 2; ; n++ {
		_, err := os.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			break
		}
		if err != nil {
			// Without this return, an error that stays would never end the loop.
			return "", fmt.Errorf("look for a free name for the copy: %w", err)
		}
		name = fmt.Sprintf("%s-%d", base, n)
	}
	// The settings of the user can hold a key of another service.
	if err := store.WriteSecretFile(name, content); err != nil {
		return "", fmt.Errorf("write the copy %s: %w", name, err)
	}
	return name, nil
}

// removeCopy removes the copy of a settings file that Spork made before a
// change. The copy holds the content of the file, which can hold a key. When
// the copy cannot be removed, the log gets a line without its path, and
// removeCopy returns a sentence for the person that names the copy. It
// returns "" when the copy is gone.
func (s *Service) removeCopy(id, backup string) string {
	err := s.remove(backup)
	if err == nil || errors.Is(err, os.ErrNotExist) {
		return ""
	}
	s.log.Warn("an integration could not remove the copy of its settings file, so the copy stays", "integration", id, "error", causeOf(err))
	return fmt.Sprintf("Spork could not delete its copy of the old file. The copy stays at %s, and it holds the old content of the file.", backup)
}

// putBack puts the file of a view back as it was: its old content, or no
// file.
func (s *Service) putBack(v view, rights string) {
	var err error
	if v.exists {
		if err = store.WriteSecretFile(v.path, v.content); err == nil {
			_ = s.restoreRights(v.tool.ID, v.path, rights, v.content)
		}
	} else {
		err = os.Remove(v.path)
	}
	if err != nil {
		s.log.Warn("an integration could not put its file back after a failed apply", "integration", v.tool.ID, "error", causeOf(err))
	}
}

// revoke revokes a key. A key that is gone already is fine. It returns a
// sentence for the user when the revoke failed, or "".
func (s *Service) revoke(ctx context.Context, id, name string) string {
	_, err := s.keys.RevokeKey(ctx, id)
	var ge *gateway.Error
	if err == nil || (errors.As(err, &ge) && ge.Code == gateway.CodeKeyNotFound) {
		return ""
	}
	s.log.WarnContext(ctx, "an integration could not revoke its API key", "key", id, "error", causeOf(err))
	return fmt.Sprintf("Spork could not revoke the API key %q. Revoke it on the Settings page.", name)
}

// Undo puts back the file from before the apply, and revokes the key of
// the apply. It refuses when the file changed after Spork wrote it.
func (s *Service) Undo(ctx context.Context, id string) (apitypes.IntegrationResult, error) {
	t, err := s.tool(id)
	if err != nil {
		return apitypes.IntegrationResult{}, err
	}
	if s.readOnly {
		return apitypes.IntegrationResult{}, readOnlyError()
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	entry, has, err := s.journal.find(id)
	if err != nil {
		return apitypes.IntegrationResult{}, err
	}
	if !has {
		return apitypes.IntegrationResult{}, &Error{Code: apitypes.CodeIntegrationNotApplied,
			Message: fmt.Sprintf("Spork has not set up %s, so there is nothing to undo.", t.Title)}
	}
	path, exists, err := resolve(s.home, t.File)
	if err != nil {
		return apitypes.IntegrationResult{}, &Error{Code: apitypes.CodeIntegrationFileChanged, Message: "Spork does not undo, because " + refusal(err)}
	}
	var content []byte
	if exists {
		if content, err = readLimited(path); err != nil {
			return apitypes.IntegrationResult{}, err
		}
	}
	if !exists || digest(content) != entry.Written {
		msg := fmt.Sprintf("The file %s changed after Spork wrote it, so Spork does not put the old file back.", path)
		if entry.Backup != "" {
			msg += fmt.Sprintf(" The copy from before Spork's change is at %s.", entry.Backup)
		}
		return apitypes.IntegrationResult{}, &Error{Code: apitypes.CodeIntegrationFileChanged, Message: msg}
	}
	s.removeLeftovers(id, path)
	lost, kept := "", ""
	if entry.Created {
		if err := os.Remove(path); err != nil {
			return apitypes.IntegrationResult{}, fmt.Errorf("remove %s: %w", path, err)
		}
		removeDirs(entry.CreatedDirs)
	} else {
		old, err := os.ReadFile(entry.Backup)
		if err != nil {
			return apitypes.IntegrationResult{}, fmt.Errorf("read the copy %s: %w", entry.Backup, err)
		}
		// The record is chosen before the write. undoRecord reads the rights
		// that the file has now, and the write makes the file owner only.
		now, known := s.recordRights(id, path)
		record := s.undoRecord(id, path, entry.Access, now, known)
		keyed := holdsKey(t, old)
		if err := store.WriteSecretFile(path, old); err != nil {
			return apitypes.IntegrationResult{}, fmt.Errorf("put back %s: %w", path, err)
		}
		switch {
		case keyed:
			// The copy may hold a key that Apply wrote. The file stays owner
			// only whatever the record says.
			lost = s.restoreRights(id, path, ownerOnlyRecord, old)
		case !known || now == "":
			// Spork cannot say who can open the file that it wrote.
			lost = rightsNotKnown
		default:
			lost = s.restoreRights(id, path, record, old)
		}
		kept = s.removeCopy(id, entry.Backup)
	}
	notes := []string{}
	if lost != "" {
		notes = append(notes, lost)
	}
	if kept != "" {
		notes = append(notes, kept)
	}
	if entry.KeyID != "" {
		if n := s.revoke(ctx, entry.KeyID, entry.KeyName); n != "" {
			notes = append(notes, n)
		}
	}
	if err := s.journal.remove(id); err != nil {
		return apitypes.IntegrationResult{}, fmt.Errorf("remove %s from the integrations journal: %w", t.Title, err)
	}
	s.log.InfoContext(ctx, "an integration was undone", "integration", id, "key", entry.KeyID)
	return s.result(ctx, t, notes)
}

// Test sends one small request through the gateway with the settings in
// the file, as the tool would. A request that fails is an answer with OK
// false. Test changes no file. A tool that reads its key from the
// environment gets a key for this one request, revoked right after; while
// no key exists, none is needed.
func (s *Service) Test(ctx context.Context, id string) (apitypes.IntegrationTestResult, error) {
	t, err := s.tool(id)
	if err != nil {
		return apitypes.IntegrationTestResult{}, err
	}
	if s.readOnly {
		return apitypes.IntegrationTestResult{}, readOnlyError()
	}
	v, err := s.look(t)
	if err != nil {
		return apitypes.IntegrationTestResult{}, err
	}
	if v.state != apitypes.IntegrationApplied {
		return apitypes.IntegrationTestResult{}, &Error{Code: apitypes.CodeIntegrationNotApplied,
			Message: fmt.Sprintf("Spork has not set up %s. Apply the change first, then test it.", t.Title)}
	}
	target, err := t.TestTarget(v.content)
	if err != nil {
		return apitypes.IntegrationTestResult{}, fmt.Errorf("read the settings of %s: %w", t.Title, err)
	}
	if _, ok := s.loaded(target.Model); !ok {
		return apitypes.IntegrationTestResult{Model: target.Model,
			Message: fmt.Sprintf("The model %s is not loaded. Load it on the Models page, then test again.", target.Model)}, nil
	}
	key := target.Key
	if key == "" {
		keys, err := s.keys.ListKeys(ctx)
		if err != nil {
			return apitypes.IntegrationTestResult{}, fmt.Errorf("list the API keys: %w", err)
		}
		if len(keys) > 0 {
			created, err := s.keys.CreateKey(ctx, apitypes.GatewayKeyCreateRequest{Name: t.Title + " test", Scope: apitypes.GatewayScopeInference})
			if err != nil {
				return apitypes.IntegrationTestResult{}, fmt.Errorf("create a key for the test: %w", err)
			}
			key = created.Value
			defer s.revoke(context.WithoutCancel(ctx), created.Key.ID, created.Key.Name)
		}
	}
	return s.send(ctx, t.TestAPI, target.Origin, target.Model, key), nil
}

// send sends the request of a test and reads the answer.
func (s *Service) send(ctx context.Context, api API, origin, model, key string) apitypes.IntegrationTestResult {
	ctx, cancel := context.WithTimeout(ctx, testTimeout)
	defer cancel()
	out := apitypes.IntegrationTestResult{Model: model}
	question := []map[string]string{{"role": "user", "content": "Say OK."}}
	path, body := "/v1/chat/completions", map[string]any{"model": model, "max_tokens": 1, "messages": question}
	switch api {
	case APIAnthropicMessages:
		path, body = "/v1/messages", map[string]any{"model": model, "max_tokens": 1, "messages": question}
	case APIOpenAIResponses:
		path, body = "/v1/responses", map[string]any{"model": model, "input": "Say OK.", "max_output_tokens": 16}
	}
	raw, err := json.Marshal(body)
	if err != nil {
		out.Message = "Spork could not build the test request."
		return out
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+path, bytes.NewReader(raw))
	if err != nil {
		out.Message = "The gateway address in the settings file is not a valid address."
		return out
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if api == APIAnthropicMessages {
		req.Header.Set("anthropic-version", "2023-06-01")
	}
	start := s.now()
	resp, err := s.http.Do(req)
	if err != nil {
		out.Message = scrub("The gateway did not answer: "+err.Error(), key)
		return out
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	out.Status, out.Seconds = resp.StatusCode, s.now().Sub(start).Seconds()
	if resp.StatusCode == http.StatusOK {
		out.OK = true
		out.Message = fmt.Sprintf("The gateway answered with the model %s.", model)
		return out
	}
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	msg := ""
	if json.Unmarshal(data, &e) == nil {
		msg = e.Error.Message
	}
	if msg == "" {
		msg = http.StatusText(resp.StatusCode)
	}
	if len(msg) > 300 {
		msg = msg[:300]
	}
	out.Message = scrub(fmt.Sprintf("The gateway answered with the status %d: %s", resp.StatusCode, msg), key)
	return out
}

// scrub masks a key in a text.
func scrub(text, key string) string {
	if key == "" {
		return text
	}
	return strings.ReplaceAll(text, key, MaskedKey)
}

// digest is the SHA-256 of b in hex.
func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// holdsKey reports whether content may hold a gateway key that Apply wrote. It
// is true when the key field of the tool has any value, including an empty
// text, null or a reference, or when the content has the prefix of a gateway
// key anywhere. Content that cannot be parsed counts as holding a key. A key
// that is in another field and has no such prefix is not seen.
func holdsKey(t Tool, content []byte) bool {
	if bytes.Contains(content, []byte(gateway.KeyPrefix)) {
		return true
	}
	if !t.KeyInFile {
		return false
	}
	if checkFormat(t.Format, content) != nil {
		return true
	}
	for _, e := range t.Edits(Settings{Key: MaskedKey, Model: SnippetModel}) {
		if !strings.Contains(e.Value, MaskedKey) {
			continue
		}
		var found bool
		switch t.Format {
		case FormatJSON, FormatJSONC:
			_, found = getJSON(content, e.Path)
		case FormatTOML:
			_, found = getTOML(content, e.Table, e.Path[0])
		case FormatYAML:
			_, found = getYAML(content, e.Path)
		}
		if found {
			return true
		}
	}
	return false
}
