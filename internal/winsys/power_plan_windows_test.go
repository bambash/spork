package winsys

import (
	"errors"
	"testing"
	"time"
)

// Every test in this file only reads. No test calls WritePowerTimeout or
// WritePowerAction: they change the power plan of the machine.

// readActiveScheme reads the GUID of the active power scheme for a test.
func readActiveScheme(t *testing.T) string {
	t.Helper()
	scheme, err := ActivePowerScheme()
	if err != nil {
		t.Fatalf("ActivePowerScheme: %v", err)
	}
	return scheme
}

func TestActivePowerScheme(t *testing.T) {
	needHardware(t)

	scheme, err := ActivePowerScheme()
	if err != nil {
		t.Fatalf("ActivePowerScheme: %v", err)
	}
	parsed, err := parseGUID(scheme)
	if err != nil {
		t.Fatalf("ActivePowerScheme = %q, which is not a GUID: %v", scheme, err)
	}
	if parsed == (guid{}) {
		t.Errorf("ActivePowerScheme = %q, want a GUID that is not zero", scheme)
	}
	t.Logf("active power scheme: %s", scheme)
}

func TestReadPowerTimeouts(t *testing.T) {
	needHardware(t)

	settings := []struct {
		name    string
		setting PowerTimeoutSetting
	}{
		{"display timeout", DisplayTimeout},
		{"display timeout on the lock screen", LockDisplayTimeout},
		{"sleep timeout", SleepTimeout},
	}
	scheme := readActiveScheme(t)
	for _, s := range settings {
		for _, source := range []PowerSource{PowerSourceAC, PowerSourceBattery} {
			timeout, err := ReadPowerTimeout(scheme, s.setting, source)
			switch {
			case errors.Is(err, ErrPowerValueNotPresent):
				t.Logf("%s on %s: not present", s.name, powerSourceNames[source])
				continue
			case err != nil:
				t.Errorf("ReadPowerTimeout(%s, %s): %v", s.name, powerSourceNames[source], err)
				continue
			}
			switch {
			case timeout.Never && timeout.After != 0:
				t.Errorf("%s on %s = %+v, want no time for a timeout that is never", s.name, powerSourceNames[source], timeout)
			case !timeout.Never && (timeout.After <= 0 || timeout.After%time.Second != 0):
				t.Errorf("%s on %s = %+v, want a whole number of seconds above zero", s.name, powerSourceNames[source], timeout)
			case timeout.Never:
				t.Logf("%s on %s: never", s.name, powerSourceNames[source])
			default:
				t.Logf("%s on %s: %v", s.name, powerSourceNames[source], timeout.After)
			}
		}
	}
}

func TestReadPowerActions(t *testing.T) {
	needHardware(t)

	actionNames := map[PowerAction]string{
		PowerActionNothing:    "do nothing",
		PowerActionSleep:      "sleep",
		PowerActionHibernate:  "hibernate",
		PowerActionShutDown:   "shut down",
		PowerActionDisplayOff: "turn off the display",
	}
	settings := []struct {
		name    string
		setting PowerActionSetting
	}{
		{"lid action", LidAction},
		{"power button action", PowerButtonAction},
	}
	scheme := readActiveScheme(t)
	for _, s := range settings {
		for _, source := range []PowerSource{PowerSourceAC, PowerSourceBattery} {
			action, err := ReadPowerAction(scheme, s.setting, source)
			switch {
			case errors.Is(err, ErrPowerValueNotPresent):
				t.Logf("%s on %s: not present", s.name, powerSourceNames[source])
				continue
			case err != nil:
				t.Errorf("ReadPowerAction(%s, %s): %v", s.name, powerSourceNames[source], err)
				continue
			}
			name, known := actionNames[action]
			if !known {
				name = "an action without a name in this package"
			}
			t.Logf("%s on %s: %d (%s)", s.name, powerSourceNames[source], action, name)
		}
	}
}

