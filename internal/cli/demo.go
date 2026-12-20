package cli

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/daemon"
	"github.com/bambash/spork/internal/winsys"
)

const (
	// demoFolderPrefix starts the name of the folder of a demo run.
	demoFolderPrefix = "spork-demo-"
	// demoFolderPattern names the folder of a demo run in the temporary
	// folder of the system. The system puts a random part at the star.
	demoFolderPattern = demoFolderPrefix + "*"
	// demoStaleAge is the least age of the marker file of a demo folder that
	// a later demo removes. A younger folder can belong to a demo that is
	// still starting and does not hold the lock of its home yet.
	demoStaleAge = 10 * time.Minute
	// demoMarkerMaxBytes is the largest marker file that a later demo
	// accepts. The marker of a run holds a short random text.
	demoMarkerMaxBytes = 256
	// demoMarkerName is the file that marks the folder of a demo run. It
	// holds a random text that only the run that made the folder knows.
	demoMarkerName = "spork-demo.marker"
	// demoRemoveTries is how many times the cleanup tries to remove the
	// folder of a demo run.
	demoRemoveTries = 10
	// demoHomeName is the name of the home folder of the demo daemon in the
	// folder of a demo run.
	demoHomeName = "home"
	// demoMarkerLength is the number of characters of the marker text. The
	// marker holds rand.Text, which writes 128 random bits in base 32: 26
	// characters from A-Z and 2-7.
	demoMarkerLength = 26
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

// removeStaleDemoHomes removes the folders of earlier demo runs in base that
// ended without their cleanup, for example when their terminal was closed.
// It returns the folders that it removed. It never fails: a folder that it
// cannot judge or remove stays for a later start, and it is left whole.
//
// A folder goes only when all of these hold:
//   - its name starts with demoFolderPrefix, and it is a folder, not a link
//     or a junction;
//   - staleDemoFolder accepts it.
//
// The home goes first and the folder with the marker last, so a folder whose
// files a process still holds keeps its marker, and a later start tries
// again.
func removeStaleDemoHomes(base string, now time.Time) []string {
	if !filepath.IsAbs(base) {
		return nil
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil
	}
	var removed []string
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), demoFolderPrefix) || e.Type() != fs.ModeDir {
			continue
		}
		dir := filepath.Join(base, e.Name())
		if !staleDemoFolder(dir, now) {
			continue
		}
		if os.RemoveAll(filepath.Join(dir, demoHomeName)) != nil || os.RemoveAll(dir) != nil {
			continue
		}
		removed = append(removed, dir)
	}
	return removed
}

// staleDemoFolder reports whether dir is the folder of a demo run that ended
// without its cleanup. All of these must hold:
//   - the marker file is a regular file of 1 to demoMarkerMaxBytes bytes,
//     last changed at least demoStaleAge before now, and its whole content
//     has the shape that newDemoHome writes (see demoMarkerShaped);
//   - the entries of dir are the marker file and the home folder, and no
//     other entry;
//   - no process holds the lock of the home: the lock file is missing, or
//     it is a regular file that LockFile can lock. The lock is released at
//     once.
//
// A folder that fails any of these holds nothing that staleDemoFolder can
// prove Spork made, so the caller must leave the whole folder.
func staleDemoFolder(dir string, now time.Time) bool {
	markerPath := filepath.Join(dir, demoMarkerName)
	info, err := os.Lstat(markerPath)
	if err != nil || !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > demoMarkerMaxBytes ||
		now.Sub(info.ModTime()) < demoStaleAge {
		return false
	}
	marker, err := os.ReadFile(markerPath)
	if err != nil || !demoMarkerShaped(marker) {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.Name() != demoMarkerName && e.Name() != demoHomeName {
			return false
		}
	}
	lock := config.Layout{Home: filepath.Join(dir, demoHomeName)}.DaemonLock()
	switch info, err := os.Lstat(lock); {
	case errors.Is(err, fs.ErrNotExist):
		return true
	case err != nil || !info.Mode().IsRegular():
		return false
	}
	unlock, err := winsys.LockFile(lock)
	if err != nil {
		return false
	}
	return unlock() == nil
}

// demoMarkerShaped reports whether text has the shape of a marker that
// newDemoHome writes: demoMarkerLength characters, each one A-Z or 2-7.
func demoMarkerShaped(text []byte) bool {
	if len(text) != demoMarkerLength {
		return false
	}
	for _, c := range text {
		if (c < 'A' || c > 'Z') && (c < '2' || c > '7') {
			return false
		}
	}
	return true
}

// serveDemo runs the daemon of "spork serve --demo". The demo has a home
// folder of its own, made for this run and removed at its end. So it reads
// no setting, no saved fleet state and no lock of the real home folder, and
// it never meets the engines of a real daemon. The default ports belong to
// the real daemon, so the system chooses the ports unless a flag names them.
// A folder of an earlier run that ended without its cleanup goes first: see
// removeStaleDemoHomes.
func (d *daemonDeps) serveDemo(cmd *cobra.Command, opts daemon.Options) error {
	base := d.tempDir()
	for _, dir := range removeStaleDemoHomes(base, d.now()) {
		fmt.Fprintf(cmd.ErrOrStderr(), "spork: removed the folder of an earlier demo that did not end cleanly: %s\n", dir)
	}
	home, err := newDemoHome(base)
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
	// The daemon watches for a stop request only after Ready returns, and
	// the sign-in waits for the browser. So the sign-in runs beside the
	// daemon, and it ends before the folder of the run goes.
	var signIn sync.WaitGroup
	endSignIn := func() {}
	opts.Ready = func(ctx context.Context, info client.RunInfo) {
		writeDemoAddresses(out, info, home.layout.Home)
		signInCtx, cancel := context.WithCancel(ctx)
		endSignIn = cancel
		signIn.Go(func() { d.demoSignIn(signInCtx, out, errOut, home.layout) })
	}
	err = d.runDaemon(cmd, opts)
	endSignIn()
	signIn.Wait()
	return err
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
