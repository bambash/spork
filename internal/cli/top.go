package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
)

const (
	// topEvery is the time between two frames.
	topEvery = time.Second
	// topMachineLimit is the longest wait for the profile of the machine. A
	// live view shows frames meanwhile.
	topMachineLimit = 10 * time.Second
	// topMachineWait is how long one frame waits for the profile.
	topMachineWait = 3 * time.Second
	// topMissLimit is the number of failed reads in a row, with an error that
	// is no answer of Spork, that ends the view.
	topMissLimit = 3
	// topSampleOld is the age from which a sample is not a current one. The
	// sampler takes one every two seconds.
	topSampleOld = 6 * time.Second
)

// topAPI is what spork top asks of the daemon. Every method only reads.
type topAPI interface {
	Fleet(ctx context.Context) ([]apitypes.Instance, error)
	FleetPolicy(ctx context.Context) (apitypes.FleetPolicy, error)
	Vitals(ctx context.Context) (apitypes.VitalsResponse, error)
	Machine(ctx context.Context) (apitypes.MachineProfile, error)
	UsageRequests(ctx context.Context) (apitypes.UsageRequestsResponse, error)
	Close()
}

// topDeps are the parts of spork top that tests replace.
type topDeps struct {
	layout     func() (config.Layout, error)
	api        func(config.Layout) (topAPI, error)
	now        func() time.Time
	isTerminal func(f any) bool
	open       func(io.Writer) (liveTerminal, error)
	size       func(io.Writer) (columns, rows int)
	watch      func(context.Context) (context.Context, func())
	next       func(context.Context) bool
	// machineWait is how long a frame that is printed once waits for the
	// profile of the machine.
	machineWait time.Duration
}

// defaultTopDeps returns the real dependencies.
func defaultTopDeps() *topDeps {
	serve := defaultServeDeps()
	return &topDeps{
		layout: serve.layout,
		api: func(layout config.Layout) (topAPI, error) {
			c, err := client.New(layout)
			if err != nil {
				return nil, err
			}
			return c, nil
		},
		now:         serve.now,
		isTerminal:  serve.isTerminal,
		open:        openLiveTerminal,
		size:        liveSize,
		watch:       untilEnd,
		next:        waitFor(topEvery),
		machineWait: topMachineWait,
	}
}

