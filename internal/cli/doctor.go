package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/daemon"
	"github.com/bambash/spork/internal/doctor"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/basalt"
	"github.com/bambash/spork/internal/engine/llamacpp"
	"github.com/bambash/spork/internal/engine/vllm"
	"github.com/bambash/spork/internal/enginemgr"
	"github.com/bambash/spork/internal/machine"
	"github.com/bambash/spork/internal/proc"
	"github.com/bambash/spork/internal/winsys"
)

// doctorService is what the doctor command asks of the doctor.
// *doctor.Doctor has these methods.
type doctorService interface {
	Run(ctx context.Context, only ...string) (apitypes.DoctorReport, error)
	Preview(ctx context.Context, fixID string) (apitypes.DoctorFixPreview, error)
	Apply(ctx context.Context, fixID, token string) (apitypes.DoctorFixResult, error)
	Undo(ctx context.Context, fixID string) (apitypes.DoctorFixResult, error)
}

// doctorDeps is what the doctor command takes from outside. Tests replace
// it.
type doctorDeps struct {
	// newDoctor builds the doctor of this user's home and settings.
	newDoctor func() (doctorService, error)
}

// defaultDoctorDeps returns the real dependencies. The command runs the
// checks in its own process, so it works also when the daemon is stopped.
// It reads the machine with the same readers as the daemon.
func defaultDoctorDeps() *doctorDeps {
	return &doctorDeps{newDoctor: func() (doctorService, error) {
		layout, cfg, err := loadConfig()
		if err != nil {
			return nil, err
		}
		profile := machine.New(machine.SystemDeps(func() machine.Folders {
			return machine.FoldersFrom(layout, cfg.Models)
		}))
		alive := proc.New(nil).Alive
		d, err := doctor.New(doctor.Deps{
			Layout:      layout,
			Config:      cfg,
			DaemonPorts: runningDaemonPorts(layout, alive),
			Profile:     profile.Read,
			Memory: func() (winsys.MemoryStatus, error) {
				return daemonMemory(layout, alive, winsys.MemoryFor, winsys.Memory)
			},
			VCRuntime:   winsys.VCRuntimeARM64,
			WebView2:    winsys.WebView2,
			NetAdapters: winsys.NetAdapters,
			Power:       doctor.SystemPower(),
			Env:         doctor.SystemEnv(),
			// The engine checks read the record file only. The command starts
			// no engine and builds no installer, so it has no release lists.
			Engines: doctor.RecordedEngines(doctorAdapters(),
				filepath.Join(layout.StateDir(), enginemgr.FileName), cfg.Engines.Dirs),
			// The notes read the model folders with no list of downloads. The
			// command prints counts only, so no file name leaves the command.
			ModelNotes: daemon.ReadModelNotes(cfg.Models),
		})
		if err != nil {
			return nil, err
		}
		return d, nil
	}}
}

// doctorAdapters returns the adapters of the engines in the order of the
// daemon, Basalt first. The command reads only their IDs and names, so the
// adapters need no options. A later engine must be added here and in the
// daemon; TestDoctorAdaptersPutBasaltFirst pins the order.
func doctorAdapters() []engine.Engine {
	return []engine.Engine{
		basalt.New(basalt.Options{}),
		llamacpp.New(llamacpp.Deps{}),
		vllm.New(vllm.Options{}),
	}
}

// runningDaemonPorts returns the ports of the daemon of the layout when its
// run file names a process that runs, and nil otherwise. A run file can
// outlive its daemon, so the file alone does not count.
func runningDaemonPorts(layout config.Layout, alive func(proc.Identity) bool) func(context.Context) []int {
	return func(context.Context) []int {
		info, err := client.ReadRunInfo(layout)
		if err != nil || !alive(proc.Identity{PID: info.PID, Created: info.Created}) {
			return nil
		}
		var ports []int
		for _, addr := range []string{info.ControlAddr, info.GatewayAddr} {
			_, port, err := net.SplitHostPort(addr)
			if err != nil {
				continue
			}
			if n, err := strconv.Atoi(port); err == nil {
				ports = append(ports, n)
			}
		}
		return ports
	}
}

// daemonMemory reads the memory of the daemon's process when the run file
// names a process that runs. The engine runs under the daemon, so the memory
// limit of the daemon is the one that a load meets. Without a running daemon it
// reads the memory of this command.
func daemonMemory(layout config.Layout, alive func(proc.Identity) bool,
	ofProcess func(pid int) (winsys.MemoryStatus, error), ofThis func() (winsys.MemoryStatus, error)) (winsys.MemoryStatus, error) {
	info, err := client.ReadRunInfo(layout)
	if err == nil && alive(proc.Identity{PID: info.PID, Created: info.Created}) {
		return ofProcess(info.PID)
	}
	return ofThis()
}

