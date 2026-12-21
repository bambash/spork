package fleet

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/fake"
	"github.com/bambash/spork/internal/proc"
)

func TestStartReturnsTheInstanceInTheStateStarting(t *testing.T) {
	h := newHarness(t)
	got := h.start(nil)

	if !regexp.MustCompile(`^i-[a-z2-7]{8}$`).MatchString(got.ID) {
		t.Errorf("ID = %q, want i- and eight lower-case letters and digits", got.ID)
	}
	specs := h.procs.specs()
	if len(specs) != 1 {
		t.Fatalf("started %d processes, want 1", len(specs))
	}
	want := apitypes.Instance{
		ID:                  got.ID,
		Engine:              "fake",
		EngineName:          "Fake engine",
		Model:               demoModel,
		ModelName:           "Mirepoix 9B",
		ServedName:          "mirepoix-9b",
		State:               apitypes.InstanceStarting,
		Port:                testPortMin,
		PID:                 40001,
		StartedAt:           testStart(),
		ReadyTimeoutSeconds: 14,
		ContextLength:       32768,
		Settings:            map[string]any{},
		SettingSources:      map[string]string{},
		LeftOut:             []apitypes.LaunchProblem{},
		CommandLine:         engine.CommandLine(engine.LaunchPlan{Executable: specs[0].Program, Args: specs[0].Args}),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("instance = %+v, want %+v", got, want)
	}
	if now := h.get(got.ID); !reflect.DeepEqual(now, want) {
		t.Errorf("Get = %+v, want %+v", now, want)
	}
	if list := h.m.List(); !reflect.DeepEqual(list, []apitypes.Instance{want}) {
		t.Errorf("List = %+v, want the one instance", list)
	}
	// Start does not wait for the load: no time has passed.
	if now := h.clock.Now(); !now.Equal(testStart()) {
		t.Errorf("Start let %s pass, want no time", now.Sub(testStart()))
	}

	// The first event is the instance as Start returned it.
	h.wantStates(got.ID, apitypes.InstanceStarting)
	if events := h.events.all(got.ID); !reflect.DeepEqual(events[0], want) {
		t.Errorf("the first event = %+v, want %+v", events[0], want)
	}

	// An instance that loads is in use, and serves nothing yet.
	wantUse := []Use{{InstanceID: got.ID, Engine: engine.Fake, Root: filepath.Dir(h.self)}}
	if use := h.m.InUse(); !reflect.DeepEqual(use, wantUse) {
		t.Errorf("InUse = %+v, want %+v", use, wantUse)
	}
	if serving := h.m.Serving(); len(serving) != 0 {
		t.Errorf("Serving = %v, want nothing before the model is ready", serving)
	}
}