// newTopCmd builds spork top.
func newTopCmd(deps *topDeps) *cobra.Command {
	if deps == nil {
		deps = defaultTopDeps()
	}
	var once, asJSON bool
	cmd := &cobra.Command{
		Use:   "top",
		Short: "Show the memory and the loaded model live",
		Long: "Show the memory of the machine and the loaded model on one screen, renewed about once\n" +
			"a second. Spork must be running. Ctrl+C ends the view. The view only reads.\n\n" +
			"With --once, or when the output is not a terminal, the command prints one frame and\n" +
			"ends. With --json, each frame is one line of JSON, also in a pipe.",
		Args:              usageArgs(0, 0),
		ValidArgsFunction: cobra.NoFileCompletions,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runTop(commandContext(cmd), deps, once, asJSON, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	cmd.Flags().BoolVar(&once, "once", false, "print one frame and end")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print each frame as one line of JSON")
	return cmd
}

// runTop shows the machine and the loaded model. Ctrl+C ends a live view with
// exit code 130 and no text, as the other waits of the command line do.
func runTop(ctx context.Context, deps *topDeps, once, asJSON bool, stdout, stderr io.Writer) error {
	layout, err := deps.layout()
	if err != nil {
		return err
	}
	api, err := deps.api(layout)
	if err != nil {
		return apiError(err)
	}
	defer api.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	live := !once && (asJSON || deps.isTerminal(stdout))
	if !live {
		return topOnce(ctx, deps, api, asJSON, stdout)
	}
	ctx, stop := deps.watch(ctx)
	defer stop()
	if asJSON {
		return topJSONLoop(ctx, deps, api, stdout)
	}
	term, err := deps.open(stdout)
	if errors.Is(err, errNoLive) {
		// The read comes first: a Ctrl+C during it ends the command with no text.
		f, rerr := topReadOnce(ctx, deps, api)
		if ctx.Err() != nil {
			return exitOnly(exitInterrupted)
		}
		if rerr != nil {
			return rerr
		}
		fmt.Fprintln(stderr, "This terminal cannot redraw a screen, so spork top printed one frame.")
		return topPrintOnce(deps, f, false, stdout)
	}
	if err != nil {
		return err
	}
	feed := &topFeed{r: newTopReader(ctx, api, deps.now, pollCallTimeout)}
	frame := func(ctx context.Context, width int) ([]string, error) {
		f, fresh, err := feed.next(ctx)
		if err != nil {
			return nil, err
		}
		state := "Press Ctrl+C to stop."
		if !fresh {
			state = "Spork is busy. Still waiting."
		}
		return f.lines(width, topHead(f.at, state)), nil
	}
	reuse := func(io.Writer) (liveTerminal, error) { return term, nil }
	if err := runLive(ctx, stdout, reuse, deps.next, frame); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return exitOnly(exitInterrupted)
	}
	return nil
}

// topOnce prints one frame and returns. It reads the profile of the machine
// for a short time, so the line about the shared memory can appear.
func topOnce(ctx context.Context, deps *topDeps, api topAPI, asJSON bool, stdout io.Writer) error {
	f, err := topReadOnce(ctx, deps, api)
	if err != nil {
		return err
	}
	return topPrintOnce(deps, f, asJSON, stdout)
}

// topReadOnce reads one frame. It waits a short time for the profile of the machine.
func topReadOnce(ctx context.Context, deps *topDeps, api topAPI) (topFrame, error) {
	r := newTopReader(ctx, api, deps.now, serveCallTimeout)
	r.awaitMachine(ctx, deps.machineWait)
	f, err := r.read(ctx)
	if err != nil {
		return topFrame{}, topError(err, serveCallTimeout)
	}
	return f, nil
}

// topPrintOnce prints a frame. On a terminal, each line is cut to the window, as
// the live view cuts it. A pipe has no limit and keeps the full lines.
func topPrintOnce(deps *topDeps, f topFrame, asJSON bool, stdout io.Writer) error {
	if asJSON {
		return writeJSONLine(stdout, f.doc)
	}
	width := 0
	if deps.isTerminal(stdout) {
		if columns, _ := deps.size(stdout); columns > 0 {
			width = columns - 1
		}
	}
	for _, line := range f.lines(width, topHead(f.at, "")) {
		if _, err := fmt.Fprintln(stdout, cutCells(line, width)); err != nil {
			return err
		}
	}
	return nil
}

// topJSONLoop prints one line of JSON for each fresh frame until the context
// ends. A write that fails ends the loop with its error.
func topJSONLoop(ctx context.Context, deps *topDeps, api topAPI, stdout io.Writer) error {
	feed := &topFeed{r: newTopReader(ctx, api, deps.now, pollCallTimeout)}
	for {
		f, fresh, err := feed.next(ctx)
		if ctx.Err() != nil {
			return exitOnly(exitInterrupted)
		}
		if err != nil {
			return err
		}
		if fresh {
			if err := writeJSONLine(stdout, f.doc); err != nil {
				return err
			}
		}
		if !deps.next(ctx) {
			return exitOnly(exitInterrupted)
		}
	}
}

// topHead is the first line of a frame: the time of the frame, and a state.
func topHead(at time.Time, state string) string {
	head := "At " + at.Format("15:04:05")
	if state != "" {
		head += ". " + state
	}
	return head
}

// limited runs one call to the daemon with a time limit.
func limited[T any](ctx context.Context, limit time.Duration, call func(context.Context) (T, error)) (T, error) {
	cctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	return call(cctx)
}

// topError is the error of a first read that failed. A read that ran out of
// its time names the time of this command, not the one of a daemon call.
func topError(err error, limit time.Duration) error {
	if errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, client.ErrNoAnswer) {
		return lateError(limit)
	}
	return apiError(err)
}

