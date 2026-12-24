package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
)

const (
	// codeEngineUnknown: Spork knows no engine with the ID or the name.
	codeEngineUnknown = "engine_unknown"
	// codeEngineCopyAmbiguous: more than one copy of the engine has the version.
	codeEngineCopyAmbiguous = "engine_copy_ambiguous"
)

// newEnginesDefaultCmd returns spork engines default ENGINE VERSION.
func newEnginesDefaultCmd(deps *enginesDeps) *cobra.Command {
	return &cobra.Command{
		Use:   "default ENGINE VERSION",
		Short: "Make a copy the default",
		Long: "Make a copy of an engine the default copy. A start of a model of the engine tries\n" +
			"the default copy first. VERSION is a version, or the ID of a copy that the list shows.",
		Args:              engineArgs("ENGINE", "VERSION"),
		ValidArgsFunction: completeEngineArgs(deps),
		RunE: func(cmd *cobra.Command, args []string) error {
			api, err := openEngines(deps)
			if err != nil {
				return err
			}
			defer api.Close()
			return runEnginesDefault(commandContext(cmd), api, args[0], args[1], cmd.OutOrStdout())
		},
	}
}

// newEnginesCheckCmd returns spork engines check ENGINE VERSION.
func newEnginesCheckCmd(deps *enginesDeps) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "check ENGINE VERSION",
		Short: "Check a copy of an engine again",
		Long: "Probe a copy of an engine again and say whether it can run. The check can take\n" +
			"some seconds. A copy that cannot run ends with 7.",
		Args:              engineArgs("ENGINE", "VERSION"),
		ValidArgsFunction: completeEngineArgs(deps),
		RunE: func(cmd *cobra.Command, args []string) error {
			api, err := openEngines(deps)
			if err != nil {
				return err
			}
			defer api.Close()
			return runEnginesCheck(commandContext(cmd), api, args[0], args[1], asJSON, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the copy as one JSON document")
	return cmd
}

// newEnginesRmCmd returns spork engines rm ENGINE VERSION.
func newEnginesRmCmd(deps *enginesDeps) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "rm ENGINE VERSION",
		Short: "Remove a copy of an engine from Spork, after a preview",
		Long: "Remove a copy of an engine from Spork. VERSION is a version, or the ID of a copy that\n" +
			"the list shows. The command prints what goes, then asks. Spork deletes the folder\n" +
			"of a copy that Spork installed. It deletes no file of a copy that you added.\n" +
			"Without a terminal it needs --yes.",
		Args:              engineArgs("ENGINE", "VERSION"),
		ValidArgsFunction: completeEngineArgs(deps),
		RunE: func(cmd *cobra.Command, args []string) error {
			in := cmd.InOrStdin()
			o := rmOptions{yes: yes, terminal: isTerminal(in)}
			return runEnginesRm(commandContext(cmd), deps, args[0], args[1], o, in, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "remove the copy without a question, for scripts; the preview is still printed")
	return cmd
}

// engineArgs checks the arguments of a command that takes an ENGINE and a
// VERSION. A wrong count or an empty argument is a wrong use.
func engineArgs(names ...string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) != len(names) {
			return usageError{fmt.Errorf("%s takes %s", cmd.CommandPath(), strings.Join(names, " "))}
		}
		for i, a := range args {
			if strings.TrimSpace(a) == "" {
				return usageError{fmt.Errorf("%s: the %s is empty", cmd.CommandPath(), names[i])}
			}
		}
		return nil
	}
}

// completeEngineArgs returns the ValidArgsFunction of a command that takes an
// ENGINE and a VERSION. The first argument completes the engine IDs and the
// second one the versions of its copies.
func completeEngineArgs(deps *enginesDeps) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	first, second := completeEngines(deps), completeCopies(deps)
	return func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) == 0 {
			return first(cmd, args, toComplete)
		}
		return second(cmd, args, toComplete)
	}
}

