package winsys

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"time"
)

// ErrPowerValueNotPresent is the error of ReadPowerTimeout and
// ReadPowerAction when Windows has no value for the setting in the scheme.
// Either the machine does not have the setting, or Windows does not have the
// scheme: on Windows 11 both give the same answer.
var ErrPowerValueNotPresent = errors.New("winsys: the power scheme has no value for this setting")

// PowerTimeoutSetting names a timeout of a power scheme.
type PowerTimeoutSetting int

const (
	// DisplayTimeout is the time without input after which Windows turns
	// the display off.
	DisplayTimeout PowerTimeoutSetting = iota + 1
	// LockDisplayTimeout is the time without input after which Windows
	// turns the display off while the session is locked.
	LockDisplayTimeout
	// SleepTimeout is the time without input after which Windows puts the
	// system to sleep.
	SleepTimeout
)

// PowerActionSetting names a setting of a power scheme that holds an action.
type PowerActionSetting int

const (
	// LidAction is what Windows does when the lid closes.
	LidAction PowerActionSetting = iota + 1
	// PowerButtonAction is what Windows does when the user presses the
	// power button.
	PowerButtonAction
)

// PowerTimeout is the value of a timeout of a power scheme.
type PowerTimeout struct {
	// Never is true when the timeout is turned off: Windows never acts.
	Never bool
	// After is the time without input after which Windows acts. Windows
	// stores it in whole seconds. It is zero when Never is true.
	After time.Duration
}

// PowerAction is what Windows does when the lid closes or the user presses
// the power button. The numbers are the values that a power scheme holds.
// Windows can hold a number that has no name here.
type PowerAction uint32

const (
	// PowerActionNothing does nothing.
	PowerActionNothing PowerAction = 0
	// PowerActionSleep puts the system to sleep.
	PowerActionSleep PowerAction = 1
	// PowerActionHibernate puts the system into hibernation.
	PowerActionHibernate PowerAction = 2
	// PowerActionShutDown shuts the system down.
	PowerActionShutDown PowerAction = 3
	// PowerActionDisplayOff turns the display off. Windows offers it for
	// the power button and not for the lid.
	PowerActionDisplayOff PowerAction = 4
)

// The GUIDs of the power settings that this package reads and writes, and of
// their subgroups, in the text form that powercfg prints.
const (
	powerSubgroupDisplay = "7516b95f-f776-4464-8c53-06167f40cc99"
	powerSubgroupSleep   = "238c9fa8-0aad-41ed-83f4-97be242c8f20"
	powerSubgroupButtons = "4f971e89-eebd-4455-a8de-9e59040e7347"

	powerSettingDisplayTimeout     = "3c0bc021-c8a8-4e07-a973-6b14cbcb2b7e"
	powerSettingLockDisplayTimeout = "8ec4b3a5-6868-48c2-be75-4f3044be88a7"
	powerSettingSleepTimeout       = "29f6c1db-86da-48c5-9fdb-f2b67b1f44da"
	powerSettingLidAction          = "5ca83367-6e45-459f-a27b-476b1d01c936"
	powerSettingPowerButtonAction  = "7648efa3-dd9c-4e3e-b566-50f929386280"
)

// powerValue names one number of a power scheme: a setting, by the GUID of
// its subgroup and its own GUID, and the power source that the number is
// for. A value of this type has been checked: the source is AC or battery.
type powerValue struct {
	subgroup guid
	setting  guid
	source   PowerSource
}

// newPowerValue checks the parts of a powerValue and puts them together.
func newPowerValue(subgroup, setting string, source PowerSource) (powerValue, error) {
	if source != PowerSourceAC && source != PowerSourceBattery {
		return powerValue{}, errors.New("the power source must be AC or battery")
	}
	value := powerValue{source: source}
	var err error
	if value.subgroup, err = parseGUID(subgroup); err != nil {
		return powerValue{}, err
	}
	if value.setting, err = parseGUID(setting); err != nil {
		return powerValue{}, err
	}
	return value, nil
}

// timeoutValue returns the place of a timeout in a power scheme.
func timeoutValue(setting PowerTimeoutSetting, source PowerSource) (powerValue, error) {
	switch setting {
	case DisplayTimeout:
		return newPowerValue(powerSubgroupDisplay, powerSettingDisplayTimeout, source)
	case LockDisplayTimeout:
		return newPowerValue(powerSubgroupDisplay, powerSettingLockDisplayTimeout, source)
	case SleepTimeout:
		return newPowerValue(powerSubgroupSleep, powerSettingSleepTimeout, source)
	default:
		return powerValue{}, fmt.Errorf("no timeout has the number %d", setting)
	}
}