// stopError is the error of a view whose daemon stopped while the view ran.
func stopError() error {
	return serveError{exit: exitNotRunning, code: codeNotRunning,
		message: "Spork stopped. Start it with spork start, then run this command again."}
}

// topReader reads the numbers of one frame from the routes of the daemon.
type topReader struct {
	api     topAPI
	now     func() time.Time
	limit   time.Duration
	machine chan *bool // gets one value: the machine shares its memory or not
	shared  *bool      // nil while it is not known

	// The speed that was read last, for one instance and one last use.
	speedOf   string
	speedUsed time.Time
	speed     *float64
}

// newTopReader starts the read of the profile of the machine. The answer waits
// in the reader until a read takes it.
func newTopReader(ctx context.Context, api topAPI, now func() time.Time, limit time.Duration) *topReader {
	machine := make(chan *bool, 1)
	go func() {
		machine <- machineShared(ctx, api)
	}()
	return &topReader{api: api, now: now, limit: limit, machine: machine}
}

// machineShared returns true when the CPU and the GPU share one memory, false
// when the GPU has its own, and nil when the profile does not say.
func machineShared(ctx context.Context, api topAPI) *bool {
	profile, err := limited(ctx, topMachineLimit, api.Machine)
	if err != nil {
		return nil
	}
	var shared bool
	switch profile.MemoryKind {
	case apitypes.MachineMemoryUnified:
		shared = true
	case apitypes.MachineMemoryDiscrete:
		shared = false
	default:
		return nil
	}
	return &shared
}

// awaitMachine waits for the profile of the machine for at most wait.
func (r *topReader) awaitMachine(ctx context.Context, wait time.Duration) {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case v := <-r.machine:
		r.shared = v
	case <-timer.C:
	case <-ctx.Done():
	}
}

// takeMachine takes the profile of the machine when it has arrived. It never waits.
func (r *topReader) takeMachine() {
	select {
	case v := <-r.machine:
		r.shared = v
	default:
	}
}

// read calls the routes of one frame. An error of the instances or of the
// vitals is the error of the frame. An error of the policy makes the pinned
// state unknown.
func (r *topReader) read(ctx context.Context) (topFrame, error) {
	fleet, err := limited(ctx, r.limit, r.api.Fleet)
	if err != nil {
		return topFrame{}, err
	}
	vitals, err := limited(ctx, r.limit, r.api.Vitals)
	if err != nil {
		return topFrame{}, err
	}
	policy, perr := limited(ctx, r.limit, r.api.FleetPolicy)
	r.takeMachine()
	at := r.now()

	f := topFrame{at: at, fleet: fleet, rows: topRows(fleet)}
	f.doc.At = at.UTC()
	f.doc.Models = make([]topModel, 0, len(f.rows))
	for _, in := range f.rows {
		m := topModel{
			Instance:  in.ID,
			Model:     in.Model,
			ModelName: in.ModelName,
			Recipe:    optString(in.Recipe),
			State:     string(in.State),
			Progress:  in.Progress,
			InFlight:  in.InFlight,
		}
		if perr == nil {
			pinned := slices.Contains(policy.Pinned, in.Model)
			m.Pinned = &pinned
		}
		if in.Failure != nil && in.Failure.Code != "" {
			code := in.Failure.Code
			m.FailureCode = &code
		}
		if in.State == apitypes.InstanceReady {
			m.LastSpeed = r.lastSpeed(ctx, in)
		}
		f.doc.Models = append(f.doc.Models, m)
	}

	f.doc.Memory = topMemory{Shared: r.shared}
	if s := vitals.Sample; s != nil {
		sampled := s.At.UTC()
		f.doc.Memory.SampledAt = &sampled
		f.sampleAge = max(at.Sub(s.At), 0)
		f.linux = s.Memory.System == apitypes.MemorySystemLinux
		f.doc.Memory.GPU = usedAndFree(s.GPU.MemoryUsedBytes, s.GPU.MemoryTotalBytes)
		f.doc.Memory.RAM = freeAndTotal(s.Memory.AvailableBytes, s.Memory.TotalBytes)
	} else {
		f.doc.Memory.GPU = usedAndFree(nil, nil)
		f.doc.Memory.RAM = freeAndTotal(nil, nil)
	}
	return f, nil
}

