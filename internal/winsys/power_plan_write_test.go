package winsys

import (
	"errors"
	"slices"
	"testing"
	"time"
)

// The GUIDs of the power schemes in this file are invented.
const (
	givenScheme = "a1b2c3d4-0001-4002-8003-0123456789ab"
	otherScheme = "a1b2c3d4-0001-4002-8003-0123456789ac"
	zeroScheme  = "00000000-0000-0000-0000-000000000000"
)

// fakePowerCalls stands for the three Windows calls of a write to a power
// scheme. It records every call, and each call returns what the test has set.
type fakePowerCalls struct {
	active      guid
	storeErr    error
	activeErr   error
	activateErr error

	order     []string
	stored    []powerWrite
	activated []guid
}

func (f *fakePowerCalls) calls() powerWriteCalls {
	return powerWriteCalls{
		store: func(write powerWrite) error {
			f.order = append(f.order, "store")
			f.stored = append(f.stored, write)
			return f.storeErr
		},
		activeScheme: func() (guid, error) {
			f.order = append(f.order, "read the active scheme")
			return f.active, f.activeErr
		},
		activate: func(scheme guid) error {
			f.order = append(f.order, "activate")
			f.activated = append(f.activated, scheme)
			return f.activateErr
		},
	}
}

func mustScheme(t *testing.T, text string) guid {
	t.Helper()
	scheme, err := parsePowerScheme(text)
	if err != nil {
		t.Fatalf("parsePowerScheme(%q): %v", text, err)
	}
	return scheme
}

func TestPowerWriteRun(t *testing.T) {
	storeFailed := errors.New("the store call failed")
	readFailed := errors.New("the read of the active scheme failed")
	activateFailed := errors.New("the activate call failed")

	tests := []struct {
		name string
		// active is the scheme that the fake reports as the active one.
		active      string
		storeErr    error
		activeErr   error
		activateErr error

		wantOrder []string
		// wantStored says whether the scheme holds the new value afterwards.
		wantStored bool
		// wantApplied says whether Windows uses the new value afterwards.
		wantApplied bool
		wantCause   error
	}{
		{
			name:        "stored and applied",
			active:      givenScheme,
			wantOrder:   []string{"store", "read the active scheme", "activate"},
			wantStored:  true,
			wantApplied: true,
		},
		{
			name:       "stored, and the scheme is not the active one",
			active:     otherScheme,
			wantOrder:  []string{"store", "read the active scheme"},
			wantStored: true,
		},
		{
			name:        "stored, and the call that makes the scheme active failed",
			active:      givenScheme,
			activateErr: activateFailed,
			wantOrder:   []string{"store", "read the active scheme", "activate"},
			wantStored:  true,
			wantCause:   activateFailed,
		},
		{
			name:       "stored, and Windows did not say which scheme is active",
			active:     givenScheme,
			activeErr:  readFailed,
			wantOrder:  []string{"store", "read the active scheme"},
			wantStored: true,
			wantCause:  readFailed,
		},
		{
			name:      "the store call failed",
			active:    givenScheme,
			storeErr:  storeFailed,
			wantOrder: []string{"store"},
			wantCause: storeFailed,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			write, err := timeoutWrite(givenScheme, SleepTimeout, PowerSourceBattery, PowerTimeout{After: 10 * time.Minute})
			if err != nil {
				t.Fatalf("timeoutWrite: %v", err)
			}
			fake := &fakePowerCalls{
				active:      mustScheme(t, tt.active),
				storeErr:    tt.storeErr,
				activeErr:   tt.activeErr,
				activateErr: tt.activateErr,
			}

			err = write.run(fake.calls())

			if !slices.Equal(fake.order, tt.wantOrder) {
				t.Errorf("calls = %q, want %q", fake.order, tt.wantOrder)
			}
			// The store call gets the write as it was checked, with the
			// scheme that the caller gave.
			if len(fake.stored) != 1 || fake.stored[0] != write {
				t.Errorf("stored = %+v, want one store of %+v", fake.stored, write)
			}
			// No scheme is ever made active that is not the given one.
			for _, scheme := range fake.activated {
				if scheme != write.scheme {
					t.Errorf("the write made the scheme %s active, and it was given %s", scheme, write.scheme)
				}
			}

			switch {
			case tt.wantApplied:
				if err != nil {
					t.Errorf("error = %v, want nil", err)
				}
			case tt.wantStored:
				if !errors.Is(err, ErrPowerValueNotApplied) {
					t.Errorf("error = %v, want ErrPowerValueNotApplied: the scheme holds the new value", err)
				}
			default:
				if err == nil {
					t.Error("error = nil, want the error of the store call")
				}
				if errors.Is(err, ErrPowerValueNotApplied) {
					t.Errorf("error = %v, which is ErrPowerValueNotApplied: nothing was stored", err)
				}
			}
			if tt.wantCause != nil && !errors.Is(err, tt.wantCause) {
				t.Errorf("error = %v, want an error that wraps %q", err, tt.wantCause)
			}
		})
	}
}

