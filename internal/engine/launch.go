package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"net"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// KeyFileName is the name of the file that holds the engine key, in the
// instance folder, for an engine that takes its key from a file.
const KeyFileName = "engine.key"

// Limits on the engine key. A key shorter than the minimum could also be
// an ordinary argument, and masking it would mask that argument too.
const (
	minKeyLen = 16
	maxKeyLen = 512
)

// Machine is the snapshot of the machine facts that a plan can depend on.
type Machine struct {
	// GPUShareMiB is the memory that the firmware gives to the GPU, in MiB,
	// or 0 when it is not known. A setting that is relative to the share is
	// resolved from it, so a recipe survives a change of the share.
	GPUShareMiB int64 `json:"gpu_share_mib"`
}

// LaunchRequest is everything an adapter needs to plan the start of one
// engine process for one model.
//
// A request holds the key and the environment of the Spork process. It
// leaves both out when it is printed, logged or written as JSON.
//
// Never embed a LaunchRequest in another struct. The outer struct gets the
// methods Format and LogValue of the request. It then prints and logs as the
// request alone, and its own fields do not show. Give the request a named
// field.
type LaunchRequest struct {
	// Installation is the copy of the engine to start.
	Installation Installation `json:"installation"`
	// Capabilities is what that copy can do, as the adapter read it.
	Capabilities Capabilities `json:"capabilities"`
	// Model is the model to serve.
	Model ModelRef `json:"model"`
	// ModelFolders are the folders of the models that the library lists. A
	// path option must name one of them or a folder inside one (PathWithin).
	ModelFolders []string `json:"model_folders,omitempty"`
	// Options are the option values of the recipe. A value is a scalar.
	Options Options `json:"options"`
	// Env is the environment of the recipe.
	Env map[string]string `json:"env,omitempty"`
	// BaseEnv is the environment of the Spork process, as os.Environ
	// returns it. The adapter keeps only an allow-list of it (BuildEnv).
	// It is part of the request so that a plan depends on nothing else.
	BaseEnv []string `json:"-"`
	// Host and Port are where the engine listens. The host is 127.0.0.1 or
	// ::1 (IsLoopbackHost).
	Host string `json:"host"`
	Port int    `json:"port"`
	// Key is the key that the engine asks of its callers.
	Key Secret `json:"-"`
	// InstanceDir is the folder of this start. It is the only place where
	// the adapter may put files.
	InstanceDir string `json:"instance_dir"`
	// Machine holds the machine facts for settings that depend on them.
	Machine Machine `json:"machine"`
}

// String returns a short description that holds no key and no environment.
func (r LaunchRequest) String() string {
	return fmt.Sprintf("launch of %q with %s %s on %s", r.Model.Name,
		r.Installation.Engine, r.Installation.Version, net.JoinHostPort(r.Host, strconv.Itoa(r.Port)))
}

// Format prints the short description for every verb. Without it, a verb
// that fmt does not pass to String would print the fields, and with them
// the environment of the Spork process.
func (r LaunchRequest) Format(f fmt.State, _ rune) {
	fmt.Fprint(f, r.String())
}

// LogValue keeps the key and the environment out of a structured log. It
// gives the names of the options and not their values.
func (r LaunchRequest) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("engine", string(r.Installation.Engine)),
		slog.String("version", r.Installation.Version),
		slog.String("model", r.Model.Name),
		slog.String("host", r.Host),
		slog.Int("port", r.Port),
		slog.Any("options", r.Options.Keys()),
	)
}

// StopRule says how to stop an engine cleanly. It is data, so the fleet can
// store it with the instance and use it after a restart of the daemon.
//
// A stop first asks the engine to end. The request goes to the process group
// of the engine's first process, so every process of the engine that stayed
// in the group gets it. After the grace time, every process of the tree that
// still runs is ended. With no grace time the tree is ended at once.
//
// The rule is a struct, so that a way of asking can be added to it and the
// shape of a plan stays the same.
type StopRule struct {
	// Grace is how long to wait after the request.
	Grace time.Duration `json:"grace"`
}

// KeyDelivery says how an engine gets its key. A key is never an argument,
// because every user of the machine can read a command line.
type KeyDelivery string

