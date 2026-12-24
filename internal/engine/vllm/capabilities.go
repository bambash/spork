package vllm

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bambash/spork/internal/engine"
)

// The features that a build can have. A catalog rule asks for one by name.
// Each comes from an option that the build prints, never from a version.
const (
	// FeatureToolCalls means that the build has a tool call parser and the
	// switch for automatic tool choice.
	FeatureToolCalls = "tool-calls"
	// FeatureReasoning means that the build can move the thinking of a model
	// into its own field.
	FeatureReasoning = "reasoning"
	// FeaturePrefixCaching means that the build has the switch for prefix
	// caching.
	FeaturePrefixCaching = "prefix-caching"
	// FeatureFixedKVCache means that the build takes a fixed size of the KV
	// cache, so a model can share the GPU.
	FeatureFixedKVCache = "fixed-kv-cache"
	// FeatureEngramConfig means that the build can keep the n-gram embedding
	// table on the GPU.
	FeatureEngramConfig = "engram-config"
)

// defaultCheckModule is the module of the port's own check in the installed
// port.
const defaultCheckModule = "vllm._rtx_spark.runtime.check"

// Survey is what one read of the help text of a build found. Capabilities
// holds the part that the contract can carry. The rest are facts of the build
// that the caller may show.
type Survey struct {
	// Capabilities are the options that a recipe may set on this build, the
	// features and the APIs.
	Capabilities engine.Capabilities
	// Printed is the number of options with a long spelling in the table.
	Printed int
	// Offered is the number of printed options that a recipe may set.
	Offered int
	// Closed is the number of printed options that a recipe may not set:
	// managed, refused, and not offered.
	Closed int
	// Unsorted are the printed options that this adapter has never sorted,
	// in order. They are closed. A new release of Spork sorts them.
	Unsorted []string
	// Skipped is the number of lines of the table that the parser could not
	// read.
	Skipped int
	// Plain is true when the build did not know the full help and the
	// adapter read the plain help. The plain help of a current build lists
	// the groups only and holds no option, so a recipe can then set nothing.
	Plain bool
}

// Capabilities reads what a build can do from its own help text.
//
// The call runs the program with "serve --help=all". It is slow: the program
// loads the whole engine library, which took about half a minute on the
// reference machine and more than a gigabyte of memory. The caller must keep
// the result for each installation and call again only when the installation
// changes. The call fails when the program cannot run or prints no help.
//
// A build that does not know "--help=all" gets the plain "--help". What it
// prints is read in the same way. A build whose plain help lists the groups
// only gives capabilities with no option: it can start with the managed
// arguments alone.
//
// The options are those that the build prints and that this adapter has
// sorted as settings or as free options, with the negated spelling of a
// switch. Every other option of the build is closed (see Survey.Unsorted).
func (a *Adapter) Capabilities(ctx context.Context, inst engine.Installation) (engine.Capabilities, error) {
	s, err := a.Survey(ctx, inst)
	if err != nil {
		return engine.Capabilities{}, err
	}
	return s.Capabilities, nil
}

// Survey is Capabilities with the facts of the read. It is as slow.
func (a *Adapter) Survey(ctx context.Context, inst engine.Installation) (Survey, error) {
	if inst.Engine != engine.VLLM {
		return Survey{}, engine.NewError(engine.CodeRequestInvalid, "installation",
			"the installation belongs to the engine %q, not to vLLM", inst.Engine)
	}
	env, err := a.programEnv()
	if err != nil {
		return Survey{}, fmt.Errorf("build the environment for the help text: %w", err)
	}
	table, plain, err := a.readHelp(ctx, inst, env)
	if err != nil {
		return Survey{}, err
	}
	s := a.survey(table, plain)
	// Counts and option names only: no path, no value, no text of the log.
	a.log.Info("read the help text of vLLM",
		"printed", s.Printed, "offered", s.Offered, "closed", s.Closed, "skipped_lines", s.Skipped, "plain_help", s.Plain)
	if len(s.Unsorted) > 0 {
		a.log.Warn("this build of vLLM prints options that this release of Spork has not sorted; they stay closed",
			"count", len(s.Unsorted), "options", s.Unsorted)
	}
	return s, nil
}

// CapabilityFiles returns the files that decide what Capabilities reads: the
// program, pyvenv.cfg, and the METADATA and RECORD of the one record folder of
// the vllm package. It returns nil when the copy does not have exactly one
// such folder. The daemon keeps the result of Capabilities only while each of
// these files keeps its size and change time.
func (a *Adapter) CapabilityFiles(inst engine.Installation) []string {
	if inst.Engine != engine.VLLM {
		return nil
	}
	venv := filepath.Join(inst.Root, venvDir)
	site := filepath.Join(venv, "Lib", "site-packages")
	records, err := a.recordFolders(site)
	if err != nil || len(records) != 1 {
		return nil
	}
	record := filepath.Join(site, records[0])
	return []string{
		filepath.Join(venv, scriptsDir, executable),
		filepath.Join(venv, venvConfig),
		filepath.Join(record, metadataFile),
		filepath.Join(record, "RECORD"),
	}
}

