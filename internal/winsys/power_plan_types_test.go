package winsys

import (
	"errors"
	"math"
	"testing"
	"time"
)

func TestParseGUID(t *testing.T) {
	const text = "01234567-89ab-cdef-1032-547698badcfe"
	want := guid{
		Data1: 0x01234567,
		Data2: 0x89ab,
		Data3: 0xcdef,
		Data4: [8]byte{0x10, 0x32, 0x54, 0x76, 0x98, 0xba, 0xdc, 0xfe},
	}
	got, err := parseGUID(text)
	if err != nil {
		t.Fatalf("parseGUID(%q): %v", text, err)
	}
	if got != want {
		t.Errorf("parseGUID(%q) = %+v, want %+v", text, got, want)
	}
	if back := got.String(); back != text {
		t.Errorf("String() = %q, want %q", back, text)
	}

	// Capital letters are read, and String writes small letters.
	capitals, err := parseGUID("01234567-89AB-CDEF-1032-547698BADCFE")
	if err != nil {
		t.Fatalf("parseGUID with capital letters: %v", err)
	}
	if capitals != want {
		t.Errorf("parseGUID with capital letters = %+v, want %+v", capitals, want)
	}
}

func TestGUIDStringKeepsLeadingZeros(t *testing.T) {
	value := guid{Data1: 0x1, Data2: 0x2, Data3: 0x3, Data4: [8]byte{0x4, 0x5, 0x6, 0x7, 0x8, 0x9, 0xa, 0xb}}
	const want = "00000001-0002-0003-0405-060708090a0b"
	if got := value.String(); got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
}

func TestParseGUIDRefusesOtherForms(t *testing.T) {
	bad := []string{
		"",
		"01234567-89ab-cdef-1032-547698badcf",    // one character short
		"01234567-89ab-cdef-1032-547698badcfe0",  // one character long
		"{01234567-89ab-cdef-1032-547698badcfe}", // braces
		"0123456789ab-cdef-1032-5476-98badcfe",   // the right length, with the dashes in other places
		"01234567-89ab-cdef-1032-547698badcfg",   // a character that is not a hex digit
		"01234567-89ab-cdef-1032--47698badcfe",   // a dash in the place of a digit
		"01234567 89ab cdef 1032 547698badcfe",   // spaces for dashes
	}
	for _, text := range bad {
		if got, err := parseGUID(text); err == nil {
			t.Errorf("parseGUID(%q) = %v, and no error", text, got)
		}
	}
}

func TestParsePowerScheme(t *testing.T) {
	// The GUID is invented.
	const text = "a1b2c3d4-0001-4002-8003-0123456789ab"
	want, err := parseGUID(text)
	if err != nil {
		t.Fatalf("parseGUID(%q): %v", text, err)
	}
	got, err := parsePowerScheme(text)
	if err != nil {
		t.Fatalf("parsePowerScheme(%q): %v", text, err)
	}
	if got != want {
		t.Errorf("parsePowerScheme(%q) = %s, want %s", text, got, want)
	}
}

func TestParsePowerSchemeRefusesNoScheme(t *testing.T) {
	// A caller that never read a scheme holds one of these two.
	for _, text := range []string{"", "00000000-0000-0000-0000-000000000000"} {
		if got, err := parsePowerScheme(text); !errors.Is(err, errNoPowerScheme) {
			t.Errorf("parsePowerScheme(%q) = %s, %v; want the error for no scheme", text, got, err)
		}
	}
	bad := []string{
		"balanced",                               // a name
		"{a1b2c3d4-0001-4002-8003-0123456789ab}", // braces
		"a1b2c3d4-0001-4002-8003-0123456789a",    // one character short
		" a1b2c3d4-0001-4002-8003-0123456789ab",  // a space in front
	}
	for _, text := range bad {
		if got, err := parsePowerScheme(text); err == nil {
			t.Errorf("parsePowerScheme(%q) = %s, and no error", text, got)
		}
	}
}