func TestTimeoutWrite(t *testing.T) {
	write, err := timeoutWrite(givenScheme, DisplayTimeout, PowerSourceAC, PowerTimeout{After: 3 * time.Minute})
	if err != nil {
		t.Fatalf("timeoutWrite: %v", err)
	}
	place, err := timeoutValue(DisplayTimeout, PowerSourceAC)
	if err != nil {
		t.Fatalf("timeoutValue: %v", err)
	}
	want := powerWrite{scheme: mustScheme(t, givenScheme), value: place, index: 180}
	if write != want {
		t.Errorf("timeoutWrite = %+v, want %+v", write, want)
	}

	never, err := timeoutWrite(givenScheme, DisplayTimeout, PowerSourceAC, PowerTimeout{Never: true})
	if err != nil {
		t.Fatalf("timeoutWrite for never: %v", err)
	}
	if never.index != 0 {
		t.Errorf("the number for never = %d, want 0", never.index)
	}
}

func TestTimeoutWriteRefusesBadArguments(t *testing.T) {
	good := PowerTimeout{After: time.Minute}
	tests := []struct {
		name    string
		scheme  string
		setting PowerTimeoutSetting
		source  PowerSource
		timeout PowerTimeout
	}{
		{"no scheme", "", SleepTimeout, PowerSourceAC, good},
		{"the scheme of zeros", zeroScheme, SleepTimeout, PowerSourceAC, good},
		{"a scheme that is no GUID", "balanced", SleepTimeout, PowerSourceAC, good},
		{"a scheme in braces", "{" + givenScheme + "}", SleepTimeout, PowerSourceAC, good},
		{"a setting that does not exist", givenScheme, PowerTimeoutSetting(0), PowerSourceAC, good},
		{"an unknown power source", givenScheme, SleepTimeout, PowerSourceUnknown, good},
		{"the zero timeout", givenScheme, SleepTimeout, PowerSourceAC, PowerTimeout{}},
		{"a part of a second", givenScheme, SleepTimeout, PowerSourceAC, PowerTimeout{After: 1500 * time.Millisecond}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			write, err := timeoutWrite(tt.scheme, tt.setting, tt.source, tt.timeout)
			if err == nil {
				t.Errorf("timeoutWrite = %+v, and no error", write)
			}
			if write != (powerWrite{}) {
				t.Errorf("timeoutWrite = %+v with an error, want the zero value", write)
			}
			// The error is not the one that says that a value was stored.
			if errors.Is(err, ErrPowerValueNotApplied) {
				t.Errorf("error = %v, which is ErrPowerValueNotApplied: nothing was stored", err)
			}
		})
	}
}

func TestActionWrite(t *testing.T) {
	write, err := actionWrite(givenScheme, PowerButtonAction, PowerSourceBattery, PowerActionHibernate)
	if err != nil {
		t.Fatalf("actionWrite: %v", err)
	}
	place, err := actionValue(PowerButtonAction, PowerSourceBattery)
	if err != nil {
		t.Fatalf("actionValue: %v", err)
	}
	want := powerWrite{scheme: mustScheme(t, givenScheme), value: place, index: 2}
	if write != want {
		t.Errorf("actionWrite = %+v, want %+v", write, want)
	}
}

func TestActionWriteRefusesBadArguments(t *testing.T) {
	tests := []struct {
		name    string
		scheme  string
		setting PowerActionSetting
		source  PowerSource
		action  PowerAction
	}{
		{"no scheme", "", LidAction, PowerSourceAC, PowerActionSleep},
		{"the scheme of zeros", zeroScheme, LidAction, PowerSourceAC, PowerActionSleep},
		{"a scheme that is no GUID", "balanced", LidAction, PowerSourceAC, PowerActionSleep},
		{"a setting that does not exist", givenScheme, PowerActionSetting(0), PowerSourceAC, PowerActionSleep},
		{"an unknown power source", givenScheme, LidAction, PowerSourceUnknown, PowerActionSleep},
		{"an action that Windows does not offer for the lid", givenScheme, LidAction, PowerSourceAC, PowerActionDisplayOff},
		{"an action without a name", givenScheme, PowerButtonAction, PowerSourceAC, PowerAction(5)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			write, err := actionWrite(tt.scheme, tt.setting, tt.source, tt.action)
			if err == nil {
				t.Errorf("actionWrite = %+v, and no error", write)
			}
			if write != (powerWrite{}) {
				t.Errorf("actionWrite = %+v with an error, want the zero value", write)
			}
			if errors.Is(err, ErrPowerValueNotApplied) {
				t.Errorf("error = %v, which is ErrPowerValueNotApplied: nothing was stored", err)
			}
		})
	}
}