// The GUID of the setting is invented, so Windows has no such setting.
func TestReadPowerIndexOfASettingThatDoesNotExist(t *testing.T) {
	needHardware(t)

	scheme, err := activePowerScheme()
	if err != nil {
		t.Fatalf("read the active power scheme: %v", err)
	}
	for _, source := range []PowerSource{PowerSourceAC, PowerSourceBattery} {
		value, err := newPowerValue(powerSubgroupDisplay, "0f1e2d3c-4b5a-4697-8877-665544332211", source)
		if err != nil {
			t.Fatalf("newPowerValue: %v", err)
		}
		index, err := readPowerIndex(scheme, value)
		if !errors.Is(err, ErrPowerValueNotPresent) {
			t.Errorf("readPowerIndex on %s = %d, %v; want ErrPowerValueNotPresent", powerSourceNames[source], index, err)
		}
	}
}

// The GUID of the scheme is invented, so Windows has no such scheme. A read
// from it changes nothing, and it must not give a value.
func TestReadPowerValueOfASchemeThatDoesNotExist(t *testing.T) {
	needHardware(t)

	const invented = "0f1e2d3c-4b5a-4697-8877-66554433221f"
	for _, source := range []PowerSource{PowerSourceAC, PowerSourceBattery} {
		timeout, err := ReadPowerTimeout(invented, DisplayTimeout, source)
		if !errors.Is(err, ErrPowerValueNotPresent) {
			t.Errorf("ReadPowerTimeout on %s = %+v, %v; want ErrPowerValueNotPresent", powerSourceNames[source], timeout, err)
		}
		action, err := ReadPowerAction(invented, LidAction, source)
		if !errors.Is(err, ErrPowerValueNotPresent) {
			t.Errorf("ReadPowerAction on %s = %d, %v; want ErrPowerValueNotPresent", powerSourceNames[source], action, err)
		}
	}
}

// A read with an argument that is not valid fails before it asks Windows.
// The GUID of the scheme is invented: no call reaches Windows with it.
func TestReadPowerValueRefusesBadArguments(t *testing.T) {
	const scheme = "a1b2c3d4-0001-4002-8003-0123456789ab"
	if _, err := ReadPowerTimeout(scheme, DisplayTimeout, PowerSourceUnknown); err == nil {
		t.Error("ReadPowerTimeout for an unknown power source reported no error")
	}
	if _, err := ReadPowerTimeout(scheme, PowerTimeoutSetting(0), PowerSourceAC); err == nil {
		t.Error("ReadPowerTimeout for a setting that does not exist reported no error")
	}
	if _, err := ReadPowerAction(scheme, LidAction, PowerSourceUnknown); err == nil {
		t.Error("ReadPowerAction for an unknown power source reported no error")
	}
	if _, err := ReadPowerAction(scheme, PowerActionSetting(0), PowerSourceBattery); err == nil {
		t.Error("ReadPowerAction for a setting that does not exist reported no error")
	}
}

// A read without a scheme fails before it asks Windows.
func TestReadPowerValueRefusesNoScheme(t *testing.T) {
	for _, scheme := range []string{"", "00000000-0000-0000-0000-000000000000"} {
		if _, err := ReadPowerTimeout(scheme, DisplayTimeout, PowerSourceAC); !errors.Is(err, errNoPowerScheme) {
			t.Errorf("ReadPowerTimeout with the scheme %q: error = %v, want the error for no scheme", scheme, err)
		}
		if _, err := ReadPowerAction(scheme, LidAction, PowerSourceBattery); !errors.Is(err, errNoPowerScheme) {
			t.Errorf("ReadPowerAction with the scheme %q: error = %v, want the error for no scheme", scheme, err)
		}
	}
}

// The test looks up the three procedures of a power plan write. The lookup
// loads the library and reads the address of each procedure. It calls none of
// them, so it changes nothing.
func TestPowerPlanWriteProceduresExist(t *testing.T) {
	err := findProcs(procPowerWriteACValueIndex, procPowerWriteDCValueIndex, procPowerSetActiveScheme)
	if err != nil {
		t.Errorf("look up the procedures of a power plan write: %v", err)
	}
}
