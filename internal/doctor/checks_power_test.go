package doctor

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"spork/internal/api/apitypes"
	"spork/internal/winsys"
)

// powerKey names one value of a scheme. kind is "timeout" or "action". A
// policy key has the empty scheme.
type powerKey struct {
	scheme  string
	kind    string
	setting int
	source  winsys.PowerSource
}

func timeoutKey(scheme string, s winsys.PowerTimeoutSetting, src winsys.PowerSource) powerKey {
	return powerKey{scheme, "timeout", int(s), src}
}

func actionKey(scheme string, s winsys.PowerActionSetting, src winsys.PowerSource) powerKey {
	return powerKey{scheme, "action", int(s), src}
}

// exampleScheme is an invented power scheme GUID.
const exampleScheme = "a1b2c3d4-0001-4002-8003-0123456789ab"

// fakePower is a PowerStore in memory. It never touches Windows. A write to
// a scheme that is not the active one stores the value and returns
// ErrPowerValueNotApplied, as the real write does.
type fakePower struct {
	mu        sync.Mutex
	scheme    string
	err       error
	timeouts  map[powerKey]winsys.PowerTimeout
	actions   map[powerKey]winsys.PowerAction
	policy    map[powerKey]bool
	writeErr  error
	writes    []powerKey
	caps      winsys.PowerCapabilities
	status    winsys.PowerStatus
	statusErr error
	mode      winsys.PowerMode
	uptime    time.Duration
}

func newFakePower() *fakePower {
	return &fakePower{scheme: exampleScheme,
		timeouts: map[powerKey]winsys.PowerTimeout{}, actions: map[powerKey]winsys.PowerAction{}, policy: map[powerKey]bool{},
		caps:   winsys.PowerCapabilities{ModernStandby: true, LidPresent: true, BatteriesPresent: true},
		status: winsys.PowerStatus{Source: winsys.PowerSourceAC}, mode: winsys.PowerModeBestPerformance, uptime: 2 * time.Hour}
}

func (f *fakePower) ActiveScheme() (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.scheme, f.err
}

func (f *fakePower) ReadTimeout(scheme string, s winsys.PowerTimeoutSetting, src winsys.PowerSource) (winsys.PowerTimeout, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return winsys.PowerTimeout{}, f.err
	}
	t, ok := f.timeouts[timeoutKey(scheme, s, src)]
	if !ok {
		return winsys.PowerTimeout{}, winsys.ErrPowerValueNotPresent
	}
	return t, nil
}

func (f *fakePower) ReadAction(scheme string, s winsys.PowerActionSetting, src winsys.PowerSource) (winsys.PowerAction, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return 0, f.err
	}
	a, ok := f.actions[actionKey(scheme, s, src)]
	if !ok {
		return 0, winsys.ErrPowerValueNotPresent
	}
	return a, nil
}

func (f *fakePower) TimeoutSetByPolicy(s winsys.PowerTimeoutSetting, src winsys.PowerSource) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.policy[timeoutKey("", s, src)], f.err
}

func (f *fakePower) ActionSetByPolicy(s winsys.PowerActionSetting, src winsys.PowerSource) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.policy[actionKey("", s, src)], f.err
}

func (f *fakePower) WriteTimeout(scheme string, s winsys.PowerTimeoutSetting, src winsys.PowerSource, t winsys.PowerTimeout) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := timeoutKey(scheme, s, src)
	f.writes = append(f.writes, key)
	if f.writeErr != nil {
		return f.writeErr
	}
	f.timeouts[key] = t
	if scheme != f.scheme {
		return fmt.Errorf("%w: the scheme is not the active scheme", winsys.ErrPowerValueNotApplied)
	}
	return nil
}

func (f *fakePower) WriteAction(scheme string, s winsys.PowerActionSetting, src winsys.PowerSource, a winsys.PowerAction) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := actionKey(scheme, s, src)
	f.writes = append(f.writes, key)
	if f.writeErr != nil {
		return f.writeErr
	}
	f.actions[key] = a
	if scheme != f.scheme {
		return fmt.Errorf("%w: the scheme is not the active scheme", winsys.ErrPowerValueNotApplied)
	}
	return nil
}

func (f *fakePower) Capabilities() (winsys.PowerCapabilities, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.caps, f.err
}

func (f *fakePower) Status() (winsys.PowerStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.statusErr != nil {
		return winsys.PowerStatus{}, f.statusErr
	}
	return f.status, f.err
}