// The GUIDs are the ones that Windows defines for these settings.
// "powercfg /query" prints them on every machine.
func TestPowerSettingPlaces(t *testing.T) {
	const (
		display = "7516b95f-f776-4464-8c53-06167f40cc99"
		sleep   = "238c9fa8-0aad-41ed-83f4-97be242c8f20"
		buttons = "4f971e89-eebd-4455-a8de-9e59040e7347"
	)
	tests := []struct {
		name         string
		place        func(source PowerSource) (powerValue, error)
		wantSubgroup string
		wantSetting  string
	}{
		{
			name:         "display timeout",
			place:        func(source PowerSource) (powerValue, error) { return timeoutValue(DisplayTimeout, source) },
			wantSubgroup: display, wantSetting: "3c0bc021-c8a8-4e07-a973-6b14cbcb2b7e",
		},
		{
			name:         "display timeout on the lock screen",
			place:        func(source PowerSource) (powerValue, error) { return timeoutValue(LockDisplayTimeout, source) },
			wantSubgroup: display, wantSetting: "8ec4b3a5-6868-48c2-be75-4f3044be88a7",
		},
		{
			name:         "sleep timeout",
			place:        func(source PowerSource) (powerValue, error) { return timeoutValue(SleepTimeout, source) },
			wantSubgroup: sleep, wantSetting: "29f6c1db-86da-48c5-9fdb-f2b67b1f44da",
		},
		{
			name:         "lid action",
			place:        func(source PowerSource) (powerValue, error) { return actionValue(LidAction, source) },
			wantSubgroup: buttons, wantSetting: "5ca83367-6e45-459f-a27b-476b1d01c936",
		},
		{
			name:         "power button action",
			place:        func(source PowerSource) (powerValue, error) { return actionValue(PowerButtonAction, source) },
			wantSubgroup: buttons, wantSetting: "7648efa3-dd9c-4e3e-b566-50f929386280",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, source := range []PowerSource{PowerSourceAC, PowerSourceBattery} {
				value, err := tt.place(source)
				if err != nil {
					t.Fatalf("source %d: %v", source, err)
				}
				if got := value.subgroup.String(); got != tt.wantSubgroup {
					t.Errorf("source %d: subgroup = %s, want %s", source, got, tt.wantSubgroup)
				}
				if got := value.setting.String(); got != tt.wantSetting {
					t.Errorf("source %d: setting = %s, want %s", source, got, tt.wantSetting)
				}
				if value.source != source {
					t.Errorf("source = %d, want %d", value.source, source)
				}
			}
			// A power scheme holds a value for AC and a value for battery,
			// and for no other source.
			for _, source := range []PowerSource{PowerSourceUnknown, PowerSource(3), PowerSource(-1)} {
				if value, err := tt.place(source); err == nil {
					t.Errorf("source %d: got %+v, and no error", source, value)
				}
			}
		})
	}
}

func TestPowerSettingPlacesRefuseAnUnknownSetting(t *testing.T) {
	for _, setting := range []PowerTimeoutSetting{0, SleepTimeout + 1, -1} {
		if value, err := timeoutValue(setting, PowerSourceAC); err == nil {
			t.Errorf("timeoutValue(%d) = %+v, and no error", setting, value)
		}
	}
	for _, setting := range []PowerActionSetting{0, PowerButtonAction + 1, -1} {
		if value, err := actionValue(setting, PowerSourceBattery); err == nil {
			t.Errorf("actionValue(%d) = %+v, and no error", setting, value)
		}
	}
}

func TestNewPowerValueRefusesTextThatIsNoGUID(t *testing.T) {
	const good = "01234567-89ab-cdef-1032-547698badcfe"
	if _, err := newPowerValue("not a GUID", good, PowerSourceAC); err == nil {
		t.Error("a subgroup that is no GUID: no error")
	}
	if _, err := newPowerValue(good, "not a GUID", PowerSourceAC); err == nil {
		t.Error("a setting that is no GUID: no error")
	}
	if _, err := newPowerValue(good, good, PowerSourceBattery); err != nil {
		t.Errorf("two GUIDs and the battery source: %v", err)
	}
}

