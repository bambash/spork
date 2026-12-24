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
// that is not newer than the default copy, or that is installed already and is
// the default, changes nothing.
func (r *installRun) update(ctx context.Context, engineArg string, in io.Reader) error {
	job, err := r.start(ctx, engineArg, "")
	if err != nil {
		return err
	}
	if job != nil {
		return r.attach(ctx, *job)
	}
	all, err := r.fetchReleases(ctx)
	if err != nil {
		return err
	}
	rel, err := pickRelease(r.e, all, "")
	if err != nil {
		return err
	}
	switch {
	case rel.Installed && all.DefaultVersion == rel.Version:
		fmt.Fprintf(r.result, "%s %s is the newest release, and it is the default.\n", plain(engineName(r.e)), plain(rel.Version))
		return r.reportPlain(outcomeUpToDate, rel.Version, nil)
	case rel.Installed:
		return r.makeInstalledDefault(ctx, rel)
	case all.DefaultVersion == "":
		return r.install(ctx, all, rel, in)
	case !all.DefaultComparable:
		return releaseRefused(codeEngineNotComparable, fmt.Sprintf(
			"Spork cannot tell whether %s %s is newer than the default copy %s. Install it with spork engines install %s, then make it the default.",
			plain(engineName(r.e)), plain(rel.Version), plain(all.DefaultVersion), plain(r.e.ID)))
	case !rel.Newer:
		fmt.Fprintf(r.result, "The default copy %s is not older than the newest release, %s. Nothing was installed.\n",
			plain(all.DefaultVersion), plain(rel.Version))
		return r.reportPlain(outcomeUpToDate, rel.Version, nil)
	}
	return r.install(ctx, all, rel, in)
}

// makeInstalledDefault makes the copy of an installed release the default. It
// names the copy that Spork installed when two copies have the version, and it
// changes nothing when that leaves more than one, or when the copy cannot run.
func (r *installRun) makeInstalledDefault(ctx context.Context, rel apitypes.EngineRelease) error {
	c, err := r.installedCopy(rel.Version)
	if err != nil {
		return err
	}
	name, ver, id := plain(engineName(r.e)), plain(rel.Version), plain(r.e.ID)
	if !canRun(c) {
		return releaseRefused(apitypes.CodeEngineCopyBroken, fmt.Sprintf(
			"%s %s cannot run, so Spork did not make it the default. Check it with spork engines check %s %s.", name, ver, id, ver))
	}
	err = engineDo(ctx, func(cctx context.Context) error {
		return r.api.SetDefaultEngineCopy(cctx, r.e.ID, c.ID)
	})
	if err != nil {
		return copyError(err)
	}
	fmt.Fprintf(r.result, "%s %s was installed already. It is the default now.\n", name, ver)
	fmt.Fprintln(r.result, "A model that runs keeps its engine until it is loaded again.")
	return r.reportPlain(outcomeDefaultChanged, rel.Version, nil)
}

// installedCopy returns the copy that makes the default of an installed release.
// Two copies with the version leave the one that Spork installed. Any other
// count is an error that names the copies, and nothing changes.
func (r *installRun) installedCopy(version string) (apitypes.EngineInstallation, error) {
	var hits []apitypes.EngineInstallation
	for _, c := range r.e.Installations {
		if trimV(c.Version) == trimV(version) {
			hits = append(hits, c)
		}
	}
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
		return apitypes.EngineInstallation{}, copyNotFound(r.e, version)
	case len(chosen) == 1:
		return chosen[0], nil
	}
	var b strings.Builder
	for _, c := range hits {
		fmt.Fprintf(&b, "\n  %s  %s", plain(c.ID), plain(c.Folder))
	}
	return apitypes.EngineInstallation{}, serveError{exit: exitNotFound, code: codeEngineCopyAmbiguous,
		message: fmt.Sprintf("%d copies of %s have the version %s. Make one the default with spork engines default %s ID.",
			len(hits), plain(engineName(r.e)), plain(version), plain(r.e.ID)),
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
