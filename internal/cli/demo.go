package cli

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/daemon"
)

const (
	// demoFolderPattern names the folder of a demo run in the temporary
	// folder of the system. The system puts a random part at the star.
	demoFolderPattern = "spork-demo-*"
	// demoMarkerName is the file that marks the folder of a demo run. It
	// holds a random text that only the run that made the folder knows.
	demoMarkerName = "spork-demo.marker"
	// demoRemoveTries is how many times the cleanup tries to remove the
	// folder of a demo run.
	demoRemoveTries = 10
	// codeDemoHome: Spork cannot make or mark the folder of a demo run in
	// the temporary folder of the system.
	codeDemoHome = "demo_home_unavailable"
)

// demoHome is the folder of one demo run: a new folder in the temporary
// folder of the system, with the marker file and the home folder of the
// demo daemon in it.
type demoHome struct {
	// dir is the folder of the run.
	dir string
	// mark is the text of the marker file.
	mark string
	// layout is the home of the demo daemon, a folder in dir. The daemon
	// makes it with Layout.Ensure, so it gets the access rules of a home
	// that Spork makes.
	layout config.Layout
}

// newDemoHome makes the folder of a demo run in base, and marks it.
func newDemoHome(base string) (demoHome, error) {
	if !filepath.IsAbs(base) {
		return demoHome{}, fmt.Errorf("make the folder of the demo: the temporary folder %q is not a full path [%s]", base, codeDemoHome)
	}
	dir, err := os.MkdirTemp(base, demoFolderPattern)
	if err != nil {
		return demoHome{}, fmt.Errorf("make the folder of the demo in %s: %w [%s]", base, err, codeDemoHome)
	}
	h := demoHome{dir: dir, mark: rand.Text(), layout: config.Layout{Home: filepath.Join(dir, "home")}}
	marker := filepath.Join(dir, demoMarkerName)
	if err := os.WriteFile(marker, []byte(h.mark), 0o600); err != nil {
		// The folder is new and this run made it, so it may go.
		_ = os.Remove(marker)
		_ = os.Remove(dir)
		return demoHome{}, fmt.Errorf("mark the folder of the demo %s: %w [%s]", dir, err, codeDemoHome)
	}
	return h, nil
}

// remove removes the folder of the run. It removes nothing unless the
// folder holds the marker file with the text of this run, so it never
// removes a folder that this run did not make. On Windows a process that
// has just ended can hold a file open for a moment, so remove tries again a
// few times.
func (h demoHome) remove(ctx context.Context, sleep func(ctx context.Context, d time.Duration) error) error {
	data, err := os.ReadFile(filepath.Join(h.dir, demoMarkerName))
	if err != nil {
		return fmt.Errorf("the demo folder %s stays: its marker file cannot be read: %w", h.dir, err)
	}
	if h.mark == "" || string(data) != h.mark {
		return fmt.Errorf("the demo folder %s stays: its marker file is not the one of this run", h.dir)
	}
	for try := 1; ; try++ {
		err = os.RemoveAll(h.dir)
		if err == nil || try == demoRemoveTries || sleep(ctx, pollStep) != nil {
			break
		}
	}
	if err != nil {
		return fmt.Errorf("remove the demo folder %s: %w", h.dir, err)
	}
	return nil
}

// serveDemo runs the daemon of "spork serve --demo". The demo has a home
// folder of its own, made for this run and removed at its end. So it reads
// no setting, no saved fleet state and no lock of the real home folder, and
// it never meets the engines of a real daemon. The default ports belong to
// the real daemon, so the system chooses the ports unless a flag names them.
func (d *daemonDeps) serveDemo(cmd *cobra.Command, opts daemon.Options) error {
	home, err := newDemoHome(d.tempDir())
	if err != nil {
		return err
	}
	defer func() {
		// The context of the command has ended by now, and the cleanup
		// still needs its tries.
		if err := home.remove(context.WithoutCancel(cmd.Context()), d.sleep); err != nil {
			fmt.Fprintf(cmd.ErrOrStderr(), "spork: %v\n", err)
		}
	}()
	opts.Layout = home.layout
	opts.Config = config.Default()
	opts.Demo = true
	if opts.ControlPort == nil {
		systemPort := 0
		opts.ControlPort = &systemPort
	}
	if opts.GatewayPort == nil {
		systemPort := 0
		opts.GatewayPort = &systemPort
	}
	out, errOut := cmd.OutOrStdout(), cmd.ErrOrStderr()
	opts.Ready = func(ctx context.Context, info client.RunInfo) {
		writeDemoAddresses(out, info, home.layout.Home)
		d.demoSignIn(ctx, out, errOut, home.layout)
	}
	return d.runDaemon(cmd, opts)
}

// writeDemoAddresses prints where the demo daemon listens and where its
// home folder is.
func writeDemoAddresses(w io.Writer, info client.RunInfo, home string) {
	gateway := info.GatewayAddr
	if gateway == "" {
		gateway = "not running"
	}
	fmt.Fprintln(w, "Spork runs in demo mode, with a pretend engine and pretend models.")
	for _, row := range [][2]string{
		{"Workbench", "http://" + info.ControlAddr},
		{"Gateway", gateway},
		{"Home", home},
	} {
		fmt.Fprintf(w, "  %-10s %s\n", row[0], row[1])
	}
	fmt.Fprintln(w, "Press Ctrl+C to stop the demo. Spork then removes its home folder.")
}

// demoSignIn opens the workbench of the demo daemon in the browser, signed
// in, as "spork open" does. A failure does not stop the demo: the workbench
// still serves.
func (d *daemonDeps) demoSignIn(ctx context.Context, out, errOut io.Writer, layout config.Layout) {
	c, err := d.newClient(layout)
	if err == nil {
		defer c.Close()
		err = d.signIn(ctx, out, c, layout)
	}
	if err != nil {
		fmt.Fprintf(errOut, "spork: the workbench could not be opened signed in: %v. "+
			"To try again while the demo runs, set %s to its home folder and run 'spork open'.\n", err, config.EnvHome)
	}
}