func TestPowerTimeoutFromSeconds(t *testing.T) {
	tests := []struct {
		seconds uint32
		want    PowerTimeout
	}{
		{0, PowerTimeout{Never: true}},
		{1, PowerTimeout{After: time.Second}},
		{180, PowerTimeout{After: 3 * time.Minute}},
		{math.MaxUint32, PowerTimeout{After: math.MaxUint32 * time.Second}},
	}
	for _, tt := range tests {
		got := powerTimeoutFromSeconds(tt.seconds)
		if got != tt.want {
			t.Errorf("powerTimeoutFromSeconds(%d) = %+v, want %+v", tt.seconds, got, tt.want)
		}
		// Every number that a power scheme can hold comes back unchanged.
		back, err := powerTimeoutSeconds(got)
		if err != nil || back != tt.seconds {
			t.Errorf("powerTimeoutSeconds(%+v) = %d, %v; want %d", got, back, err, tt.seconds)
		}
	}
}

func TestPowerTimeoutSeconds(t *testing.T) {
	good := []struct {
		timeout PowerTimeout
		want    uint32
	}{
		{PowerTimeout{Never: true}, 0},
		{PowerTimeout{After: time.Second}, 1},
		{PowerTimeout{After: 45 * time.Minute}, 2700},
		{PowerTimeout{After: math.MaxUint32 * time.Second}, math.MaxUint32},
	}
	for _, tt := range good {
		got, err := powerTimeoutSeconds(tt.timeout)
		if err != nil {
			t.Errorf("powerTimeoutSeconds(%+v): %v", tt.timeout, err)
			continue
		}
		if got != tt.want {
			t.Errorf("powerTimeoutSeconds(%+v) = %d, want %d", tt.timeout, got, tt.want)
		}
	}

	bad := []struct {
		name    string
		timeout PowerTimeout
	}{
		{"the zero value: zero seconds means never to Windows", PowerTimeout{}},
		{"never, and a time as well", PowerTimeout{Never: true, After: time.Minute}},
		{"a time below zero", PowerTimeout{After: -time.Second}},
		{"a part of a second", PowerTimeout{After: 1500 * time.Millisecond}},
		{"less than one second", PowerTimeout{After: time.Millisecond}},
		{"one second more than a power scheme can hold", PowerTimeout{After: (math.MaxUint32 + 1) * time.Second}},
		{"the longest time that Go can hold", PowerTimeout{After: math.MaxInt64}},
	}
	for _, tt := range bad {
		if got, err := powerTimeoutSeconds(tt.timeout); err == nil {
			t.Errorf("%s: powerTimeoutSeconds(%+v) = %d, and no error", tt.name, tt.timeout, got)
		}
	}
}

func TestPowerActionIndex(t *testing.T) {
	tests := []struct {
		name    string
		setting PowerActionSetting
		action  PowerAction
		want    uint32
		wantErr bool
	}{
		{name: "lid: do nothing", setting: LidAction, action: PowerActionNothing, want: 0},
		{name: "lid: sleep", setting: LidAction, action: PowerActionSleep, want: 1},
		{name: "lid: hibernate", setting: LidAction, action: PowerActionHibernate, want: 2},
		{name: "lid: shut down", setting: LidAction, action: PowerActionShutDown, want: 3},
		{name: "lid: Windows does not offer display off", setting: LidAction, action: PowerActionDisplayOff, wantErr: true},
		{name: "power button: do nothing", setting: PowerButtonAction, action: PowerActionNothing, want: 0},
		{name: "power button: hibernate", setting: PowerButtonAction, action: PowerActionHibernate, want: 2},
		{name: "power button: display off", setting: PowerButtonAction, action: PowerActionDisplayOff, want: 4},
		{name: "power button: an action without a name", setting: PowerButtonAction, action: PowerAction(5), wantErr: true},
		{name: "a setting that does not exist", setting: PowerActionSetting(0), action: PowerActionSleep, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := powerActionIndex(tt.setting, tt.action)
			if tt.wantErr {
				if err == nil {
					t.Errorf("powerActionIndex(%d, %d) = %d, and no error", tt.setting, tt.action, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("powerActionIndex(%d, %d): %v", tt.setting, tt.action, err)
			}
			if got != tt.want {
				t.Errorf("powerActionIndex(%d, %d) = %d, want %d", tt.setting, tt.action, got, tt.want)
			}
		})
	}
}