func (f *fakePower) Mode() (winsys.PowerMode, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.mode, f.err
}

func (f *fakePower) Uptime() (time.Duration, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.uptime, f.err
}

// setTimeout stores a timeout of the active scheme.
func setTimeout(f *fakePower, s winsys.PowerTimeoutSetting, src winsys.PowerSource, t winsys.PowerTimeout) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.timeouts[timeoutKey(f.scheme, s, src)] = t
}

// setAction stores an action of the active scheme.
func setAction(f *fakePower, s winsys.PowerActionSetting, src winsys.PowerSource, a winsys.PowerAction) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.actions[actionKey(f.scheme, s, src)] = a
}

// writeCount returns the number of writes that the fake received.
func writeCount(f *fakePower) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.writes)
}

// runCheck runs a check that has no fix and returns its result.
func runCheck(c Check) Result {
	return c.Run(context.Background())
}

// fixedUnsupported is a fake whose every read fails as on a system other
// than Windows.
func fixedUnsupported() *fakePower {
	f := newFakePower()
	f.err = winsys.ErrUnsupported
	return f
}

func TestPowerChecksWithoutAStoreAreInformation(t *testing.T) {
	checks := []Check{powerSleep(nil, true), powerLid(nil), powerMode(nil), powerStates(nil), powerUptime(nil)}
	for _, c := range checks {
		if r := runCheck(c); r.Status != apitypes.DoctorInfo {
			t.Errorf("%s without a store = %s, want info", c.ID, r.Status)
		}
	}
	if powerSleep(nil, true).Fix != nil || powerLid(nil).Fix != nil {
		t.Error("a power check without a store offers a fix")
	}

	unsupported := fixedUnsupported()
	for _, c := range []Check{powerSleep(unsupported, true), powerLid(unsupported), powerMode(unsupported),
		powerStates(unsupported), powerUptime(unsupported)} {
		r := runCheck(c)
		if r.Status != apitypes.DoctorInfo {
			t.Errorf("%s on an unsupported system = %s, want info", c.ID, r.Status)
		}
		if _, ok := evidenceOf(r, "error"); ok {
			t.Errorf("%s on an unsupported system shows an error, want none", c.ID)
		}
	}
}