// lastSpeed returns the speed of the last streamed reply of a ready instance.
// The request log is read only when the last use of the instance changed. On
// an error, it returns the speed that was kept for this instance, or nil.
func (r *topReader) lastSpeed(ctx context.Context, in apitypes.Instance) *float64 {
	if in.LastUsedAt == nil || in.ReadyAt == nil {
		return nil
	}
	if in.ID == r.speedOf && in.LastUsedAt.Equal(r.speedUsed) {
		return r.speed
	}
	resp, err := limited(ctx, r.limit, r.api.UsageRequests)
	if err != nil {
		if in.ID == r.speedOf {
			return r.speed
		}
		return nil
	}
	r.speedOf, r.speedUsed, r.speed = in.ID, *in.LastUsedAt, speedIn(resp.Requests, in)
	return r.speed
}

// speedIn returns the speed of the newest reply of the instance that has a
// speed. A reply that has none is skipped: a reply that is not a stream, a reply
// whose first token is a tool call, and a reply with fewer than two output tokens.
// A request counts by its end: a request that loaded the model began before the
// model was ready. Two models can share a served name, so a reply that ended
// before this instance was ready is of another one.
func speedIn(reqs []apitypes.UsageRequest, in apitypes.Instance) *float64 {
	name := in.ServedName
	if name == "" {
		name = in.Model
	}
	for _, q := range reqs {
		end := q.At.Add(time.Duration(q.TotalSeconds * float64(time.Second)))
		if q.Model == name && !end.Before(*in.ReadyAt) && q.DecodeTokensPerSecond != nil {
			return q.DecodeTokensPerSecond
		}
	}
	return nil
}

// topFeed gives the frames of a live view. A read that does not work keeps
// the last frame on the screen.
type topFeed struct {
	r      *topReader
	misses int
	shown  bool
	last   topFrame
}

// next returns the frame to show. fresh is false when the read did not work
// and the last frame stays.
func (f *topFeed) next(ctx context.Context) (frame topFrame, fresh bool, err error) {
	got, rerr := f.r.read(ctx)
	if rerr == nil {
		f.misses = 0
		f.shown = true
		f.last = got
		return got, true, nil
	}
	if ctx.Err() != nil {
		return topFrame{}, false, ctx.Err()
	}
	if !f.shown {
		return topFrame{}, false, topError(rerr, f.r.limit)
	}
	if errors.Is(rerr, client.ErrNotRunning) {
		return topFrame{}, false, stopError()
	}
	if noAnswer(rerr) {
		return f.last, false, nil
	}
	var ce *client.Error
	if errors.As(rerr, &ce) && ce.Code != "" {
		return topFrame{}, false, apiError(rerr)
	}
	f.misses++
	if f.misses >= topMissLimit {
		return topFrame{}, false, apiError(rerr)
	}
	return f.last, false, nil
}

// topRows returns the instances that a frame lists: the ones that spork unload
// can name. When there is none and the newest instance failed, that one.
func topRows(fleet []apitypes.Instance) []apitypes.Instance {
	var rows []apitypes.Instance
	for _, in := range fleet {
		if unloadable(in) {
			rows = append(rows, in)
		}
	}
	if len(rows) == 0 && len(fleet) > 0 && isEnded(fleet[0]) && fleet[0].Failure != nil {
		rows = append(rows, fleet[0])
	}
	return rows
}