func newDoctorCmd(deps *doctorDeps) *cobra.Command {
	if deps == nil {
		deps = defaultDoctorDeps()
	}
	var (
		asJSON           bool
		check, fix, undo string
	)
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check the machine and Spork",
		Long: "Run the health checks of Spork and print the findings and the grade.\n\n" +
			"--fix shows what a fix changes and asks before it changes anything. The fix\n" +
			"home-private makes an open home directory private to your account. It works\n" +
			"while Spork does not start.\n" +
			"--undo puts back the value from before a fix, also of a fix that an earlier\n" +
			"version of Spork applied. The report names each applied fix.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			svc, err := deps.newDoctor()
			if err != nil {
				return err
			}
			ctx, out := cmd.Context(), cmd.OutOrStdout()
			switch {
			case fix != "":
				return applyFix(ctx, svc, fix, cmd.InOrStdin(), out)
			case undo != "":
				return undoFix(ctx, svc, undo, asJSON, out)
			}
			var only []string
			if check != "" {
				only = []string{check}
			}
			report, err := svc.Run(ctx, only...)
			if err != nil {
				return withDoctorCode(err)
			}
			if asJSON {
				return writeJSON(out, report)
			}
			writeReport(out, report)
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print as JSON")
	cmd.Flags().StringVar(&check, "check", "", "run only the check with this ID")
	cmd.Flags().StringVar(&fix, "fix", "", "preview the fix with this ID, and apply it after a yes")
	cmd.Flags().StringVar(&undo, "undo", "", "undo the fix with this ID")
	cmd.MarkFlagsMutuallyExclusive("check", "fix", "undo")
	cmd.MarkFlagsMutuallyExclusive("json", "fix")
	return cmd
}

// withDoctorCode puts the stable code of a doctor error after its message.
func withDoctorCode(err error) error {
	var de *doctor.Error
	if errors.As(err, &de) {
		return fmt.Errorf("%w [%s]", err, de.Code)
	}
	return err
}

// applyFix previews a fix, asks, and applies it after a yes.
func applyFix(ctx context.Context, svc doctorService, id string, in io.Reader, out io.Writer) error {
	p, err := svc.Preview(ctx, id)
	if err != nil {
		return withDoctorCode(err)
	}
	fmt.Fprintf(out, "Fix %s: %s\n", p.Fix.ID, p.Fix.Change)
	fmt.Fprintf(out, "  Now:    %s\n", p.Current)
	fmt.Fprintf(out, "  After:  %s\n", p.Proposed)
	if p.Fix.NeedsAdmin {
		fmt.Fprintln(out, "  This fix needs administrator rights.")
	}
	fmt.Fprint(out, "Apply this fix? [y/N] ")
	answer, _ := bufio.NewReader(in).ReadString('\n')
	if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
		fmt.Fprintln(out, "Nothing was changed.")
		return nil
	}
	res, err := svc.Apply(ctx, id, p.Token)
	if err != nil {
		return withDoctorCode(err)
	}
	fmt.Fprintf(out, "Applied. The old value was %s. Run 'spork doctor --undo %s' to put it back.\n", res.Previous, res.Fix.ID)
	return nil
}

// undoFix undoes a fix.
func undoFix(ctx context.Context, svc doctorService, id string, asJSON bool, out io.Writer) error {
	res, err := svc.Undo(ctx, id)
	if err != nil {
		return withDoctorCode(err)
	}
	if asJSON {
		return writeJSON(out, res)
	}
	fmt.Fprintf(out, "Undone. The value is %s again.\n", res.Value)
	return nil
}

// writeReport prints a report for people: the grade, then each group with
// its findings.
func writeReport(w io.Writer, r apitypes.DoctorReport) {
	fmt.Fprintf(w, "Grade %s. %s\n", r.Grade, r.GradeReason)
	for _, g := range r.Groups {
		fmt.Fprintf(w, "\n%s\n", g.Title)
		for _, f := range g.Findings {
			fmt.Fprintf(w, "  %-4s  %s: %s\n", f.Status, f.Title, f.Summary)
			if f.Status != apitypes.DoctorOK && f.Explanation != "" {
				fmt.Fprintf(w, "        %s\n", f.Explanation)
			}
			switch {
			case f.Fix != nil && f.Fix.Applied:
				fmt.Fprintf(w, "        The fix %s is applied. Run 'spork doctor --undo %s' to undo it.\n", f.Fix.ID, f.Fix.ID)
			case f.Fix != nil:
				fmt.Fprintf(w, "        Fix: %s Run 'spork doctor --fix %s'.\n", f.Fix.Change, f.Fix.ID)
			}
		}
	}
	fmt.Fprintf(w, "\nRan at %s.\n", r.RanAt.Local().Format(time.DateTime))
}