// actionValue returns the place of an action in a power scheme.
func actionValue(setting PowerActionSetting, source PowerSource) (powerValue, error) {
	switch setting {
	case LidAction:
		return newPowerValue(powerSubgroupButtons, powerSettingLidAction, source)
	case PowerButtonAction:
		return newPowerValue(powerSubgroupButtons, powerSettingPowerButtonAction, source)
	default:
		return powerValue{}, fmt.Errorf("no action setting has the number %d", setting)
	}
}

// errNoPowerScheme is the error of a power plan read or write that got no
// power scheme.
var errNoPowerScheme = errors.New("no power scheme is given: pass the GUID from ActivePowerScheme")

// parsePowerScheme reads the GUID of a power scheme from the text form that
// ActivePowerScheme returns. It refuses the empty text and the GUID of zeros:
// no power scheme has them, and they are what a caller holds that never read
// a scheme.
func parsePowerScheme(text string) (guid, error) {
	if text == "" {
		return guid{}, errNoPowerScheme
	}
	scheme, err := parseGUID(text)
	if err != nil {
		return guid{}, fmt.Errorf("power scheme: %w", err)
	}
	if scheme == (guid{}) {
		return guid{}, errNoPowerScheme
	}
	return scheme, nil
}

// guid is a GUID in the layout of Windows.
type guid struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

// parseGUID reads a GUID from its text form without braces, such as
// "7516b95f-f776-4464-8c53-06167f40cc99".
func parseGUID(text string) (guid, error) {
	if len(text) != 36 || text[8] != '-' || text[13] != '-' || text[18] != '-' || text[23] != '-' {
		return guid{}, fmt.Errorf("parse GUID %q: not in the form 8-4-4-4-12", text)
	}
	raw, err := hex.DecodeString(text[0:8] + text[9:13] + text[14:18] + text[19:23] + text[24:36])
	if err != nil {
		return guid{}, fmt.Errorf("parse GUID %q: %w", text, err)
	}
	// The text holds the three numbers with the high byte first, and then
	// the eight bytes in their order.
	parsed := guid{
		Data1: binary.BigEndian.Uint32(raw[0:4]),
		Data2: binary.BigEndian.Uint16(raw[4:6]),
		Data3: binary.BigEndian.Uint16(raw[6:8]),
	}
	copy(parsed.Data4[:], raw[8:16])
	return parsed, nil
}

// String returns the GUID in the text form that powercfg prints: lower case,
// no braces.
func (g guid) String() string {
	return fmt.Sprintf("%08x-%04x-%04x-%x-%x", g.Data1, g.Data2, g.Data3, g.Data4[:2], g.Data4[2:])
}

// powerTimeoutFromSeconds turns the number that a power scheme holds for a
// timeout into a PowerTimeout. The number is a count of seconds, and zero
// when the timeout is turned off.
func powerTimeoutFromSeconds(seconds uint32) PowerTimeout {
	if seconds == 0 {
		return PowerTimeout{Never: true}
	}
	return PowerTimeout{After: time.Duration(seconds) * time.Second}
}

// powerTimeoutSeconds returns the number that a power scheme holds for the
// timeout. It refuses a value that Windows cannot hold, and a value that
// would read back as another one.
func powerTimeoutSeconds(timeout PowerTimeout) (uint32, error) {
	if timeout.Never {
		if timeout.After != 0 {
			return 0, fmt.Errorf("the timeout is never and also %v: give one of them", timeout.After)
		}
		return 0, nil
	}
	switch {
	case timeout.After <= 0:
		// Zero seconds means "never" to Windows.
		return 0, fmt.Errorf("the timeout %v is not more than zero: set Never to turn a timeout off", timeout.After)
	case timeout.After%time.Second != 0:
		return 0, fmt.Errorf("the timeout %v is not a whole number of seconds", timeout.After)
	case timeout.After/time.Second > math.MaxUint32:
		return 0, fmt.Errorf("the timeout %v is longer than a power scheme can hold", timeout.After)
	}
	return uint32(timeout.After / time.Second), nil
}

// powerActionIndex returns the number that a power scheme holds for the
// action. It refuses an action that Windows does not offer for the setting.
func powerActionIndex(setting PowerActionSetting, action PowerAction) (uint32, error) {
	var last PowerAction
	switch setting {
	case LidAction:
		last = PowerActionShutDown
	case PowerButtonAction:
		last = PowerActionDisplayOff
	default:
		return 0, fmt.Errorf("no action setting has the number %d", setting)
	}
	if action > last {
		return 0, fmt.Errorf("the action %d is not one that Windows offers for this setting", action)
	}
	return uint32(action), nil
}