// The ways to deliver a key.
const (
	// KeyByEnv puts the key in a variable of the environment.
	KeyByEnv KeyDelivery = "env"
	// KeyByFile puts the key in a file that only the user can read, and
	// gives the engine the path.
	KeyByFile KeyDelivery = "file"
)

// PlanFile is a file to write before the start. Its text is in Content or in
// Secret: a file has exactly one of the two. A file with no text is refused,
// because an empty key file would start an engine with no key.
type PlanFile struct {
	// Path is inside the instance folder.
	Path string `json:"path"`
	// Content is the text of a file that holds no secret.
	Content string `json:"content,omitempty"`
	// Secret is the text of a file that holds a secret, in place of Content.
	// The whole text counts as the secret. A file therefore masks its text
	// by itself when it is printed, logged or written as JSON, also when it
	// is taken out of its plan.
	//
	// A file that was read back from JSON holds a masked secret. It cannot
	// be written (WriteFiles).
	Secret Secret `json:"secret,omitzero"`
	// Mode holds the permission bits. A file with a secret has 0600. A
	// zero mode is written as 0600. The user can always write the file, so
	// that the next start can replace it.
	Mode fs.FileMode `json:"mode"`
}

// text returns what WriteFiles writes to the file.
func (f PlanFile) text() string {
	if !f.Secret.IsZero() {
		return f.Secret.Reveal()
	}
	return f.Content
}

// LaunchPlan is the exact start of one engine process.
//
// A plan holds secrets: the key is in the environment or in a file. The plan
// masks them when it is printed, logged or written as JSON, so a plan cannot
// leak by accident. The start itself reads the fields.
//
// The masking belongs to the plan as a whole. Env taken alone is not masked:
// it is a list of plain texts, and with KeyByEnv one of them holds the key.
// Never print or log plan.Env. Show the plan, or MaskSecrets(plan).Env. The
// other parts are safe when they are taken alone: no argument holds a secret,
// and Files and Secrets hold their secrets as Secret values.
//
// Store a plan as JSON only. Another encoder reads the fields one by one: it
// would write Env as it is, and a plan that it reads back is not marked as a
// masked copy.
//
// A plan that MaskSecrets returns, and a plan that was read back from JSON,
// is a masked copy. It is for reading only. Its secrets are masked and
// reveal nothing, and with KeyByEnv its environment holds the mask in the
// place of the key, as plain text. An engine that started from it would have
// the mask as its key, and every user of the machine knows the mask.
//
// A masked copy therefore knows what it is (IsMasked), and every copy of
// the value knows it too. WriteFiles and CheckPlan refuse a masked copy,
// whatever its fields hold. Always call WriteFiles before a start, also for
// a plan with no files: that call stops the start of a masked copy. The
// fleet saves the fields that it needs after a restart, such as the stop
// rule, and not the plan. It never starts an engine from a plan that it read
// back.
//
// Keep a plan in an exported field. The fmt package cannot call the methods
// of a value that it reaches through an unexported field.
//
// Never embed a LaunchPlan in another struct. The outer struct gets the
// methods Format, MarshalJSON and UnmarshalJSON of the plan. It then prints,
// encodes and decodes as the plan alone: its own fields do not show and are
// not read. Give the plan a named field.
type LaunchPlan struct {
	// Executable is the program to start.
	Executable string `json:"executable"`
	// Args are the arguments. No argument holds a secret.
	Args []string `json:"args"`
	// ManagedArgs is the number of arguments at the end of Args that Spork
	// owns: the listener, the key file, the switches an engine needs behind
	// the gateway. No option can follow them.
	ManagedArgs int `json:"managed_args"`
	// Env is the complete environment, as "NAME=value" entries. The process
	// gets nothing else. With KeyByEnv one entry holds the key as plain
	// text, so Env taken alone must never be shown.
	Env []string `json:"env"`
	// Dir is the working directory.
	Dir string `json:"dir"`
	// Files are written before the start, with WriteFiles.
	Files []PlanFile `json:"files,omitempty"`
	// KeyDelivery says how the engine gets its key.
	KeyDelivery KeyDelivery `json:"key_delivery"`
	// Secrets are the texts to mask when the plan is shown. The engine key
	// is always one of them.
	Secrets []Secret `json:"-"`
	// ReadyTimeout is how long a load may take. The adapter owns it,
	// because a manager that gives up before the engine's own timeout kills
	// a healthy load.
	ReadyTimeout time.Duration `json:"ready_timeout"`
	// Stop says how to stop the process.
	Stop StopRule `json:"stop"`

	// masked is true for a masked copy of a plan. Only MaskSecrets and
	// UnmarshalJSON set it, and nothing clears it. It is a field, so an
	// assignment copies it with the rest of the plan.
	masked bool
}