func TestPowerSleep(t *testing.T) {
	tests := []struct {
		name      string
		setup     func(*fakePower)
		guard     bool
		status    apitypes.DoctorStatus
		offer     bool
		evidence  string
		wantValue string
	}{
		{name: "battery sleep under ten minutes offers the fix", guard: true, status: apitypes.DoctorWarn, offer: true,
			setup: func(f *fakePower) {
				setTimeout(f, winsys.SleepTimeout, winsys.PowerSourceBattery, winsys.PowerTimeout{After: 5 * time.Minute})
			},
			evidence: "sleep on battery", wantValue: "5 minutes"},
		{name: "policy on the battery sleep offers no fix", guard: true, status: apitypes.DoctorWarn, offer: false,
			setup: func(f *fakePower) {
				setTimeout(f, winsys.SleepTimeout, winsys.PowerSourceBattery, winsys.PowerTimeout{After: 5 * time.Minute})
				f.policy[timeoutKey("", winsys.SleepTimeout, winsys.PowerSourceBattery)] = true
			},
			evidence: "sleep on battery set by", wantValue: "your organisation"},
		{name: "guard off with a sleep timeout", guard: false, status: apitypes.DoctorWarn, offer: false,
			setup: func(f *fakePower) {
				setTimeout(f, winsys.SleepTimeout, winsys.PowerSourceAC, winsys.PowerTimeout{Never: true})
				setTimeout(f, winsys.SleepTimeout, winsys.PowerSourceBattery, winsys.PowerTimeout{After: 30 * time.Minute})
			}},
		{name: "long battery sleep with the guard on is ok", guard: true, status: apitypes.DoctorOK,
			setup: func(f *fakePower) {
				setTimeout(f, winsys.SleepTimeout, winsys.PowerSourceBattery, winsys.PowerTimeout{After: 30 * time.Minute})
			}},
		{name: "all sleep timeouts never with the guard off is ok", guard: false, status: apitypes.DoctorOK,
			setup: func(f *fakePower) {
				setTimeout(f, winsys.SleepTimeout, winsys.PowerSourceAC, winsys.PowerTimeout{Never: true})
				setTimeout(f, winsys.SleepTimeout, winsys.PowerSourceBattery, winsys.PowerTimeout{Never: true})
			}},
		{name: "no battery value is not set", guard: true, status: apitypes.DoctorOK, evidence: "sleep on battery", wantValue: "not set",
			setup: func(f *fakePower) {
				setTimeout(f, winsys.SleepTimeout, winsys.PowerSourceAC, winsys.PowerTimeout{After: 30 * time.Minute})
			}},
		{name: "no sleep value at all is information", guard: true, status: apitypes.DoctorInfo,
			setup: func(f *fakePower) {}},
		{name: "machine without a battery ignores a short battery sleep", guard: true, status: apitypes.DoctorOK,
			offer: false, evidence: "battery", wantValue: "none",
			setup: func(f *fakePower) {
				f.caps.BatteriesPresent = false
				setTimeout(f, winsys.SleepTimeout, winsys.PowerSourceAC, winsys.PowerTimeout{After: 30 * time.Minute})
				setTimeout(f, winsys.SleepTimeout, winsys.PowerSourceBattery, winsys.PowerTimeout{After: 5 * time.Minute})
			}},
		{name: "machine without a battery and the guard off still warns about mains sleep", guard: false, status: apitypes.DoctorWarn,
			setup: func(f *fakePower) {
				f.caps.BatteriesPresent = false
				setTimeout(f, winsys.SleepTimeout, winsys.PowerSourceAC, winsys.PowerTimeout{After: 30 * time.Minute})
				setTimeout(f, winsys.SleepTimeout, winsys.PowerSourceBattery, winsys.PowerTimeout{Never: true})
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakePower()
			tt.setup(f)
			r := runCheck(powerSleep(f, tt.guard))
			if r.Status != tt.status {
				t.Fatalf("status = %s, want %s: %s", r.Status, tt.status, r.Summary)
			}
			if got := r.OfferFix; got != tt.offer {
				t.Errorf("OfferFix = %v, want %v", got, tt.offer)
			}
			if tt.evidence != "" {
				if v, ok := evidenceOf(r, tt.evidence); !ok || v != tt.wantValue {
					t.Errorf("evidence %q = %q (found %v), want %q", tt.evidence, v, ok, tt.wantValue)
				}
			}
			if r.Status != apitypes.DoctorInfo {
				if v, ok := evidenceOf(r, "sleep guard setting"); !ok || v != onOff(tt.guard) {
					t.Errorf("sleep guard setting = %q (found %v), want %q", v, ok, onOff(tt.guard))
				}
			}
		})
	}
}

func TestPowerSleepOffersTheFixInTheReport(t *testing.T) {
	f := newFakePower()
	setTimeout(f, winsys.SleepTimeout, winsys.PowerSourceBattery, winsys.PowerTimeout{After: 5 * time.Minute})
	d, err := NewWith(testDeps(t), powerSleep(f, true))
	if err != nil {
		t.Fatal(err)
	}
	report, err := d.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	finding := report.Groups[0].Findings[0]
	if finding.Fix == nil || finding.Fix.ID != "power.battery-sleep-10m" {
		t.Errorf("finding fix = %+v, want power.battery-sleep-10m", finding.Fix)
	}
}

