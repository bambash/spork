package cli

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/apitypes"
)

const (
	// codeEngineNotComparable: Spork cannot tell whether the newest release is
	// newer than the default copy, so update does not decide for the person.
	codeEngineNotComparable = "engine_not_comparable"
	// outcomeUpToDate: the newest release is the default, or not newer than it.
	outcomeUpToDate = "up_to_date"
	// outcomeDefaultChanged: the newest release was installed already, and the
	// command made it the default. Nothing was downloaded.
	outcomeDefaultChanged = "default_changed"
)

// newEnginesUpdateCmd returns spork engines update ENGINE.
func newEnginesUpdateCmd(deps *enginesDeps) *cobra.Command {
	var o installOptions
	cmd := &cobra.Command{
		Use:   "update ENGINE",
		Short: "Install the newest release of an engine and make it the default",
		Long: "Install the newest release of an engine and make it the default. When the newest release\n" +
			"is installed already, the command makes it the default and downloads nothing. When the\n" +
			"newest release is not newer than the default copy, the command installs nothing. It asks\n" +
			"and prints the facts as spork engines install does. Ctrl+C ends the wait, and the install\n" +
			"goes on. Cancel it with spork engines cancel.",
		Args:              engineArgs("ENGINE"),
		ValidArgsFunction: completeEngines(deps),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runEngineUpdate(commandContext(cmd), deps, args[0], o, cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	cmd.Flags().BoolVar(&o.yes, "yes", false, "install without a question, for scripts; the notices are still printed")
	cmd.Flags().BoolVar(&o.noWait, "no-wait", false, "start the install and return at once")
	cmd.Flags().BoolVar(&o.json, "json", false, "print the outcome as one JSON document")
	return cmd
}

// runEngineUpdate makes the newest release the default. It installs the release
// when Spork has no copy of it and it is newer than the default copy.
func runEngineUpdate(ctx context.Context, deps *enginesDeps, engineArg string, o installOptions, in io.Reader, stdout, stderr io.Writer) error {
	api, err := openEngines(deps)
	if err != nil {
		return err
	}
	defer api.Close()
	o.makeDefault = true
	return newInstallRun(deps, api, o, in, stdout, stderr).update(ctx, engineArg, in)
}

// update decides from the newest release what the command does. Only the install
// and the change of the default send a request that changes a copy. A release
// that is not newer than the default copy changes nothing.
func (r *installRun) update(ctx context.Context, engineArg string, in io.Reader) error {
	job, err := r.start(ctx, engineArg, "")
	if err != nil {
		return err
	}
	if job != nil {
		r.noteNewerRelease(ctx, *job)
		return r.attach(ctx, *job)
	}
	all, err := r.fetchReleases(ctx)
	if err != nil {
		return err
	}
	if all.CheckError != "" {
		fmt.Fprintf(r.stderr, "Spork could not refresh the releases of %s. It acts on the list of the last check.\n", plain(engineName(r.e)))
		fmt.Fprintln(r.stderr, plain(all.CheckError))
	}
	rel, err := pickRelease(r.e, all, "")
	if err != nil {
		return err
	}
	if rel.Installed {
		return r.updateInstalled(ctx, all, rel)
	}
	switch {
	case all.DefaultVersion == "":
		return r.install(ctx, all, rel, in)
	case !all.DefaultComparable:
		return r.notComparable(all, rel, "install")
	case !rel.Newer:
		return r.reportNewest(all, rel)
	}
	return r.install(ctx, all, rel, in)
}

// noteNewerRelease says that the install that the command joins is not of the
// newest release that Spork knows. It reads the list of the last check. Latest
// skips pre-releases, so the line is said only for a joined install that the
// list holds as a release that is not a pre-release. A list that cannot be
// read adds nothing, and the command still joins.
func (r *installRun) noteNewerRelease(ctx context.Context, job apitypes.EngineInstall) {
	all, err := engineCall(ctx, func(c context.Context) (apitypes.EngineReleases, error) {
		return r.api.EngineReleases(c, r.e.ID, false)
	})
	if err != nil || all.Latest == "" || trimV(all.Latest) == trimV(job.Version) {
		return
	}
	joined := releaseOf(all, trimV(job.Version))
	if joined == nil || joined.Prerelease {
		return
	}
	fmt.Fprintf(r.stderr, "The newest release that Spork knows is %s. After this install, run spork engines update %s again.\n",
		plain(all.Latest), plain(r.e.ID))
}

// updateInstalled decides for a newest release that Spork has a copy of. The
// default is checked first, and the comparison with the default copy comes
// before any change of the default, so that an older release never replaces a
// newer default.
func (r *installRun) updateInstalled(ctx context.Context, all apitypes.EngineReleases, rel apitypes.EngineRelease) error {
	hits := copiesOfVersion(r.e, rel.Version)
	def, isDefaultCopy := defaultOf(hits)
	name, ver, id := plain(engineName(r.e)), plain(rel.Version), plain(r.e.ID)
	if isDefaultCopy && !canRun(def) {
		return releaseRefused(apitypes.CodeEngineCopyBroken, fmt.Sprintf(
			"%s %s is the default, and it cannot run. Spork cannot say that it is up to date. "+
				"Check it with spork engines check %s %s. "+
				"If another copy works, make that one the default with spork engines default %s VERSION. "+
				"Or remove this copy with spork engines rm %s %s, then run spork engines update %s.",
			name, ver, id, ver, id, id, ver, id))
	}
	if isDefaultCopy || all.DefaultVersion == rel.Version {
		fmt.Fprintf(r.result, "%s %s is the newest release, and it is the default.\n", name, ver)
		return r.reportPlain(outcomeUpToDate, rel.Version, nil)
	}
	if all.DefaultVersion != "" {
		if !all.DefaultComparable {
			return r.notComparable(all, rel, "default")
		}
		if !rel.Newer {
			return r.reportNewest(all, rel)
		}
	}
	c, err := chooseCopy(r.e, hits, rel.Version)
	if err != nil {
		return err
	}
	if !canRun(c) {
		return releaseRefused(apitypes.CodeEngineCopyBroken, fmt.Sprintf(
			"%s %s cannot run, so Spork did not make it the default. Check it with spork engines check %s %s. "+
				"To install the release again, remove this copy with spork engines rm %s %s, then run spork engines update %s.",
			name, ver, id, ver, id, ver, id))
	}
	return r.makeDefault(ctx, c, rel)
}

// notComparable refuses an update when Spork cannot tell whether the newest
// release is newer than the default copy. The text names the command that the
// person can run: install for a release that Spork has no copy of, and default
// for a release that is installed already, because install refuses an installed
// version.
func (r *installRun) notComparable(all apitypes.EngineReleases, rel apitypes.EngineRelease, next string) error {
	name, ver, id := plain(engineName(r.e)), plain(rel.Version), plain(r.e.ID)
	message := fmt.Sprintf("Spork cannot tell whether %s %s is newer than the default copy %s. Install it with spork engines install %s, then make it the default.",
		name, ver, plain(all.DefaultVersion), id)
	if next == "default" {
		message = fmt.Sprintf("Spork cannot tell whether %s %s is newer than the default copy %s. Make it the default with spork engines default %s %s, if you know that it is newer.",
			name, ver, plain(all.DefaultVersion), id, ver)
	}
	return releaseRefused(codeEngineNotComparable, message)
}

// reportNewest says that the default copy is not older than the newest release.
// Nothing changes, and the outcome is up_to_date.
func (r *installRun) reportNewest(all apitypes.EngineReleases, rel apitypes.EngineRelease) error {
	fmt.Fprintf(r.result, "The default copy is %s, and the newest release is %s. Nothing was changed.\n",
		plain(all.DefaultVersion), plain(rel.Version))
	return r.reportPlain(outcomeUpToDate, rel.Version, nil)
}

// makeDefault makes the copy the default, after the check of its health.
func (r *installRun) makeDefault(ctx context.Context, c apitypes.EngineInstallation, rel apitypes.EngineRelease) error {
	err := engineDo(ctx, func(cctx context.Context) error {
		return r.api.SetDefaultEngineCopy(cctx, r.e.ID, c.ID)
	})
	if err != nil {
		return copyError(err)
	}
	fmt.Fprintf(r.result, "%s %s was installed already. It is the default now.\n", plain(engineName(r.e)), plain(rel.Version))
	fmt.Fprintln(r.result, "A model that runs keeps its engine until it is loaded again.")
	return r.reportPlain(outcomeDefaultChanged, rel.Version, nil)
}

// copiesOfVersion returns the copies of the engine that a version names. A copy
// is one when its version text is the version, or when Spork installed it and
// its folder ends with the version. The rule is the one of findCopy: a copy can
// report another version text than its release tag.
func copiesOfVersion(e apitypes.Engine, version string) []apitypes.EngineInstallation {
	want := trimV(version)
	var hits []apitypes.EngineInstallation
	for _, c := range e.Installations {
		byVersion := want != "" && trimV(c.Version) == want
		byFolder := !c.Adopted && want != "" && trimV(lastFolderPart(c.Folder)) == want
		if byVersion || byFolder {
			hits = append(hits, c)
		}
	}
	return hits
}

// defaultOf returns the copy of the hits that is the default, if one is.
func defaultOf(hits []apitypes.EngineInstallation) (apitypes.EngineInstallation, bool) {
	for _, c := range hits {
		if c.Default {
			return c, true
		}
	}
	return apitypes.EngineInstallation{}, false
}

// chooseCopy returns the one copy that makes the default of an installed
// release. Two copies with the version leave the one that Spork installed. Any
// other count is an error that names the copies, and nothing changes.
func chooseCopy(e apitypes.Engine, hits []apitypes.EngineInstallation, version string) (apitypes.EngineInstallation, error) {
	chosen := hits
	if len(hits) > 1 {
		chosen = nil
		for _, c := range hits {
			if !c.Adopted {
				chosen = append(chosen, c)
			}
		}
	}
	switch {
	case len(hits) == 0:
		return apitypes.EngineInstallation{}, copyNotFound(e, version)
	case len(chosen) == 1:
		return chosen[0], nil
	}
	var b strings.Builder
	for _, c := range hits {
		fmt.Fprintf(&b, "\n  %s  %s", plain(c.ID), plain(c.Folder))
	}
	return apitypes.EngineInstallation{}, serveError{exit: exitNotFound, code: codeEngineCopyAmbiguous,
		message: fmt.Sprintf("%d copies of %s have the version %s. Make one the default with spork engines default %s ID.",
			len(hits), plain(engineName(e)), plain(version), plain(e.ID)),
		detail: b.String()}
}

// reportPlain writes the JSON document of an outcome that has no install job,
// when the command has one, and returns err.
func (r *installRun) reportPlain(outcome, version string, err error) error {
	if r.o.json {
		if werr := writeJSON(r.stdout, installOutput{Outcome: outcome, Version: version}); werr != nil {
			return werr
		}
	}
	return err
}