// IsMasked reports whether the plan is a masked copy: MaskSecrets returned
// it, or it was read back from JSON. A masked copy is for reading only.
// WriteFiles and CheckPlan refuse it. A plan that Engine.Plan returns must
// not be a masked copy, and the contract test checks that.
func (p LaunchPlan) IsMasked() bool { return p.masked }

// String returns the command line with every secret masked.
func (p LaunchPlan) String() string { return CommandLine(p) }

// Format prints the masked command line for every verb. Without it, a verb
// that fmt does not pass to String would print the fields, and with them
// the key.
func (p LaunchPlan) Format(f fmt.State, _ rune) {
	fmt.Fprint(f, CommandLine(p))
}

// LogValue keeps the secrets of a plan out of a structured log.
func (p LaunchPlan) LogValue() slog.Value {
	masked := MaskSecrets(p)
	return slog.GroupValue(
		slog.String("command", CommandLine(masked)),
		slog.String("dir", masked.Dir),
		slog.Int("files", len(masked.Files)),
		slog.Duration("ready_timeout", masked.ReadyTimeout),
	)
}

// MarshalJSON writes the plan with every secret masked.
func (p LaunchPlan) MarshalJSON() ([]byte, error) {
	// The local type has the fields of a plan and none of its methods.
	type fields LaunchPlan
	data, err := json.Marshal(fields(MaskSecrets(p)))
	if err != nil {
		return nil, fmt.Errorf("write a launch plan: %w", err)
	}
	return data, nil
}

// UnmarshalJSON reads a plan back from JSON. The JSON of a plan is its
// masked form, so the plan that was read is a masked copy (IsMasked): it is
// for reading only, and WriteFiles and CheckPlan refuse it.
//
// The plan holds what the JSON holds and nothing of what it held before, so
// no secret stays in a plan that was read over another one. A JSON that
// cannot be read changes nothing. A null changes nothing either, as it does
// for every other type.
func (p *LaunchPlan) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return nil
	}
	// The local type has the fields of a plan and none of its methods, so
	// every field is read in the usual way.
	type plan LaunchPlan
	var read plan
	if err := json.Unmarshal(data, &read); err != nil {
		return fmt.Errorf("read a launch plan: %w", err)
	}
	*p = LaunchPlan(read)
	p.masked = true
	return nil
}

// maskedKey says why a masked key is refused.
const maskedKey = "the engine key is masked: a masked secret stands for a key that is not here, and reveals nothing. Use the key itself"

// maskedCopy says why a plan with a masked secret is refused.
const maskedCopy = "a masked copy of a plan is for reading only and cannot be started"

// maskedPlan says why a masked copy of a plan is refused.
const maskedPlan = "the plan is a masked copy, made by MaskSecrets or read back from JSON: " + maskedCopy + ". Build the plan again with Plan"

// maskHint follows a message about the mask as a plain text of a plan. The
// mask gets there in two ways, and the message cannot know which one it was.
const maskHint = "A masked copy of a plan cannot be started, and the print of a secret is not the secret"

// KeyFile returns the file that delivers the key to an engine that reads it
// from a file. Add it to LaunchPlan.Files and pass its path to the engine.
// The file holds the key and nothing else.
//
// KeyFile applies the test of CheckRequest to the key. It refuses the zero
// secret, a masked secret, and a text that is not a plain token, such as a
// key with a blank or with a line end. An adapter that calls KeyFile alone
// therefore cannot make a key file that holds no key, or one that an engine
// reads as another text than Spork sends.
//
// The key file lives as long as the instance, because an engine may read it
// again at any time. The fleet removes it when the instance has stopped.
func KeyFile(instanceDir string, key Secret) (PlanFile, error) {
	if problem := keyProblem(key); problem != "" {
		return PlanFile{}, NewError(CodeRequestInvalid, "key", "%s", problem)
	}
	return PlanFile{
		Path:   filepath.Join(instanceDir, KeyFileName),
		Secret: key,
		Mode:   0o600,
	}, nil
}