func TestStartRunsThePlanOfTheAdapter(t *testing.T) {
	h := newHarness(t)
	got := h.start(map[string]any{"load-time": 0.5, "speed": 80})

	specs := h.procs.specs()
	if len(specs) != 1 {
		t.Fatalf("%d processes were started, want 1", len(specs))
	}
	spec := specs[0]
	dir := filepath.Join(h.layout.InstancesDir(), got.ID)
	if spec.Program != h.self {
		t.Errorf("program = %q, want the Spork program %q", spec.Program, h.self)
	}
	if spec.Dir != dir {
		t.Errorf("working directory = %q, want the instance folder %q", spec.Dir, dir)
	}
	if want := filepath.Join(h.layout.LogsDir(), proc.LogName(demoModel, testStart())); spec.LogFile != want {
		t.Errorf("log file = %q, want %q", spec.LogFile, want)
	}
	if want := []string{"PATH=" + filepath.Join(h.layout.Home, "pretend-bin")}; !slices.Equal(spec.Env, want) {
		t.Errorf("environment = %q, want %q", spec.Env, want)
	}
	// The options of the caller come first, and what Spork decides comes
	// last: the engine listens on 127.0.0.1 and on the port of the fleet.
	wantArgs := []string{
		fake.Command, "--context", "32768", "--load-time", "0.5", "--speed", "80",
		"--model", "mirepoix-9b", "--key-file", filepath.Join(dir, engine.KeyFileName),
		"--host", "127.0.0.1", "--port", "40100",
	}
	if !slices.Equal(spec.Args, wantArgs) {
		t.Errorf("arguments = %q, want %q", spec.Args, wantArgs)
	}
	if got.ReadyTimeoutSeconds != 11 {
		t.Errorf("ready timeout = %v s, want the 11 s of the plan", got.ReadyTimeoutSeconds)
	}

	// The key is 32 random bytes as base64url text, and it is in the key
	// file of the instance folder and nowhere in the arguments.
	key := h.keyOf(got.ID)
	if !regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`).MatchString(key) {
		t.Errorf("the key has %d characters, want 43 of the base64url alphabet", len(key))
	}
	for _, arg := range spec.Args {
		if strings.Contains(arg, key) {
			t.Error("an argument of the process holds the key")
		}
	}
	for _, entry := range spec.Env {
		if strings.Contains(entry, key) {
			t.Error("the environment of the process holds the key")
		}
	}
}

func TestEveryStartHasItsOwnIDAndKey(t *testing.T) {
	h := newHarness(t)
	ids, keys := map[string]bool{}, map[string]bool{}
	for range 3 {
		got := h.start(nil)
		ids[got.ID], keys[h.keyOf(got.ID)] = true, true
		if err := h.m.Stop(t.Context(), got.ID); err != nil {
			t.Fatalf("Stop: %v", err)
		}
	}
	if len(ids) != 3 || len(keys) != 3 {
		t.Errorf("3 starts gave %d IDs and %d keys, want 3 of each", len(ids), len(keys))
	}
}

func TestStartTakesTheFirstFreePort(t *testing.T) {
	h := newHarness(t)
	h.busyPorts[testPortMin] = true
	h.busyPorts[testPortMin+1] = true
	if got := h.start(nil); got.Port != testPortMin+2 {
		t.Errorf("port = %d, want %d: the first one that is free", got.Port, testPortMin+2)
	}
}

func TestStartWithNoFreePort(t *testing.T) {
	h := newHarness(t)
	for port := testPortMin; port <= testPortMax; port++ {
		h.busyPorts[port] = true
	}
	_, err := h.m.Start(t.Context(), StartRequest{Model: demoModel})
	coded := wantCode(t, err, apitypes.CodeNoFreePort)
	if coded.Detail["port_min"] != testPortMin || coded.Detail["port_max"] != testPortMax {
		t.Errorf("detail = %v, want the range of ports", coded.Detail)
	}
	h.wantNothingLeft()
}

func TestStartOfAModelThatIsNotThere(t *testing.T) {
	h := newHarness(t)
	_, err := h.m.Start(t.Context(), StartRequest{Model: "demo-nothing"})
	coded := wantCode(t, err, apitypes.CodeModelNotFound)
	if coded.Detail["model"] != "demo-nothing" {
		t.Errorf("detail = %v, want the model", coded.Detail)
	}
	if !errors.Is(err, ErrModelNotFound) {
		t.Errorf("error = %v, want it to wrap ErrModelNotFound", err)
	}
	h.wantNothingLeft()
}

// failingModels is a model source that cannot answer.
type failingModels struct{ err error }

func (f failingModels) List(context.Context) ([]ModelEntry, error) { return nil, f.err }

func (f failingModels) Resolve(context.Context, string) (ModelEntry, error) {
	return ModelEntry{}, f.err
}

func TestStartWithAModelSourceThatFails(t *testing.T) {
	cause := errors.New("the pretend library cannot be read")
	h := newHarness(t, func(d *Deps) { d.Models = failingModels{err: cause} })
	_, err := h.m.Start(t.Context(), StartRequest{Model: demoModel})
	if !errors.Is(err, cause) || CodeOf(err) != "" {
		t.Errorf("error = %v with the code %q, want the cause and no code", err, CodeOf(err))
	}
	if _, err := h.m.Models(t.Context()); !errors.Is(err, cause) {
		t.Errorf("Models: error = %v, want the cause", err)
	}
	h.wantNothingLeft()
}

func TestStartOfAModelWhoseEngineSporkCannotStart(t *testing.T) {
	model := ModelEntry{
		Engine: "basalt",
		Ref:    engine.ModelRef{ID: "pretend-granite-4b", Name: "granite-4b", Format: engine.FormatFake},
		Title:  "Granite 4B",
	}
	models, err := NewStaticModels([]ModelEntry{model})
	if err != nil {
		t.Fatal(err)
	}

	t.Run("no adapter", func(t *testing.T) {
		h := newHarness(t, func(d *Deps) { d.Models = models })
		_, err := h.m.Start(t.Context(), StartRequest{Model: "pretend-granite-4b"})
		coded := wantCode(t, err, apitypes.CodeEngineUnknown)
		if coded.Detail["engine"] != "basalt" {
			t.Errorf("detail = %v, want the engine", coded.Detail)
		}
		h.wantNothingLeft()
	})

	t.Run("no copy of the engine", func(t *testing.T) {
		none, err := NewStaticInstalls()
		if err != nil {
			t.Fatal(err)
		}
		h := newHarness(t, func(d *Deps) { d.Installs = none })
		_, err = h.m.Start(t.Context(), StartRequest{Model: demoModel})
		coded := wantCode(t, err, apitypes.CodeEngineUnknown)
		if coded.Detail["engine"] != "fake" {
			t.Errorf("detail = %v, want the engine", coded.Detail)
		}
		if !errors.Is(err, ErrNotInstalled) {
			t.Errorf("error = %v, want it to wrap ErrNotInstalled", err)
		}
		h.wantNothingLeft()
	})
}

// failingInstalls is a source of engine copies that cannot answer.
type failingInstalls struct{ err error }

func (f failingInstalls) Installation(context.Context, engine.ID) (engine.Installation, engine.Capabilities, error) {
	return engine.Installation{}, engine.Capabilities{}, f.err
}

func TestStartWithASourceOfEngineCopiesThatFails(t *testing.T) {
	cause := errors.New("the pretend engine folder cannot be read")
	h := newHarness(t, func(d *Deps) { d.Installs = failingInstalls{err: cause} })
	_, err := h.m.Start(t.Context(), StartRequest{Model: demoModel})
	if !errors.Is(err, cause) || CodeOf(err) != "" {
		t.Errorf("error = %v with the code %q, want the cause and no code", err, CodeOf(err))
	}
	h.wantNothingLeft()
}

func TestStartRefusesLaunchSettingsThatTheEngineDoesNotTake(t *testing.T) {
	tests := []struct {
		name       string
		options    map[string]any
		engineCode engine.Code
		key        string
	}{
		{"an option that Spork sets itself", map[string]any{"port": 9}, engine.CodeOptionManaged, "port"},
		{"an option that no recipe may set", map[string]any{"api-key": "pretend"}, engine.CodeOptionRefused, "api-key"},
		{"an option that the engine does not know", map[string]any{"turbo": true}, engine.CodeOptionUnknown, "turbo"},
		{"a value of the wrong kind", map[string]any{"load-time": "soon"}, engine.CodeOptionValueInvalid, "load-time"},
		{"a value that is no plain value", map[string]any{"speed": []any{1, 2}}, engine.CodeOptionValueInvalid, "speed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			_, err := h.m.Start(t.Context(), StartRequest{Model: demoModel, Options: tt.options})
			coded := wantCode(t, err, apitypes.CodeLaunchRefused)
			if coded.Detail["engine_code"] != string(tt.engineCode) || coded.Detail["key"] != tt.key {
				t.Errorf("detail = %v, want the engine code %s and the key %s", coded.Detail, tt.engineCode, tt.key)
			}
			problems, ok := coded.Detail["problems"].([]apitypes.LaunchProblem)
			if !ok || len(problems) == 0 || problems[0].Code != string(tt.engineCode) || problems[0].Message == "" {
				t.Errorf("problems = %#v, want the problem of the engine first", coded.Detail["problems"])
			}
			if !engine.HasCode(err, tt.engineCode) {
				t.Errorf("error = %v, want it to wrap the error of the engine", err)
			}
			if len(h.procs.specs()) != 0 {
				t.Error("a process was started for settings that the engine refuses")
			}
			h.wantNothingLeft()
		})
	}
}

func TestStartReportsEveryRefusedSetting(t *testing.T) {
	h := newHarness(t)
	_, err := h.m.Start(t.Context(), StartRequest{Model: demoModel, Options: map[string]any{"host": "0.0.0.0", "script": "run.sh"}})
	coded := wantCode(t, err, apitypes.CodeLaunchRefused)
	problems, _ := coded.Detail["problems"].([]apitypes.LaunchProblem)
	var keys []string
	for _, p := range problems {
		keys = append(keys, p.Key)
	}
	slices.Sort(keys)
	if !slices.Equal(keys, []string{"host", "script"}) {
		t.Errorf("problems name the keys %q, want host and script", keys)
	}
	for _, p := range problems {
		if !strings.Contains(coded.Message, p.Message) {
			t.Errorf("the message %q does not hold the problem %q", coded.Message, p.Message)
		}
	}
	h.wantNothingLeft()
}

// A plan that was masked for a print, or read back from a file, holds the
// mask in the place of the key. An engine must never start from it.
func TestStartRefusesAMaskedPlan(t *testing.T) {
	script := &scriptedEngine{plan: engine.MaskSecrets}
	h := newHarness(t, scripted(t, script))
	_, err := h.m.Start(t.Context(), StartRequest{Model: demoModel})
	coded := wantCode(t, err, apitypes.CodeLaunchRefused)
	if coded.Detail["engine_code"] != string(engine.CodePlanInvalid) {
		t.Errorf("detail = %v, want the code of a plan that breaks a rule", coded.Detail)
	}
	if len(h.procs.specs()) != 0 {
		t.Error("a process was started from a masked plan")
	}
	h.wantNothingLeft()
}

// A plan with the key among its arguments would put the key into the
// process list of the system.
func TestStartRefusesAPlanWithTheKeyInAnArgument(t *testing.T) {
	script := &scriptedEngine{plan: func(plan engine.LaunchPlan) engine.LaunchPlan {
		plan.Args = append([]string{plan.Args[0], "--speed", plan.Secrets[0].Reveal()}, plan.Args[1:]...)
		return plan
	}}
	h := newHarness(t, scripted(t, script))
	_, err := h.m.Start(t.Context(), StartRequest{Model: demoModel})
	coded := wantCode(t, err, apitypes.CodeLaunchRefused)
	if coded.Detail["engine_code"] != string(engine.CodePlanInvalid) {
		t.Errorf("detail = %v, want the code of a plan that breaks a rule", coded.Detail)
	}
	if len(h.procs.specs()) != 0 {
		t.Error("a process was started with the key in an argument")
	}
	h.wantNothingLeft()
}

func TestStartWithARandomSourceThatFails(t *testing.T) {
	cause := errors.New("the pretend random source is dry")
	tests := map[string]func() *limitedRandom{
		// The ID takes the first five bytes, and the key the next 32.
		"at the ID":  func() *limitedRandom { return &limitedRandom{left: 0, err: cause} },
		"at the key": func() *limitedRandom { return &limitedRandom{left: idBytes, err: cause} },
	}
	for name, source := range tests {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, func(d *Deps) { d.Rand = source() })
			_, err := h.m.Start(t.Context(), StartRequest{Model: demoModel})
			if !errors.Is(err, cause) || CodeOf(err) != "" {
				t.Errorf("error = %v with the code %q, want the cause and no code", err, CodeOf(err))
			}
			h.wantNothingLeft()
		})
	}
}

// limitedRandom gives left bytes and then fails.
type limitedRandom struct {
	left int
	err  error
}

func (r *limitedRandom) Read(p []byte) (int, error) {
	if r.left == 0 {
		return 0, r.err
	}
	n := min(len(p), r.left)
	for i := range n {
		p[i] = byte(r.left - i)
	}
	r.left -= n
	return n, nil
}

func TestStartMakesANewIDWhenOneIsTaken(t *testing.T) {
	// The random source gives the same five bytes twice, and then others.
	repeat := &sequenceRandom{chunks: [][]byte{
		{1, 2, 3, 4, 5}, make([]byte, keyBytes),
		{1, 2, 3, 4, 5}, {9, 8, 7, 6, 5}, make([]byte, keyBytes),
	}}
	h := newHarness(t, func(d *Deps) { d.Rand = repeat })
	first := h.start(nil)
	if err := h.m.Stop(t.Context(), first.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	second := h.start(nil)
	if second.ID == first.ID {
		t.Errorf("the second instance has the ID %s of the first", second.ID)
	}
	if len(h.m.List()) != 2 {
		t.Errorf("List holds %d instances, want 2", len(h.m.List()))
	}
}

// sequenceRandom gives its chunks, one for each read.
type sequenceRandom struct {
	chunks [][]byte
}

func (r *sequenceRandom) Read(p []byte) (int, error) {
	if len(r.chunks) == 0 {
		return 0, errors.New("the test gave no more random bytes")
	}
	n := copy(p, r.chunks[0])
	if n == len(r.chunks[0]) {
		r.chunks = r.chunks[1:]
	} else {
		r.chunks[0] = r.chunks[0][n:]
	}
	return n, nil
}

func TestStartGivesUpWhenEveryIDIsTaken(t *testing.T) {
	h := newHarness(t, func(d *Deps) { d.Rand = strings.NewReader(strings.Repeat("\x00", 4096)) })
	// The folder of the ID that the source gives is there already.
	taken := filepath.Join(h.layout.InstancesDir(), idPrefix+"aaaaaaaa")
	if err := os.MkdirAll(taken, 0o700); err != nil {
		t.Fatal(err)
	}
	_, err := h.m.Start(t.Context(), StartRequest{Model: demoModel})
	if err == nil || CodeOf(err) != "" {
		t.Fatalf("error = %v with the code %q, want an error with no code", err, CodeOf(err))
	}
	if names := h.instanceFolders(); !slices.Equal(names, []string{idPrefix + "aaaaaaaa"}) {
		t.Errorf("the folder of the instances holds %q, want the one folder that was there", names)
	}
	if len(h.procs.specs()) != 0 || len(h.m.List()) != 0 {
		t.Error("a start with no ID left a process or an instance")
	}
}

func TestStartThatCannotMakeTheInstanceFolder(t *testing.T) {
	h := newHarness(t)
	// A file is where the folder of the instances must be.
	if err := os.WriteFile(h.layout.InstancesDir(), []byte("not a folder"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := h.m.Start(t.Context(), StartRequest{Model: demoModel})
	if err == nil || CodeOf(err) != "" {
		t.Fatalf("error = %v with the code %q, want an error with no code", err, CodeOf(err))
	}
	if len(h.procs.specs()) != 0 || len(h.m.List()) != 0 || h.events.count() != 0 {
		t.Error("a start with no folder left a process, an instance or an event")
	}
}

func TestStartWhenTheProcessDoesNotStart(t *testing.T) {
	h := newHarness(t)
	cause := errors.New("the pretend program is not there")
	h.procs.set(func(p *fakeProcs) { p.startErr = cause })
	_, err := h.m.Start(t.Context(), StartRequest{Model: demoModel})
	if !errors.Is(err, cause) || CodeOf(err) != "" {
		t.Errorf("error = %v with the code %q, want the cause and no code", err, CodeOf(err))
	}
	if len(h.procs.stops()) != 0 {
		t.Error("the fleet stopped a process that never started")
	}
	h.wantNothingLeft()

	// The place for a start is free again.
	h.procs.set(func(p *fakeProcs) { p.startErr = nil })
	h.start(nil)
}

func TestStartWhenTheStateCannotBeSaved(t *testing.T) {
	h := newHarness(t)
	// A folder is where the state file must be, so no file can replace it.
	if err := os.Mkdir(h.statePath(), 0o700); err != nil {
		t.Fatal(err)
	}
	_, err := h.m.Start(t.Context(), StartRequest{Model: demoModel})
	if err == nil || CodeOf(err) != "" {
		t.Fatalf("error = %v with the code %q, want an error with no code", err, CodeOf(err))
	}

	// The process had started. The fleet ended it at once, with no grace
	// time, and as a root that the process manager started.
	if len(h.procs.specs()) != 1 {
		t.Fatalf("%d processes were started, want 1", len(h.procs.specs()))
	}
	stops := h.procs.stops()
	if len(stops) != 1 {
		t.Fatalf("%d stops, want 1", len(stops))
	}
	wantOpts := proc.StopOptions{Helper: []string{h.self, stopHelperCommand}, FromStart: true}
	if !reflect.DeepEqual(stops[0].opts, wantOpts) {
		t.Errorf("stop options = %+v, want %+v", stops[0].opts, wantOpts)
	}
	h.wantNothingLeft()

	if err := os.Remove(h.statePath()); err != nil {
		t.Fatal(err)
	}
	h.start(nil)
}

// The process of a failed start must end also when the caller has gone
// away: that is one reason for a start to fail.
func TestAFailedStartEndsItsProcessAlsoWhenTheCallerIsGone(t *testing.T) {
	h := newHarness(t)
	if err := os.Mkdir(h.statePath(), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	h.procs.set(func(p *fakeProcs) { p.chatter = func(string) []string { cancel(); return nil } })
	if _, err := h.m.Start(ctx, StartRequest{Model: demoModel}); err == nil {
		t.Fatal("Start gave no error")
	}
	if h.procs.running() != 0 {
		t.Error("the process of the failed start still runs")
	}
	h.wantNothingLeft()
}

func TestStartWhileAnotherInstanceIsInUse(t *testing.T) {
	h := newHarness(t)
	first := h.start(nil)
	busy := func(state apitypes.InstanceState) {
		t.Helper()
		if got := h.get(first.ID).State; got != state {
			t.Fatalf("state = %s, want %s", got, state)
		}
		_, err := h.m.Start(t.Context(), StartRequest{Model: "demo-brioche-27b"})
		coded := wantCode(t, err, apitypes.CodeBusy)
		if coded.Detail["instance"] != first.ID {
			t.Errorf("in the state %s: detail = %v, want the instance %s", state, coded.Detail, first.ID)
		}
	}

	busy(apitypes.InstanceStarting)
	h.untilState(first.ID, apitypes.InstanceLoading)
	busy(apitypes.InstanceLoading)
	h.untilState(first.ID, apitypes.InstanceReady)
	busy(apitypes.InstanceReady)

	// The stop is held, so the instance stays in the state stopping.
	gate := make(chan struct{})
	h.procs.set(func(p *fakeProcs) { p.stopGate = gate })
	if _, err := h.m.RequestStop(first.ID); err != nil {
		t.Fatalf("RequestStop: %v", err)
	}
	busy(apitypes.InstanceStopping)
	close(gate)
	h.ended(first.ID)

	// One process was started in all that time, and the place is free now.
	if n := len(h.procs.specs()); n != 1 {
		t.Errorf("%d processes were started, want 1", n)
	}
	second, err := h.m.Start(t.Context(), StartRequest{Model: "demo-brioche-27b"})
	if err != nil {
		t.Fatalf("Start after the stop: %v", err)
	}
	if list := h.m.List(); len(list) != 2 || list[0].ID != second.ID || list[1].ID != first.ID {
		t.Errorf("List = %+v, want the new instance first and the old one after it", list)
	}
}

func TestStartWhileAnotherStartIsUnderWay(t *testing.T) {
	h := newHarness(t)
	gate := make(chan struct{})
	h.procs.set(func(p *fakeProcs) { p.startGate = gate })

	type result struct {
		instance apitypes.Instance
		err      error
	}
	first := make(chan result, 1)
	go func() {
		instance, err := h.m.Start(context.Background(), StartRequest{Model: demoModel})
		first <- result{instance, err}
	}()
	h.eventually("the first start to reach the process", func() bool { return len(h.procs.specs()) == 1 })

	// The first start has no instance to show yet. The second one fails all
	// the same, and names no instance.
	_, err := h.m.Start(t.Context(), StartRequest{Model: demoModel})
	coded := wantCode(t, err, apitypes.CodeBusy)
	if len(coded.Detail) != 0 {
		t.Errorf("detail = %v, want none while the other start has no instance", coded.Detail)
	}
	if len(h.m.List()) != 0 {
		t.Errorf("List = %+v, want nothing before the first start is done", h.m.List())
	}

	close(gate)
	got := <-first
	if got.err != nil {
		t.Fatalf("the first start: %v", got.err)
	}
	if n := len(h.procs.specs()); n != 1 {
		t.Errorf("%d processes were started, want 1", n)
	}
}

func TestStartOnAClosedFleet(t *testing.T) {
	h := newHarness(t)
	h.close()
	_, err := h.m.Start(t.Context(), StartRequest{Model: demoModel})
	if !errors.Is(err, ErrClosed) {
		t.Errorf("error = %v, want ErrClosed", err)
	}
	h.wantNothingLeft()
}

// A fleet that closes while a start is under way does not show the start as
// an instance, and leaves no process of it.
func TestCloseWhileAStartIsUnderWay(t *testing.T) {
	h := newHarness(t)
	gate := make(chan struct{})
	h.procs.set(func(p *fakeProcs) { p.startGate = gate })
	failed := make(chan error, 1)
	go func() {
		_, err := h.m.Start(context.Background(), StartRequest{Model: demoModel})
		failed <- err
	}()
	h.eventually("the start to reach the process", func() bool { return len(h.procs.specs()) == 1 })

	closed := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), testWait)
		defer cancel()
		closed <- h.m.Close(ctx)
	}()
	// Close waits for the start. So it has marked the fleet as closed when
	// a second start fails as closed, and not as busy.
	h.eventually("the fleet to be closed", func() bool {
		_, err := h.m.Start(t.Context(), StartRequest{Model: demoModel})
		return errors.Is(err, ErrClosed)
	})
	select {
	case err := <-closed:
		t.Fatalf("Close returned %v while the start was under way", err)
	default:
	}

	close(gate)
	if err := <-failed; !errors.Is(err, ErrClosed) {
		t.Errorf("the start: error = %v, want ErrClosed", err)
	}
	if err := <-closed; err != nil {
		t.Errorf("Close: %v", err)
	}
	h.wantNothingLeft()
}

func TestModels(t *testing.T) {
	h := newHarness(t)
	got, err := h.m.Models(t.Context())
	if err != nil {
		t.Fatalf("Models: %v", err)
	}
	const gib = 1 << 30
	want := []apitypes.Model{
		{ID: "demo-mirepoix-9b", Name: "Mirepoix 9B", Engine: "fake", Format: "fake", SizeBytes: 21 * gib / 4, ContextLength: 32768, Demo: true},
		{ID: "demo-brioche-27b", Name: "Brioche 27B", Engine: "fake", Format: "fake", SizeBytes: 33 * gib / 2, ContextLength: 131072, Demo: true},
		{ID: "demo-garnish-2b-vision", Name: "Garnish 2B Vision", Engine: "fake", Format: "fake", SizeBytes: 7 * gib / 4, ContextLength: 16384, Vision: true, Demo: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Models = %+v, want %+v", got, want)
	}

	none, err := NewStaticModels(nil)
	if err != nil {
		t.Fatal(err)
	}
	empty := newHarness(t, func(d *Deps) { d.Models = none })
	if got, err := empty.m.Models(t.Context()); err != nil || got == nil || len(got) != 0 {
		t.Errorf("Models of an empty source = %#v, %v; want an empty list that is not nil", got, err)
	}
}

func TestModelsGiveThePath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tern-9b.gguf")
	source, err := NewStaticModels([]ModelEntry{{
		Engine: engine.Fake,
		Ref:    engine.ModelRef{ID: "gguf-tern-9b-0a1b2c3d", Name: "tern-9b", Format: engine.FormatGGUF, Path: path},
		Title:  "Tern 9B",
	}})
	if err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, func(d *Deps) { d.Models = source })
	got, err := h.m.Models(t.Context())
	if err != nil || len(got) != 1 || got[0].Path != path {
		t.Errorf("Models = %+v, %v; want one model with the path %s", got, err, path)
	}
}

func TestANewFleetIsEmpty(t *testing.T) {
	h := newHarness(t)
	if list := h.m.List(); list == nil || len(list) != 0 {
		t.Errorf("List = %#v, want an empty list that is not nil", list)
	}
	if _, ok := h.m.Get("i-nothing2"); ok {
		t.Error("Get found an instance in an empty fleet")
	}
	if len(h.m.Serving()) != 0 || len(h.m.InUse()) != 0 {
		t.Error("an empty fleet serves or uses something")
	}
	if _, err := os.Stat(h.statePath()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a fleet with no instance wrote a state file: %v", err)
	}
}

func TestNewRefusesDependenciesItCannotWorkWith(t *testing.T) {
	tests := map[string]func(d *Deps){
		"no engine registry":         func(d *Deps) { d.Engines = nil },
		"no model source":            func(d *Deps) { d.Models = nil },
		"no source of engine copies": func(d *Deps) { d.Installs = nil },
		"no process manager":         func(d *Deps) { d.Procs = nil },
		"no home directory":          func(d *Deps) { d.Layout = config.Layout{} },
		"a home directory that is no full path": func(d *Deps) {
			d.Layout = config.Layout{Home: filepath.Join("some", "folder")}
		},
		"no path of the Spork program":                 func(d *Deps) { d.Self = "" },
		"a path of the Spork program that is not full": func(d *Deps) { d.Self = "spork" },
		"a port range that starts at 0":                func(d *Deps) { d.Ports = config.Engines{PortMin: 0, PortMax: 10} },
		"a port range that ends too high":              func(d *Deps) { d.Ports = config.Engines{PortMin: 65000, PortMax: 65536} },
		"a port range that ends before it starts":      func(d *Deps) { d.Ports = config.Engines{PortMin: 40102, PortMax: 40100} },
	}
	h := newHarness(t)
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			deps := Deps{
				Engines:  mustRegistry(t, h.adapter),
				Models:   demoModels(t),
				Installs: builtIn(t, h.adapter),
				Procs:    h.procs,
				Layout:   newLayout(t),
				Ports:    config.Engines{PortMin: testPortMin, PortMax: testPortMax},
				Self:     h.self,
			}
			change(&deps)
			if m, err := New(deps); err == nil {
				t.Errorf("New took the dependencies and gave %v", m)
			}
		})
	}
}

// The defaults of the dependencies are the real ones: the time of the
// system, the random source of the system, and a port that is tried.
func TestNewFillsInTheDefaults(t *testing.T) {
	h := newHarness(t)
	m, err := New(Deps{
		Engines:  mustRegistry(t, h.adapter),
		Models:   demoModels(t),
		Installs: builtIn(t, h.adapter),
		Procs:    h.procs,
		Layout:   newLayout(t),
		Ports:    config.Engines{PortMin: testPortMin, PortMax: testPortMax},
		Self:     h.self,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = m.Close(context.Background()) })
	if before := time.Now(); m.clock.Now().Before(before.Add(-time.Minute)) || m.clock.Now().After(before.Add(time.Minute)) {
		t.Errorf("the clock says %s, want the time of the system", m.clock.Now())
	}
	if m.random == nil || m.portFree == nil || m.environ == nil || m.log == nil {
		t.Error("New left a dependency empty")
	}
	if m.events != nil {
		t.Error("New made up a publisher")
	}
}

func TestLoopbackPortFree(t *testing.T) {
	// The system chooses a port, and the test holds it.
	listener, port := listenOnLoopback(t)
	if loopbackPortFree(port) {
		t.Errorf("the port %d is taken by the test, and loopbackPortFree says that it is free", port)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if !loopbackPortFree(port) {
		t.Errorf("the port %d is free again, and loopbackPortFree says that it is taken", port)
	}
}

// An error of an adapter that is no refusal reaches the request log. Its
// text holds the mask in the place of the key.
func TestAnErrorOfAStepWithTheKeyMasksTheKey(t *testing.T) {
	key := engine.NewSecret("pretend-key-0123456789abcdefghijklmnop")
	cause := errors.New("the pretend adapter quotes pretend-key-0123456789abcdefghijklmnop")
	err := refusedOr(cause, key, "plan the start of the engine")
	if strings.Contains(err.Error(), key.Reveal()) {
		t.Errorf("the error text holds the key: %s", err)
	}
	if want := "plan the start of the engine: the pretend adapter quotes " + engine.Mask; err.Error() != want {
		t.Errorf("error = %q, want %q", err, want)
	}
	if !errors.Is(err, cause) {
		t.Error("the error does not wrap its cause")
	}
}

// When the process of a failed start cannot be ended either, it may still
// run. Its record stays, as stopped with the code stop_failed, and so does
// its folder. It blocks a new start until a stop confirms the end.
func TestAFailedStartWhoseProcessCannotBeEnded(t *testing.T) {
	h := newHarness(t)
	if err := os.Mkdir(h.statePath(), 0o700); err != nil {
		t.Fatal(err)
	}
	cause := errors.New("the pretend system has no handle left")
	h.procs.set(func(p *fakeProcs) { p.stopErr = cause })
	if _, err := h.m.Start(t.Context(), StartRequest{Model: demoModel}); err == nil {
		t.Fatal("Start gave no error")
	}

	list := h.m.List()
	if len(list) != 1 {
		t.Fatalf("the fleet shows %d instances, want the one whose process may still run", len(list))
	}
	got := list[0]
	if got.State != apitypes.InstanceStopped {
		t.Errorf("state = %s, want stopped", got.State)
	}
	failure := wantFailure(t, got, apitypes.FailureStopFailed, engine.ExitUnknown)
	if !strings.Contains(failure.Message, cause.Error()) {
		t.Errorf("message = %q, want the cause in it", failure.Message)
	}
	if names := h.instanceFolders(); !slices.Equal(names, []string{got.ID}) {
		t.Errorf("the folder of the instances holds %q, want the folder of the start, which holds its key file", names)
	}
	_, err := h.m.Start(t.Context(), StartRequest{Model: demoModel})
	if coded := wantCode(t, err, apitypes.CodeBusy); coded.Detail["instance"] != got.ID {
		t.Errorf("detail = %v, want the instance whose end is not confirmed", coded.Detail)
	}

	// The state file can be written again, and a stop works now.
	if err := os.Remove(h.statePath()); err != nil {
		t.Fatal(err)
	}
	h.procs.set(func(p *fakeProcs) { p.stopErr = nil })
	if err := h.m.Stop(t.Context(), got.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if names := h.instanceFolders(); len(names) != 0 {
		t.Errorf("the folder of the instances holds %q after the stop, want nothing", names)
	}
	if saved := h.savedState().Instances; len(saved) != 1 || saved[0].StopUnconfirmed || saved[0].Instance.Failure != nil {
		t.Errorf("the state file = %+v, want the instance stopped with no failure", saved)
	}
	h.start(nil)
}

// requestRecorder is an engine that records the launch request of each plan
// and plans with the engine that it wraps.
type requestRecorder struct {
	engine.Engine

	mu   sync.Mutex
	reqs []engine.LaunchRequest
}

func (r *requestRecorder) Plan(ctx context.Context, req engine.LaunchRequest) (engine.LaunchPlan, error) {
	r.mu.Lock()
	r.reqs = append(r.reqs, req)
	r.mu.Unlock()
	return r.Engine.Plan(ctx, req)
}

// last returns the launch request of the newest plan.
func (r *requestRecorder) last(t *testing.T) engine.LaunchRequest {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.reqs) == 0 {
		t.Fatal("the engine planned no start")
	}
	return r.reqs[len(r.reqs)-1]
}

// recordRequests puts a requestRecorder in the place of the fake adapter.
func recordRequests(t *testing.T, rec *requestRecorder) func(*Deps) {
	return func(d *Deps) {
		inner, err := d.Engines.Get(engine.Fake)
		if err != nil {
			t.Fatalf("find the fake adapter: %v", err)
		}
		rec.Engine = inner
		d.Engines = mustRegistry(t, rec)
	}
}

// diskModels returns a model source that lists one model for each path, all
// of the fake engine. Model i has the ID disk-model-i and the path paths[i].
func diskModels(t *testing.T, paths ...string) *StaticModels {
	t.Helper()
	var entries []ModelEntry
	for i, p := range paths {
		id := fmt.Sprintf("disk-model-%d", i)
		entries = append(entries, ModelEntry{
			Engine: engine.Fake,
			Ref:    engine.ModelRef{ID: id, Name: id, Format: engine.FormatFake, ContextLength: 4096, Path: p},
			Title:  id,
		})
	}
	models, err := NewStaticModels(entries)
	if err != nil {
		t.Fatalf("build the model source: %v", err)
	}
	return models
}

// unlistedModels is a model source whose list fails and whose models still
// resolve.
type unlistedModels struct {
	*StaticModels
	err error
}

func (u unlistedModels) List(context.Context) ([]ModelEntry, error) { return nil, u.err }

// resolvedDir returns dir with its links resolved, which is how the fleet
// names a folder.
func resolvedDir(t *testing.T, dir string) string {
	t.Helper()
	got, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatalf("resolve %s: %v", dir, err)
	}
	return filepath.Clean(got)
}

// makeFiles creates the folders and the files of a test library.
func makeFiles(t *testing.T, dirs []string, files []string) {
	t.Helper()
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("make %s: %v", dir, err)
		}
	}
	for _, file := range files {
		if err := os.WriteFile(file, []byte("pretend weights"), 0o600); err != nil {
			t.Fatalf("write %s: %v", file, err)
		}
	}
}

func TestStartPassesModelFolders(t *testing.T) {
	root := t.TempDir()
	library := filepath.Join(root, "library")
	checkpoint := filepath.Join(root, "checkpoints", "garnish")
	makeFiles(t, []string{library, checkpoint}, []string{
		filepath.Join(library, "a.gguf"), filepath.Join(library, "b.gguf"),
	})
	rec := &requestRecorder{}
	h := newHarness(t, recordRequests(t, rec), func(d *Deps) {
		d.Models = diskModels(t, filepath.Join(library, "a.gguf"), filepath.Join(library, "b.gguf"), checkpoint)
	})
	if _, err := h.m.Start(t.Context(), StartRequest{Model: "disk-model-0"}); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// Two models sit in one folder, so the folder is named once. The
	// checkpoint folder is named as a folder, and not as its parent.
	want := []string{resolvedDir(t, checkpoint), resolvedDir(t, library)}
	slices.Sort(want)
	got := rec.last(t).ModelFolders
	if !slices.Equal(got, want) {
		t.Fatalf("ModelFolders = %q, want %q", got, want)
	}
	// The folders cover the models that the source lists, and no folder above
	// them.
	if !engine.PathWithin(filepath.Join(resolvedDir(t, library), "config.json"), got) {
		t.Errorf("a file of the library is not within the model folders %q", got)
	}
	if engine.PathWithin(resolvedDir(t, root), got) {
		t.Errorf("the root %q is within the model folders %q", root, got)
	}
}

func TestOnDemandStartPassesModelFolders(t *testing.T) {
	root := t.TempDir()
	library := filepath.Join(root, "library")
	makeFiles(t, []string{library}, []string{filepath.Join(library, "a.gguf")})
	rec := &requestRecorder{}
	h := newHarness(t, recordRequests(t, rec), func(d *Deps) {
		d.Models = diskModels(t, filepath.Join(library, "a.gguf"))
	})
	if _, err := h.m.Swap(t.Context(), "disk-model-0", ""); err != nil {
		t.Fatalf("Swap: %v", err)
	}
	want := []string{resolvedDir(t, library)}
	if got := rec.last(t).ModelFolders; !slices.Equal(got, want) {
		t.Errorf("ModelFolders = %q, want %q", got, want)
	}
}

func TestStartOfAModelWithoutAPathPassesNoFolders(t *testing.T) {
	rec := &requestRecorder{}
	h := newHarness(t, recordRequests(t, rec))
	h.start(nil)
	if got := rec.last(t).ModelFolders; len(got) != 0 {
		t.Errorf("ModelFolders = %q, want none for a demo model", got)
	}
}

func TestStartWithAModelPathThatDoesNotExist(t *testing.T) {
	root := t.TempDir()
	library := filepath.Join(root, "library")
	makeFiles(t, []string{library}, []string{filepath.Join(library, "a.gguf")})
	rec := &requestRecorder{}
	h := newHarness(t, recordRequests(t, rec), func(d *Deps) {
		d.Models = diskModels(t, filepath.Join(root, "gone", "x.gguf"), filepath.Join(library, "a.gguf"))
	})
	if _, err := h.m.Start(t.Context(), StartRequest{Model: "disk-model-0"}); err != nil {
		t.Fatalf("Start failed for a missing model path: %v", err)
	}
	want := []string{resolvedDir(t, library)}
	if got := rec.last(t).ModelFolders; !slices.Equal(got, want) {
		t.Errorf("ModelFolders = %q, want only the folder that exists, %q", got, want)
	}
}

func TestStartWithAModelInARoot(t *testing.T) {
	// A root of the file system exists on every system and is a folder, so
	// the test reads it and writes nothing.
	root := filepath.VolumeName(t.TempDir()) + string(filepath.Separator)
	rec := &requestRecorder{}
	h := newHarness(t, recordRequests(t, rec), func(d *Deps) {
		d.Models = diskModels(t, root)
	})
	if _, err := h.m.Start(t.Context(), StartRequest{Model: "disk-model-0"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if got := rec.last(t).ModelFolders; len(got) != 0 {
		t.Errorf("ModelFolders = %q, want none: a root would match the whole disk", got)
	}
}

func TestStartWhenTheListingFails(t *testing.T) {
	root := t.TempDir()
	library := filepath.Join(root, "library")
	makeFiles(t, []string{library}, []string{filepath.Join(library, "a.gguf")})
	cause := errors.New("the pretend library cannot list its folders")
	rec := &requestRecorder{}
	h := newHarness(t, recordRequests(t, rec), func(d *Deps) {
		d.Models = unlistedModels{StaticModels: diskModels(t, filepath.Join(library, "a.gguf")), err: cause}
	})
	if _, err := h.m.Start(t.Context(), StartRequest{Model: "disk-model-0"}); err != nil {
		t.Fatalf("Start failed when the listing failed: %v", err)
	}
	if got := rec.last(t).ModelFolders; len(got) != 0 {
		t.Errorf("ModelFolders = %q, want none when the listing fails", got)
	}
	if !strings.Contains(h.logs.String(), "could not list the models") {
		t.Errorf("the log has no line for the failed listing: %s", h.logs.String())
	}
}

func TestStartFollowsLinksToTheFolderOfTheTarget(t *testing.T) {
	root := t.TempDir()
	library := filepath.Join(root, "library")
	links := filepath.Join(root, "links")
	makeFiles(t, []string{library, links}, []string{filepath.Join(library, "a.gguf")})
	link := filepath.Join(links, "a.gguf")
	if err := os.Symlink(filepath.Join(library, "a.gguf"), link); err != nil {
		t.Skipf("the system refuses to make a link: %v", err)
	}
	rec := &requestRecorder{}
	h := newHarness(t, recordRequests(t, rec), func(d *Deps) {
		d.Models = diskModels(t, link)
	})
	if _, err := h.m.Start(t.Context(), StartRequest{Model: "disk-model-0"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	want := []string{resolvedDir(t, library)}
	if got := rec.last(t).ModelFolders; !slices.Equal(got, want) {
		t.Errorf("ModelFolders = %q, want %q: the folder of the target, not of the link", got, want)
	}
}

func TestModelFoldersStopAtTheLimit(t *testing.T) {
	root := t.TempDir()
	var dirs, paths []string
	for i := range maxModelFolders + 1 {
		dir := filepath.Join(root, fmt.Sprintf("m%05d", i))
		dirs = append(dirs, dir)
		paths = append(paths, dir)
	}
	makeFiles(t, dirs, nil)
	rec := &requestRecorder{}
	h := newHarness(t, recordRequests(t, rec), func(d *Deps) {
		d.Models = diskModels(t, paths...)
	})
	if _, err := h.m.Start(t.Context(), StartRequest{Model: "disk-model-0"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if got := len(rec.last(t).ModelFolders); got != maxModelFolders {
		t.Errorf("%d ModelFolders, want the limit %d", got, maxModelFolders)
	}
	logged := h.logs.String()
	if !strings.Contains(logged, "cut the model folders") {
		t.Errorf("the log has no line for the cut folders: %s", logged)
	}
	if strings.Contains(logged, root) {
		t.Error("the cut line holds a path")
	}
}

func TestModelFoldersOfDropsDuplicatesAndKeepsOrder(t *testing.T) {
	root := t.TempDir()
	a := filepath.Join(root, "a")
	b := filepath.Join(root, "b")
	makeFiles(t, []string{a, b}, []string{filepath.Join(a, "1.gguf"), filepath.Join(a, "2.gguf"), filepath.Join(b, "3.gguf")})
	entries := []ModelEntry{
		{Ref: engine.ModelRef{ID: "one", Path: filepath.Join(b, "3.gguf")}},
		{Ref: engine.ModelRef{ID: "two", Path: filepath.Join(a, "1.gguf")}},
		{Ref: engine.ModelRef{ID: "three", Path: filepath.Join(a, "2.gguf")}},
		{Ref: engine.ModelRef{ID: "four", Path: ""}},
	}
	got, cut := modelFoldersOf(entries, maxModelFolders)
	want := []string{resolvedDir(t, a), resolvedDir(t, b)}
	slices.Sort(want)
	if !slices.Equal(got, want) || cut != 0 {
		t.Errorf("modelFoldersOf = %q, cut %d; want %q, cut 0", got, cut, want)
	}
	// With a limit of one the first folder in the order of the source is
	// kept, and the other is cut.
	got, cut = modelFoldersOf(entries, 1)
	if !slices.Equal(got, []string{resolvedDir(t, b)}) || cut != 1 {
		t.Errorf("modelFoldersOf with limit 1 = %q, cut %d; want the folder of the first model, cut 1", got, cut)
	}
}

func TestFolderKeyFoldsCaseOnlyOnWindows(t *testing.T) {
	same := folderKey(`C:\Models`) == folderKey(`c:\models`)
	if want := runtime.GOOS == "windows"; same != want {
		t.Errorf("the keys of two cases of one folder are equal = %v, want %v on %s", same, want, runtime.GOOS)
	}
}

func TestModelFoldersIsTheRuleOfAStart(t *testing.T) {
	root := t.TempDir()
	library := filepath.Join(root, "library")
	checkpoint := filepath.Join(root, "checkpoints", "garnish")
	makeFiles(t, []string{library, checkpoint}, []string{
		filepath.Join(library, "a.gguf"), filepath.Join(library, "b.gguf"),
	})
	rec := &requestRecorder{}
	h := newHarness(t, recordRequests(t, rec), func(d *Deps) {
		d.Models = diskModels(t, filepath.Join(library, "a.gguf"), filepath.Join(library, "b.gguf"), checkpoint)
	})
	exported := h.m.ModelFolders(t.Context())
	if len(exported) != 2 {
		t.Fatalf("ModelFolders = %q, want the two folders of the models", exported)
	}
	if _, err := h.m.Start(t.Context(), StartRequest{Model: "disk-model-0"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if got := rec.last(t).ModelFolders; !slices.Equal(got, exported) {
		t.Errorf("the field of the start = %q, want the exported rule %q", got, exported)
	}
}