func TestPowerLid(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(*fakePower)
		status  apitypes.DoctorStatus
		offer   bool
		summary string
	}{
		{name: "lid on AC sleeps", status: apitypes.DoctorWarn, offer: true,
			setup:   func(f *fakePower) { setAction(f, winsys.LidAction, winsys.PowerSourceAC, winsys.PowerActionSleep) },
			summary: "Closing the lid on AC power makes Windows sleep."},
		{name: "lid on AC does nothing", status: apitypes.DoctorOK,
			setup:   func(f *fakePower) { setAction(f, winsys.LidAction, winsys.PowerSourceAC, winsys.PowerActionNothing) },
			summary: "Closing the lid on AC power does not stop the machine."},
		{name: "machine without a lid", status: apitypes.DoctorInfo,
			setup: func(f *fakePower) {
				f.caps.LidPresent = false
				setAction(f, winsys.LidAction, winsys.PowerSourceAC, winsys.PowerActionSleep)
			},
			summary: "This machine has no lid."},
		{name: "policy on the lid on AC offers no fix", status: apitypes.DoctorWarn, offer: false,
			setup: func(f *fakePower) {
				setAction(f, winsys.LidAction, winsys.PowerSourceAC, winsys.PowerActionSleep)
				f.policy[actionKey("", winsys.LidAction, winsys.PowerSourceAC)] = true
			},
			summary: "Closing the lid on AC power makes Windows sleep."},
		{name: "lid on AC not set is information", status: apitypes.DoctorInfo,
			setup:   func(f *fakePower) {},
			summary: "Spork cannot read this power setting here."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakePower()
			tt.setup(f)
			r := runCheck(powerLid(f))
			if r.Status != tt.status {
				t.Fatalf("status = %s, want %s: %s", r.Status, tt.status, r.Summary)
			}
			if r.OfferFix != tt.offer {
				t.Errorf("OfferFix = %v, want %v", r.OfferFix, tt.offer)
			}
			if r.Summary != tt.summary {
				t.Errorf("summary = %q, want %q", r.Summary, tt.summary)
			}
			if !strings.Contains(r.Explanation, "sleep guard does not stop the lid") && tt.status != apitypes.DoctorInfo {
				t.Errorf("explanation does not say what the sleep guard leaves out: %q", r.Explanation)
			}
		})
	}

	f := newFakePower()
	setAction(f, winsys.LidAction, winsys.PowerSourceAC, winsys.PowerActionSleep)
	setAction(f, winsys.PowerButtonAction, winsys.PowerSourceAC, winsys.PowerActionShutDown)
	r := runCheck(powerLid(f))
	if v, ok := evidenceOf(r, "power button on AC"); !ok || v != "shut down" {
		t.Errorf("evidence power button on AC = %q (found %v), want shut down", v, ok)
	}
}

func TestPowerMode(t *testing.T) {
	tests := []struct {
		name   string
		setup  func(*fakePower)
		status apitypes.DoctorStatus
		source string
	}{
		{name: "best performance on AC is ok", status: apitypes.DoctorOK, source: "AC",
			setup: func(f *fakePower) {}},
		{name: "a mode without a name is information", status: apitypes.DoctorInfo, source: "AC",
			setup: func(f *fakePower) { f.mode = winsys.PowerModeOther }},
		{name: "balanced on AC is a warning", status: apitypes.DoctorWarn, source: "AC",
			setup: func(f *fakePower) { f.mode = winsys.PowerModeBalanced }},
		{name: "balanced on battery is information", status: apitypes.DoctorInfo, source: "battery",
			setup: func(f *fakePower) {
				f.mode = winsys.PowerModeBalanced
				f.status = winsys.PowerStatus{Source: winsys.PowerSourceBattery}
			}},
		{name: "status error is a warning with an unknown source", status: apitypes.DoctorWarn, source: "unknown",
			setup: func(f *fakePower) {
				f.mode = winsys.PowerModeBalanced
				f.statusErr = errors.New("example status failure")
			}},
		{name: "mode error is information", status: apitypes.DoctorInfo,
			setup: func(f *fakePower) { f.err = errors.New("example mode failure") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakePower()
			tt.setup(f)
			r := runCheck(powerMode(f))
			if r.Status != tt.status {
				t.Fatalf("status = %s, want %s: %s", r.Status, tt.status, r.Summary)
			}
			if tt.source != "" {
				if v, ok := evidenceOf(r, "power source"); !ok || v != tt.source {
					t.Errorf("power source = %q (found %v), want %q", v, ok, tt.source)
				}
			}
		})
	}
}

func TestPowerStatesAreInformation(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(*fakePower)
		summary string
	}{
		{name: "Modern Standby only", summary: "The only sleep state is Modern Standby.",
			setup: func(f *fakePower) { f.caps = winsys.PowerCapabilities{ModernStandby: true} }},
		{name: "S3 sleep", summary: "The machine has S3 sleep.",
			setup: func(f *fakePower) { f.caps = winsys.PowerCapabilities{SleepS3: true} }},
		{name: "capabilities error", summary: "Spork cannot read this power setting here.",
			setup: func(f *fakePower) { f.err = errors.New("example capabilities failure") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakePower()
			tt.setup(f)
			r := runCheck(powerStates(f))
			if r.Status != apitypes.DoctorInfo {
				t.Fatalf("status = %s, want info", r.Status)
			}
			if r.Summary != tt.summary {
				t.Errorf("summary = %q, want %q", r.Summary, tt.summary)
			}
		})
	}
	f := newFakePower()
	f.caps = winsys.PowerCapabilities{ModernStandby: true}
	if v, ok := evidenceOf(runCheck(powerStates(f)), "S3 sleep"); !ok || v != yesNo(false) {
		t.Errorf("S3 sleep = %q (found %v), want %q", v, ok, yesNo(false))
	}
}