// WriteFiles writes the files of the plan. Always call it before a start,
// also for a plan with no files: it is the call that refuses a masked copy
// of a plan, and such a copy can hold the mask in its environment and have
// no file at all. It writes nothing when it refuses the plan or one file.
// It refuses:
//
//   - a masked copy of a plan (IsMasked), which MaskSecrets returned or
//     which was read back from JSON: it is for reading only, and an engine
//     that started from it would have the mask as its key;
//   - a file outside the instance folder, so a defect in an adapter cannot
//     overwrite a file of the user;
//   - a file with a masked secret, because it holds no key;
//   - a file whose whole text is the mask, because it comes from the print
//     of a secret, and an engine would start with the mask as its key;
//   - a file with no text, because an empty key file would start an engine
//     with no key;
//   - a file with a plain content and a secret content.
//
// In a plan that is not a masked copy, a mask inside a longer plain content
// and a mask in the environment are not seen here. CheckPlan sees them.
//
// The files stay for as long as the instance runs. The fleet removes them,
// the key file included, when the instance has stopped.
//
// The permission bits keep other users out on systems that honour them. On
// Windows they have no effect: there the file is protected by the access
// list it inherits, so the instance folder must be inside the user's own
// profile, as the Spork home directory is.
func (p LaunchPlan) WriteFiles(instanceDir string) error {
	if p.masked {
		return NewError(CodePlanInvalid, "", maskedPlan)
	}
	for _, f := range p.Files {
		switch {
		case !insideDir(instanceDir, f.Path):
			return NewError(CodePlanInvalid, "files", "the plan writes a file outside the instance folder")
		case f.Secret.IsMasked():
			return NewError(CodePlanInvalid, "files", "a file of the plan holds a masked secret: %s", maskedCopy)
		case f.Content != "" && !f.Secret.IsZero():
			return NewError(CodePlanInvalid, "files", "a file of the plan has a plain content and a secret content")
		case f.Content == "" && f.Secret.IsZero():
			return NewError(CodePlanInvalid, "files", "a file of the plan has no text")
		case isMaskAlone(f.text()):
			return NewError(CodePlanInvalid, "files", "a file of the plan holds the mask as its whole text. %s", maskHint)
		}
	}
	for _, f := range p.Files {
		if err := writeFile(f); err != nil {
			return fmt.Errorf("write %s: %w", filepath.Base(f.Path), err)
		}
	}
	return nil
}

// isMaskAlone reports whether the text of a file is the mask and nothing
// else but blanks. Such a text is the print of a secret, with or without a
// line end. No file of an engine has it for another reason.
func isMaskAlone(text string) bool {
	return strings.TrimSpace(text) == Mask
}