// findCopy returns the copy of an engine that an argument names. The ID of a
// copy is tried first. Then the version matches, with a leading v removed on
// both sides. A copy that Spork installed also matches by the last part of its
// folder, because a copy can report another version than its release tag.
// Two matches are an error, so that a removal never picks one of them.
func findCopy(e apitypes.Engine, arg string) (apitypes.EngineInstallation, error) {
	for _, c := range e.Installations {
		if c.ID == arg {
			return c, nil
		}
	}
	want := trimV(arg)
	var hits []apitypes.EngineInstallation
	for _, c := range e.Installations {
		byVersion := want != "" && trimV(c.Version) == want
		byFolder := !c.Adopted && want != "" && trimV(lastFolderPart(c.Folder)) == want
		if byVersion || byFolder {
			hits = append(hits, c)
		}
	}
	switch len(hits) {
	case 0:
		return apitypes.EngineInstallation{}, copyNotFound(e, arg)
	case 1:
		return hits[0], nil
	}
	return apitypes.EngineInstallation{}, copyAmbiguous(e, arg, hits)
}

// trimV removes a leading v from a version, as a release tag has one.
func trimV(version string) string {
	return strings.TrimPrefix(version, "v")
}

// lastFolderPart returns the last part of a folder. It splits on both the
// slash and the backslash, so that the result does not depend on the system.
func lastFolderPart(folder string) string {
	folder = strings.TrimRight(folder, `/\`)
	if i := strings.LastIndexAny(folder, `/\`); i >= 0 {
		return folder[i+1:]
	}
	return folder
}

// copyNotFound is the refusal of a version that no copy of the engine has. The
// copies follow, one on each line.
func copyNotFound(e apitypes.Engine, arg string) error {
	var b strings.Builder
	for _, c := range e.Installations {
		fmt.Fprintf(&b, "\n  %s  %s  %s", plain(c.ID), versionText(c.Version), orDash(c.Folder))
	}
	return serveError{exit: exitNotFound, code: apitypes.CodeEngineCopyNotFound,
		message: fmt.Sprintf("Spork knows no copy %s of %s.", quoted(arg), plain(engineName(e))),
		detail:  b.String()}
}

// copyAmbiguous is the refusal of a version that more than one copy has. The
// IDs and the folders of the copies follow, one on each line.
func copyAmbiguous(e apitypes.Engine, arg string, hits []apitypes.EngineInstallation) error {
	var b strings.Builder
	for _, c := range hits {
		fmt.Fprintf(&b, "\n  %s  %s", plain(c.ID), orDash(c.Folder))
	}
	return serveError{exit: exitNotFound, code: codeEngineCopyAmbiguous,
		message: fmt.Sprintf("%d copies of %s have the version %s. Pass the ID of the copy.",
			len(hits), plain(engineName(e)), plain(arg)),
		detail: b.String()}
}

// engineUnknown is the refusal of a name that fits no engine. The engines
// follow, one on each line.
func engineUnknown(list []apitypes.Engine, arg string) error {
	var b strings.Builder
	for _, e := range list {
		fmt.Fprintf(&b, "\n  %s  %s", plain(e.ID), plain(engineName(e)))
	}
	return serveError{exit: exitNotFound, code: codeEngineUnknown,
		message: fmt.Sprintf("Spork knows no engine %s.", quoted(arg)), detail: b.String()}
}

// quoted returns a text in double quotes, made safe for a terminal.
func quoted(s string) string {
	return `"` + plain(s) + `"`
}

// copyError turns an error of a call on a copy into the error of the command.
// A copy that the daemon does not have exits with 5. Any other refusal of the
// daemon exits with 6 and keeps its code and its message, whatever the status.
func copyError(err error) error {
	var ce *client.Error
	if errors.As(err, &ce) && ce.Code != "" {
		if ce.Code == apitypes.CodeEngineCopyNotFound {
			return serveError{exit: exitNotFound, code: ce.Code, message: plain(ce.Message)}
		}
		return serveError{exit: exitRefused, code: ce.Code, message: plain(ce.Message), detail: refusalDetail(ce.Code)}
	}
	return engineError(err)
}

// refusalDetail is the line that follows a refusal of the daemon, when the
// person can act on it.
func refusalDetail(code string) string {
	if code == apitypes.CodeEngineCopyInUse {
		return "\n  See the loaded models with spork ps."
	}
	return ""
}

// engineDo runs one call on a copy with engineCallTimeout.
func engineDo(ctx context.Context, call func(context.Context) error) error {
	_, err := engineCall(ctx, func(c context.Context) (struct{}, error) {
		return struct{}{}, call(c)
	})
	return err
}

// lookupCopy reads the engines and returns the engine and the copy that the
// arguments name. A failed read or a name that fits nothing ends the command.
func lookupCopy(ctx context.Context, api enginesAPI, engineArg, version string) (apitypes.Engine, apitypes.EngineInstallation, error) {
	list, err := engineCall(ctx, api.Engines)
	if err != nil {
		return apitypes.Engine{}, apitypes.EngineInstallation{}, engineError(err)
	}
	e, ok := findEngine(list, engineArg)
	if !ok {
		return apitypes.Engine{}, apitypes.EngineInstallation{}, engineUnknown(list, engineArg)
	}
	c, err := findCopy(e, version)
	if err != nil {
		return apitypes.Engine{}, apitypes.EngineInstallation{}, err
	}
	return e, c, nil
}

// runEnginesDefault makes a copy the default. A copy that is the default
// already sends no request.
func runEnginesDefault(ctx context.Context, api enginesAPI, engineArg, version string, stdout io.Writer) error {
	e, c, err := lookupCopy(ctx, api, engineArg, version)
	if err != nil {
		return err
	}
	name, ver := plain(engineName(e)), versionText(c.Version)
	if c.Default && canRun(c) {
		_, err := fmt.Fprintf(stdout, "%s %s is the default already.\n", name, ver)
		return err
	}
	err = engineDo(ctx, func(cctx context.Context) error {
		return api.SetDefaultEngineCopy(cctx, e.ID, c.ID)
	})
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return lateAction("The change of the default may still happen. See spork engines list.")
		}
		return copyError(err)
	}
	_, err = fmt.Fprintf(stdout, "%s %s is the default now. A model that runs keeps its engine until it is loaded again.\n", name, ver)
	return err
}

// runEnginesCheck probes a copy again. The notice of the wait goes to standard
// error. A copy that cannot run ends with 7, and a JSON document of it still
// goes to standard output.
func runEnginesCheck(ctx context.Context, api enginesAPI, engineArg, version string, asJSON bool, stdout, stderr io.Writer) error {
	e, c, err := lookupCopy(ctx, api, engineArg, version)
	if err != nil {
		return err
	}
	fmt.Fprintln(stderr, "Checking the copy. This can take some seconds.")
	res, err := engineCall(ctx, func(cctx context.Context) (apitypes.EngineInstallation, error) {
		return api.CheckEngineCopy(cctx, e.ID, c.ID)
	})
	if err != nil {
		return copyError(err)
	}
	if res.Problems == nil {
		res.Problems = []apitypes.EngineProblem{}
	}
	if asJSON {
		if err := writeJSON(stdout, res); err != nil {
			return err
		}
	}
	name, ver := plain(engineName(e)), versionText(c.Version)
	switch res.Health {
	case apitypes.EngineHealthOK:
		if asJSON {
			return nil
		}
		_, err := fmt.Fprintf(stdout, "%s %s can run.\n", name, ver)
		return err
	case apitypes.EngineHealthDegraded:
		if asJSON {
			return nil
		}
		if _, err := fmt.Fprintf(stdout, "%s %s can run, with a problem.\n", name, ver); err != nil {
			return err
		}
		for _, p := range res.Problems {
			if _, err := fmt.Fprintf(stdout, "  %s\n", problemText(p)); err != nil {
				return err
			}
		}
		return nil
	}
	return serveError{exit: exitFailed, code: apitypes.CodeEngineCopyBroken,
		message: fmt.Sprintf("%s %s cannot run.", name, ver), detail: problemDetail(res.Problems)}
}

// problemText is the text of one problem of a copy. The code stands in when
// the problem has no text.
func problemText(p apitypes.EngineProblem) string {
	if p.Message != "" {
		return plain(p.Message)
	}
	return plain(p.Code)
}

// problemDetail returns the problems of a copy, one on each line.
func problemDetail(problems []apitypes.EngineProblem) string {
	var b strings.Builder
	for _, p := range problems {
		fmt.Fprintf(&b, "\n  %s", problemText(p))
	}
	return b.String()
}

// rmOptions are the choices of spork engines rm. terminal is true when the
// input is a terminal, so that the command can ask.
type rmOptions struct {
	yes      bool
	terminal bool
}

// runEnginesRm removes a copy from Spork. The no-terminal check comes first, so
// that a script without --yes learns it before any request. Then the command
// prints what goes and asks. A copy that Spork installed and that is the
// default is refused here, and the daemon checks it too.
func runEnginesRm(ctx context.Context, deps *enginesDeps, engineArg, version string, o rmOptions, in io.Reader, stdout, stderr io.Writer) error {
	if !o.yes && !o.terminal {
		return confirmNeeded("The input is not a terminal, so spork engines rm cannot ask. Pass --yes to remove the copy without a question. Nothing was removed.")
	}
	api, err := openEngines(deps)
	if err != nil {
		return err
	}
	defer api.Close()
	e, c, err := lookupCopy(ctx, api, engineArg, version)
	if err != nil {
		return err
	}
	name := plain(engineName(e))
	if !c.Adopted && c.Default && canRun(c) {
		return serveError{exit: exitRefused, code: apitypes.CodeEngineCopyDefault, message: defaultRefusal(e, c)}
	}
	if err := writeRemovePreview(stdout, e, c); err != nil {
		return err
	}
	if !o.yes && !askYes(in, stderr, fmt.Sprintf("Remove this copy of %s from Spork?", name)) {
		_, err := fmt.Fprintln(stdout, "Nothing was removed.")
		return err
	}
	err = engineDo(ctx, func(cctx context.Context) error {
		return api.RemoveEngineCopy(cctx, e.ID, c.ID)
	})
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return lateAction("The removal may still happen. See spork engines list.")
		}
		return copyError(err)
	}
	_, err = fmt.Fprintf(stdout, "%s\n", removedText(name, c))
	return err
}

// defaultRefusal is the refusal of the removal of a copy that Spork installed
// and that is the default and can run. The words say what to do, which
// depends on whether another copy can run.
func defaultRefusal(e apitypes.Engine, c apitypes.EngineInstallation) string {
	if otherCanRun(e, c) {
		return fmt.Sprintf("Spork installed this copy and it is the default. Make another copy the default first, with spork engines default %s VERSION.", plain(e.ID))
	}
	return "Spork does not remove the only copy that can run. To remove it, install or add another copy, and make that copy the default first."
}

// removedText says that a copy left Spork. A copy with no version is named as
// the preview names it, so that no placeholder shows.
func removedText(name string, c apitypes.EngineInstallation) string {
	if c.Version == "" {
		return fmt.Sprintf("Removed this copy of %s from Spork.", name)
	}
	return fmt.Sprintf("Removed %s %s from Spork.", name, plain(shownVersion(c.Version)))
}

// otherCanRun reports whether a copy other than c can run.
func otherCanRun(e apitypes.Engine, c apitypes.EngineInstallation) bool {
	for _, other := range e.Installations {
		if other.ID != c.ID && canRun(other) {
			return true
		}
	}
	return false
}

// writeRemovePreview prints what a removal does to the copy. The words are
// those of the workbench.
func writeRemovePreview(w io.Writer, e apitypes.Engine, c apitypes.EngineInstallation) error {
	folder := orDash(c.Folder)
	var text string
	switch {
	case c.Adopted:
		text = fmt.Sprintf("Spork forgets the copy in %s and stops looking in that folder. Every engine copy in that folder leaves Spork. Nothing on the disk is deleted: the folder and its files stay.",
			folder)
	case c.Version == "":
		text = fmt.Sprintf("Spork installed this copy, so it also deletes its folder %s from the disk.", folder)
	default:
		text = fmt.Sprintf("Spork installed this copy, version %s, so it also deletes its folder %s from the disk.",
			plain(shownVersion(c.Version)), folder)
	}
	if !c.Adopted {
		if len(e.Installations) == 1 {
			name := plain(engineName(e))
			text += fmt.Sprintf(" It is the only copy of %s that Spork knows. To use %s again, install a release or add the folder of a copy. To install the same version again, remove the copy first.", name, name)
		} else {
			text += " The other copies stay."
		}
	}
	if c.Default && !canRun(c) {
		text += " The engine then has no default copy that can run."
	}
	_, err := io.WriteString(w, text+"\n")
	return err
}

// canRun reports whether a copy can run. The health of a copy that the check
// could not tell is not ok, so such a copy counts as one that cannot run.
func canRun(c apitypes.EngineInstallation) bool {
	return c.Health == apitypes.EngineHealthOK || c.Health == apitypes.EngineHealthDegraded
}