func TestPowerUptimeIsInformation(t *testing.T) {
	tests := []struct {
		uptime time.Duration
		want   string
	}{
		{76 * time.Hour, "3 days and 4 hours"},
		{59 * time.Minute, "59 minutes"},
	}
	for _, tt := range tests {
		f := newFakePower()
		f.uptime = tt.uptime
		r := runCheck(powerUptime(f))
		if r.Status != apitypes.DoctorInfo {
			t.Errorf("uptime %v: status = %s, want info", tt.uptime, r.Status)
		}
		if v, ok := evidenceOf(r, "since the last full start"); !ok || v != tt.want {
			t.Errorf("uptime %v: evidence = %q (found %v), want %q", tt.uptime, v, ok, tt.want)
		}
	}
}

func TestPowerPlanEvidenceHoldsNoPlanName(t *testing.T) {
	tests := []struct {
		scheme string
		want   string
	}{
		{exampleScheme, "a custom plan"},
		{"381b4222-f694-41f0-9685-ff5bb260df2e", "Balanced"},
	}
	for _, tt := range tests {
		f := newFakePower()
		f.scheme = tt.scheme
		r := runCheck(powerSleep(f, true))
		if v, ok := evidenceOf(r, "power plan"); !ok || v != tt.want {
			t.Errorf("scheme %s: power plan = %q (found %v), want %q", tt.scheme, v, ok, tt.want)
		}
	}
}

func TestTimeoutWordsReadBack(t *testing.T) {
	tests := []winsys.PowerTimeout{
		{Never: true},
		{After: time.Second},
		{After: 90 * time.Second},
		{After: time.Minute},
		{After: 10 * time.Minute},
		{After: 2 * time.Hour},
	}
	for _, want := range tests {
		words := timeoutWords(want)
		got, err := parseTimeoutWords(words)
		if err != nil {
			t.Errorf("parseTimeoutWords(%q): %v", words, err)
			continue
		}
		if got != want {
			t.Errorf("timeout %q read back as %+v, want %+v", words, got, want)
		}
	}
	for _, bad := range []string{"soon", "0 minutes"} {
		if _, err := parseTimeoutWords(bad); err == nil {
			t.Errorf("parseTimeoutWords(%q) returned no error", bad)
		}
	}
}

func TestActionWordsReadBack(t *testing.T) {
	actions := append(powerActions(), winsys.PowerAction(7))
	for _, want := range actions {
		words := actionWords(want)
		got, err := parseActionWords(words)
		if err != nil {
			t.Errorf("parseActionWords(%q): %v", words, err)
			continue
		}
		if got != want {
			t.Errorf("action %q read back as %d, want %d", words, got, want)
		}
	}
	if _, err := parseActionWords("fly"); err == nil {
		t.Error("parseActionWords(fly) returned no error")
	}
}

func TestNoPowerCheckFails(t *testing.T) {
	states := map[string]func(*fakePower){
		"nothing set": func(*fakePower) {},
		"battery 5 min": func(f *fakePower) {
			setTimeout(f, winsys.SleepTimeout, winsys.PowerSourceBattery, winsys.PowerTimeout{After: 5 * time.Minute})
		},
		"lid sleeps":     func(f *fakePower) { setAction(f, winsys.LidAction, winsys.PowerSourceAC, winsys.PowerActionSleep) },
		"lid policy":     func(f *fakePower) { f.policy[actionKey("", winsys.LidAction, winsys.PowerSourceAC)] = true },
		"balanced on AC": func(f *fakePower) { f.mode = winsys.PowerModeBalanced },
		"no lid":         func(f *fakePower) { f.caps.LidPresent = false },
		"unsupported":    func(f *fakePower) { f.err = winsys.ErrUnsupported },
	}
	for name, setup := range states {
		f := newFakePower()
		setup(f)
		for _, c := range []Check{powerSleep(f, false), powerLid(f), powerMode(f), powerStates(f), powerUptime(f)} {
			if r := runCheck(c); r.Status == apitypes.DoctorFail {
				t.Errorf("%s in state %q: status fail, want no fail", c.ID, name)
			}
		}
	}
}