// RestoreCapabilities returns the capabilities that a fresh read gives for
// the saved option names of a build. A saved list is used only when every
// name is one that survey offers: a setting of the form or a free option,
// or the "no-" spelling of one. The features and the APIs come from the
// names and from this adapter, as in a read; the saved lists of features and
// APIs are ignored. It returns false for an empty list and for a list with a
// name that survey would not offer, so a read is needed.
func (a *Adapter) RestoreCapabilities(saved engine.Capabilities) (engine.Capabilities, bool) {
	if len(saved.Options) == 0 {
		return engine.Capabilities{}, false
	}
	for _, name := range saved.Options {
		if !a.offerable(name) {
			return engine.Capabilities{}, false
		}
	}
	options := slices.Clone(saved.Options)
	return engine.NewCapabilities(options, features(options), apis()), true
}

// offerable reports whether survey offers the option name: its long spelling
// has the class of a setting of the form or of a free option, and the "no-"
// spelling of such an option is offered too.
func (a *Adapter) offerable(name string) bool {
	base := strings.TrimPrefix(name, "no-")
	cl, known := a.classes.classOf(HelpOption{Long: []string{base}})
	if !known {
		return false
	}
	return cl == classSchema || cl == classFree
}

// readHelp runs the program for its help text.
func (a *Adapter) readHelp(ctx context.Context, inst engine.Installation, env []string) (HelpTable, bool, error) {
	run := func(arg string) (HelpTable, error) {
		res, err := a.runner.Run(ctx, RunSpec{
			Path: inst.Executable, Args: []string{"serve", arg}, Dir: inst.Root, Env: env, Timeout: a.helpTimeout,
		})
		if err != nil {
			return HelpTable{}, err
		}
		if res.ExitCode != 0 {
			return HelpTable{}, fmt.Errorf("the program ended with the code %d", res.ExitCode)
		}
		return ParseHelp(string(res.Stdout)), nil
	}
	table, err := run("--help=all")
	if err == nil && len(table.Options) > 0 {
		return table, false, nil
	}
	if ctx.Err() != nil {
		return HelpTable{}, false, fmt.Errorf("read the help text of vLLM: %w", ctx.Err())
	}
	// An older build does not know "--help=all". Ask for the plain help.
	plainTable, plainErr := run("--help")
	if plainErr != nil {
		if err == nil {
			// The full help ran and held no option, and the plain help
			// failed: report the second failure.
			err = plainErr
		}
		return HelpTable{}, false, engine.NewError(CodeCapabilitiesFailed, "",
			"vLLM did not print its help text: %v. Check that the installation runs (the doctor can check it)", sanitize(err.Error()))
	}
	return plainTable, true, nil
}

// survey sorts the options of a table.
func (a *Adapter) survey(table HelpTable, plain bool) Survey {
	s := Survey{Printed: len(table.Options), Skipped: table.Skipped, Plain: plain}
	var options []string
	for _, o := range table.Options {
		cl, known := a.classes.classOf(o)
		if !known {
			s.Unsorted = append(s.Unsorted, o.Name())
		}
		if cl != classSchema && cl != classFree {
			s.Closed++
			continue
		}
		s.Offered++
		// Only the first long spelling and the negated spellings are
		// offered. A second name of the same option would let a recipe set
		// the option twice under two names.
		options = append(options, o.Name())
		options = append(options, o.Negated...)
	}
	s.Capabilities = engine.NewCapabilities(options, features(options), apis())
	return s
}

// features returns the features of a build from the options that it offers.
func features(options []string) []string {
	has := func(name string) bool { return slices.Contains(options, name) }
	var out []string
	if has("tool-call-parser") && has("enable-auto-tool-choice") {
		out = append(out, FeatureToolCalls)
	}
	if has("reasoning-parser") {
		out = append(out, FeatureReasoning)
	}
	if has("enable-prefix-caching") {
		out = append(out, FeaturePrefixCaching)
	}
	if has(optKVCacheMemoryBytes) {
		out = append(out, FeatureFixedKVCache)
	}
	if has("engram-config") {
		out = append(out, FeatureEngramConfig)
	}
	return out
}

// sanitize makes a text from outside safe to put in a message: one line and
// of limited length.
func sanitize(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	const limit = 200
	if len(text) > limit {
		text = text[:limit] + "..."
	}
	return strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return ' '
		}
		return r
	}, text)
}