// writeFile writes through a temporary file in the same folder. A reader
// never sees half a file, and a file that existed with wider permissions
// does not keep them.
func writeFile(f PlanFile) error {
	dir := filepath.Dir(f.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".spork-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	mode := f.Mode.Perm()
	if mode == 0 {
		mode = 0o600
	}
	// Windows turns a mode without the write bit into the read-only mark,
	// and then refuses to replace the file.
	mode |= 0o200
	_, err = tmp.WriteString(f.text())
	if err == nil {
		err = tmp.Chmod(mode)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(name, f.Path)
	}
	if err != nil {
		_ = os.Remove(name)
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

// CheckRequest applies the rules that hold for every engine to a launch
// request. An adapter calls it first in Plan, with itself as e. It reports
// every problem.
//
// The rules: the installation belongs to the engine and names a program.
// The engine serves the format of the model. The host is 127.0.0.1 or ::1
// and the port is real. The key is a plain token and is not masked. The
// instance folder is an absolute path. Every option has a plain name and a
// plain scalar value, is not managed, is not refused, is an option that the
// build accepts, and fits the schema. No switch is set together with the
// option that turns it off. Every variable of the recipe has a plain name
// and a plain value.
func CheckRequest(e Engine, req LaunchRequest) error {
	var found problems
	bad := func(key, format string, args ...any) {
		found.add(CodeRequestInvalid, NewError(CodeRequestInvalid, key, format, args...))
	}

	if req.Installation.Engine != e.ID() {
		bad("installation", "the installation belongs to the engine %q, not to %q", req.Installation.Engine, e.ID())
	}
	// A relative path would be looked up in the search path or in the
	// working directory, and could start another program.
	if !filepath.IsAbs(req.Installation.Executable) || unsafeText(req.Installation.Executable) != "" {
		bad("installation", "the installation does not name its program by a plain absolute path")
	}

	if !slices.Contains(e.Formats(), req.Model.Format) {
		found.add(CodeFormatUnsupported, NewError(CodeFormatUnsupported, "model",
			"%s cannot serve a model of the format %q", e.Name(), req.Model.Format))
	}
	if !isServedName(req.Model.Name) {
		bad("model", "the served name %s is not a plain name", shown(req.Model.Name))
	}
	paths := []string{req.Model.Path}
	for _, f := range req.Model.Extra {
		paths = append(paths, f.Path)
	}
	for _, p := range paths {
		// A relative path would depend on the working directory, and one
		// that starts with a dash would read as an option.
		if p != "" && (!filepath.IsAbs(p) || unsafeText(p) != "") {
			bad("model", "a file of the model has a path that is not a plain absolute path")
			break
		}
	}

	if !IsLoopbackHost(req.Host) {
		bad("host", "the host %s is not 127.0.0.1 or ::1: an engine listens on loopback only", shown(req.Host))
	}
	if req.Port < 1 || req.Port > 65535 {
		bad("port", "the port %d is not between 1 and 65535", req.Port)
	}
	if problem := keyProblem(req.Key); problem != "" {
		bad("key", "%s", problem)
	}
	if !filepath.IsAbs(req.InstanceDir) || unsafeText(req.InstanceDir) != "" {
		bad("instance_dir", "the instance folder must be a plain absolute path")
	}

	found.add(CodeRequestInvalid, CheckOptions(req.Options, OptionRules{
		Managed: e.ManagedKeys(),
		Refused: e.RefusedKeys(),
		Allowed: req.Capabilities.Options,
		Schema:  e.Schema(req.Capabilities),
	}))
	for _, name := range slices.Sorted(maps.Keys(req.Env)) {
		found.add(CodeEnvInvalid, CheckEnvName(name))
		if reason := unsafeText(req.Env[name]); reason != "" {
			found.add(CodeEnvInvalid, NewError(CodeEnvInvalid, name, "the value of environment variable %q %s", name, reason))
		}
	}
	return found.err()
}

// IsLoopbackHost reports whether host is an address that an engine may
// listen on: 127.0.0.1 or ::1, in exactly this spelling.
//
// Spork gives the text to the engine as the address to bind. Every other
// spelling of a loopback address is refused, "::ffff:127.0.0.1" and
// "127.0.0.2" included, because an engine may read it in another way than
// Spork does.
func IsLoopbackHost(host string) bool {
	return host == "127.0.0.1" || host == "::1"
}

// isServedName reports whether a served name is safe as one argument and as
// a "model" value: it starts with a letter or a digit and holds only
// letters, digits and the marks that model names use.
func isServedName(name string) bool {
	if name == "" || len(name) > 128 {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case i > 0 && strings.IndexByte("._:/@+-", c) >= 0:
		default:
			return false
		}
	}
	return true
}

// keyProblem returns why a secret cannot be the key of an engine, or an
// empty text. CheckRequest, CheckPlan and KeyFile apply this one test. The
// message never holds the text of the secret.
func keyProblem(key Secret) string {
	switch {
	case key.IsMasked():
		return maskedKey
	case key.IsZero():
		return "there is no engine key"
	case !isKeyToken(key.Reveal()):
		return fmt.Sprintf("the engine key must have %d to %d characters out of letters, digits and -._~+/=", minKeyLen, maxKeyLen)
	}
	return ""
}

// isKeyToken reports whether a key can travel in an HTTP header, in the
// environment and in a file with no escaping.
func isKeyToken(key string) bool {
	if len(key) < minKeyLen || len(key) > maxKeyLen {
		return false
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.IndexByte("-._~+/=", c) >= 0:
		default:
			return false
		}
	}
	return true
}

// CheckPlan checks a plan against the rules that hold for every engine. An
// adapter calls it last in Plan. The fleet calls it again before every
// start, so a defect in an adapter stops the start and does not put a key
// in a process list. CheckPlan reports every problem, and no message holds
// an argument or a secret.
//
// A masked copy of a plan (LaunchPlan.IsMasked) is refused first, and
// nothing else of it is checked: its other faults follow from the masking.
//
// The rules: the host and the port are among the managed arguments at the
// end. No argument holds a secret. The key travels the way the plan says,
// and only that way. A file with a secret holds it in PlanFile.Secret and
// has no permission for other users. Every file is inside the instance
// folder and has a text. The environment is well formed. The plan has a
// readiness timeout, and the grace time of its stop rule is not negative.
//
// No secret of the plan is masked, and no file has the mask as its whole
// text: the key itself must be where the plan says that it travels.
//
// The request must hold its key, as a plain token. A request with no key,
// with a masked key or with a key that is not a token is refused with the
// code of a request (CodeRequestInvalid). With no key, the place of the key
// in the plan is not checked.
func CheckPlan(req LaunchRequest, plan LaunchPlan) error {
	if plan.masked {
		return NewError(CodePlanInvalid, "", maskedPlan)
	}
	var found problems
	bad := func(key, format string, args ...any) {
		found.add(CodePlanInvalid, NewError(CodePlanInvalid, key, format, args...))
	}

	// A relative path would be looked up in the search path or in the
	// working directory, and could start another program.
	if !filepath.IsAbs(plan.Executable) {
		bad("executable", "the plan does not name the program by an absolute path")
	}
	if !filepath.IsAbs(plan.Dir) {
		bad("dir", "the plan does not name the working directory by an absolute path")
	}

	if plan.ManagedArgs < 0 || plan.ManagedArgs > len(plan.Args) {
		bad("managed_args", "the plan counts %d managed arguments and has %d arguments", plan.ManagedArgs, len(plan.Args))
	} else {
		tail := plan.Args[len(plan.Args)-plan.ManagedArgs:]
		port := strconv.Itoa(req.Port)
		together := slices.Contains(tail, net.JoinHostPort(req.Host, port))
		apart := slices.Contains(tail, req.Host) && slices.Contains(tail, port)
		if !together && !apart {
			bad("args", "the host and the port are not among the managed arguments at the end, so an option could move the listener")
		}
	}

	key := req.Key.Reveal()
	if problem := keyProblem(req.Key); problem != "" {
		found.add(CodeRequestInvalid, NewError(CodeRequestInvalid, "key", "%s", problem))
	}
	secrets := make([]string, 0, len(plan.Secrets)+1)
	for i, s := range plan.Secrets {
		if s.IsMasked() {
			bad("secrets", "secret %d of the plan is masked: %s", i+1, maskedCopy)
		}
		// The zero secret and a masked secret have no text to look for.
		if text := s.Reveal(); text != "" {
			secrets = append(secrets, text)
		}
	}
	if key != "" && !slices.Contains(secrets, key) {
		bad("secrets", "the plan does not list the engine key as a secret")
		secrets = append(secrets, key)
	}
	holdsSecret := func(text string) bool {
		return slices.ContainsFunc(secrets, func(s string) bool { return strings.Contains(text, s) })
	}
	for i, arg := range plan.Args {
		if holdsSecret(arg) {
			bad("args", "argument %d holds a secret: every user of the machine can read a command line", i+1)
		}
	}
	if holdsSecret(plan.Executable) || holdsSecret(plan.Dir) {
		bad("args", "the program path or the working directory holds a secret")
	}

	keyInEnv := key != "" && slices.ContainsFunc(plan.Env, func(entry string) bool { return strings.Contains(entry, key) })
	keyInFile := key != "" && slices.ContainsFunc(plan.Files, func(f PlanFile) bool { return strings.Contains(f.text(), key) })
	// A request with no key is reported above. It says nothing about where
	// the key of the plan is, so a missing key is not reported as well.
	known := key != ""
	switch plan.KeyDelivery {
	case KeyByEnv:
		holdsMask := func(entry string) bool { return strings.Contains(entry, Mask) }
		switch {
		case keyInEnv || !known:
		case slices.ContainsFunc(plan.Env, holdsMask):
			bad("key_delivery", "the plan says that the key travels in the environment: no variable holds the key, and a variable holds the mask. %s", maskHint)
		default:
			bad("key_delivery", "the plan says that the key travels in the environment, and no variable holds it")
		}
		if keyInFile {
			bad("key_delivery", "the plan says that the key travels in the environment, and a file holds it too")
		}
	case KeyByFile:
		holdsMask := func(f PlanFile) bool { return f.Secret.IsMasked() || strings.Contains(f.text(), Mask) }
		switch {
		case keyInFile || !known:
		case slices.ContainsFunc(plan.Files, holdsMask):
			bad("key_delivery", "the plan says that the key travels in a file: no file holds the key, and a file holds the mask. %s", maskHint)
		default:
			bad("key_delivery", "the plan says that the key travels in a file, and no file holds it")
		}
		if keyInEnv {
			bad("key_delivery", "the plan says that the key travels in a file, and the environment holds it too")
		}
	default:
		bad("key_delivery", "the plan does not say how the key travels")
	}

	seenEnv := make(map[string]bool, len(plan.Env))
	for i, entry := range plan.Env {
		name, _, ok := strings.Cut(entry, "=")
		switch {
		case !ok || name == "" || strings.ContainsRune(entry, 0):
			bad("env", "entry %d of the environment is not NAME=value", i+1)
		case seenEnv[strings.ToUpper(name)]:
			bad("env", "the environment sets %q twice", name)
		}
		seenEnv[strings.ToUpper(name)] = true
	}

	seenFile := make(map[string]bool, len(plan.Files))
	for i, f := range plan.Files {
		clean := filepath.Clean(f.Path)
		switch {
		case !insideDir(req.InstanceDir, f.Path):
			bad("files", "file %d is outside the instance folder", i+1)
		case seenFile[clean]:
			bad("files", "file %d is written twice", i+1)
		}
		seenFile[clean] = true
		if f.Mode != f.Mode.Perm() {
			bad("files", "file %d has a mode that is more than permission bits", i+1)
		}
		switch {
		case f.Secret.IsMasked():
			bad("files", "file %d holds a masked secret: %s", i+1, maskedCopy)
		case f.Content != "" && !f.Secret.IsZero():
			bad("files", "file %d has a plain content and a secret content: a file has one of the two", i+1)
		case f.Content == "" && f.Secret.IsZero():
			bad("files", "file %d has no text", i+1)
		case isMaskAlone(f.text()):
			bad("files", "file %d holds the mask as its whole text. %s", i+1, maskHint)
		case holdsSecret(f.Content):
			// A plain content shows when the file is printed alone.
			bad("files", "file %d holds a secret in its plain content: put the text of the file in PlanFile.Secret", i+1)
		}
		if !f.Secret.IsZero() && f.Mode.Perm()&0o077 != 0 {
			bad("files", "file %d holds a secret and other users may read it: its mode must be 0600", i+1)
		}
		if holdsSecret(f.Path) {
			bad("files", "the path of file %d holds a secret", i+1)
		}
	}

	if plan.ReadyTimeout <= 0 {
		bad("ready_timeout", "the plan has no readiness timeout")
	}
	if plan.Stop.Grace < 0 {
		bad("stop", "the grace time of the stop rule is negative")
	}
	return found.err()
}

// maxPathBytes is the longest path that a path option takes.
const maxPathBytes = 1024

// CheckPath reports why p is not a plain absolute folder path, or returns nil.
// A plain path is absolute, has no device or network prefix, no .. part, no
// alternate data stream, no device name, no part that ends in a space or a
// dot, and is in clean form.
//
// The check reads only the text. It treats a backslash and a slash alike, so
// it gives the same answer on every system, and it reads no disk. The result
// is about the text of the path only. Code that opens the file must not take
// it as proof against a link inside the folder.
func CheckPath(p string) error {
	switch {
	case p == "":
		return errors.New("is empty")
	case len(p) > maxPathBytes:
		return fmt.Errorf("is longer than %d bytes", maxPathBytes)
	}
	if reason := unsafeText(p); reason != "" {
		return errors.New(reason)
	}
	q := slashes(p)
	if strings.HasPrefix(q, "//") {
		return errors.New("is a device or network path")
	}
	rest := q
	switch {
	case isDriveRoot(q):
		rest = q[2:]
	case strings.HasPrefix(q, "/"):
	default:
		return errors.New("is not an absolute path")
	}
	if strings.Contains(rest, ":") {
		return errors.New("names an alternate data stream")
	}
	for _, seg := range strings.Split(rest, "/") {
		switch {
		case seg == "":
		case seg == "..":
			return errors.New("has a .. part")
		case strings.HasSuffix(seg, " ") || strings.HasSuffix(seg, "."):
			return errors.New("has a part that ends with a space or a dot")
		case isReservedName(seg):
			return errors.New("names a device")
		}
	}
	// The root of a drive is clean as "/" after its letter.
	if path.Clean(rest) != rest {
		return errors.New("is not in clean form")
	}
	return nil
}

// PathWithin reports whether p is one of the folders or lies inside one. It
// judges by the parts of the path, so a folder "C:/" holds every path on that
// drive. A path that fails CheckPath is never within a folder, and a folder
// that fails it holds nothing. Like CheckPath, it reads only the text. Case
// folds only for the ASCII letters, and only on Windows, the one system whose
// file names ignore case.
func PathWithin(p string, folders []string) bool {
	if CheckPath(p) != nil {
		return false
	}
	want := FoldPath(slashes(p))
	for _, f := range folders {
		if CheckPath(f) != nil {
			continue
		}
		dir := strings.TrimSuffix(FoldPath(slashes(f)), "/")
		if want == dir || strings.HasPrefix(want, dir+"/") {
			return true
		}
	}
	return false
}

// slashes writes every backslash as a slash, so that one rule reads both.
func slashes(p string) string {
	return strings.ReplaceAll(p, `\`, "/")
}

// isDriveRoot reports whether q starts with a drive letter, a colon and a
// slash, as in C:/models. q is already in slash form.
func isDriveRoot(q string) bool {
	return len(q) >= 3 && q[1] == ':' && q[2] == '/' &&
		(q[0] >= 'A' && q[0] <= 'Z' || q[0] >= 'a' && q[0] <= 'z')
}

// isReservedName reports whether a part of a path names a device. The device
// names of Windows open a device whatever folder they are in. A device name
// holds no extension and ignores case.
func isReservedName(seg string) bool {
	base, _, _ := strings.Cut(seg, ".")
	base = asciiUpper(strings.TrimRight(base, " "))
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	if len(base) < 4 || (!strings.HasPrefix(base, "COM") && !strings.HasPrefix(base, "LPT")) {
		return false
	}
	// The digit is a digit of ASCII, or one of the superscript digits 1 to 3.
	digit, size := utf8.DecodeRuneInString(base[3:])
	return size == len(base)-3 && (digit >= '0' && digit <= '9' || digit == '¹' || digit == '²' || digit == '³')
}

// FoldPath folds the case of a path on Windows, where a name in any case is
// the same file. It folds the ASCII letters only. Other letters that have
// an uppercase form are not folded, because the file system keeps them apart.
func FoldPath(p string) string {
	if runtime.GOOS == "windows" {
		return asciiLower(p)
	}
	return p
}

// asciiLower maps the ASCII letters A to Z to a to z. Every other byte stays,
// so the bytes of a non-ASCII rune are never changed.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// asciiUpper maps the ASCII letters a to z to A to Z, and leaves every other
// byte as it is.
func asciiUpper(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'a' && c <= 'z' {
			b[i] = c - ('a' - 'A')
		}
	}
	return string(b)
}
