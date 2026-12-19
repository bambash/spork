package doctor

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"spork/internal/api/apitypes"
	"spork/internal/winsys"
)

// minBatterySleep is the shortest sleep timeout on battery that power.sleep
// accepts. The battery sleep fix raises a shorter timeout to it.
const minBatterySleep = 10 * time.Minute

// guardNote says what the sleep guard does not cover.
const guardNote = "The sleep guard does not stop the lid or the power button: closing the lid or pressing the button does what the power plan says, also while a model is loaded."

// powerUnreadable is the result of a power check that cannot read: on a
// system other than Windows, without a power store, or when Windows does not
// answer. It is information, not a failure.
func powerUnreadable(err error, evidence []apitypes.DoctorEvidence) Result {
	if err != nil && !errors.Is(err, winsys.ErrUnsupported) {
		evidence = append(evidence, apitypes.DoctorEvidence{Label: "error", Value: err.Error()})
	}
	return Result{Status: apitypes.DoctorInfo, Summary: "Spork cannot read this power setting here.",
		Explanation: "The power checks read the settings of Windows. On another system, or when Windows does not answer, they cannot tell.",
		Evidence:    evidence}
}

// powerReads reads values of the active scheme and collects them as
// evidence.
type powerReads struct {
	power    PowerStore
	scheme   string
	evidence []apitypes.DoctorEvidence
}

// newPowerReads reads the active scheme. The evidence starts with the plan.
func newPowerReads(power PowerStore) (*powerReads, error) {
	if power == nil {
		return nil, winsys.ErrUnsupported
	}
	scheme, err := power.ActiveScheme()
	if err != nil {
		return nil, err
	}
	return &powerReads{power: power, scheme: scheme,
		evidence: []apitypes.DoctorEvidence{{Label: "power plan", Value: schemeName(scheme)}}}, nil
}

func (r *powerReads) add(label, value string) {
	r.evidence = append(r.evidence, apitypes.DoctorEvidence{Label: label, Value: value})
}

// timeout reads a timeout and adds it to the evidence. It returns false when
// the plan has no value or the read fails.
func (r *powerReads) timeout(label string, setting winsys.PowerTimeoutSetting, source winsys.PowerSource) (winsys.PowerTimeout, bool) {
	t, err := r.power.ReadTimeout(r.scheme, setting, source)
	if err != nil {
		r.add(label, readFailure(err))
		return winsys.PowerTimeout{}, false
	}
	r.add(label, timeoutWords(t))
	return t, true
}

// action reads an action and adds it to the evidence. It returns false when
// the plan has no value or the read fails.
func (r *powerReads) action(label string, setting winsys.PowerActionSetting, source winsys.PowerSource) (winsys.PowerAction, bool) {
	a, err := r.power.ReadAction(r.scheme, setting, source)
	if err != nil {
		r.add(label, readFailure(err))
		return 0, false
	}
	r.add(label, actionWords(a))
	return a, true
}

// readFailure is the evidence of a value that cannot be read.
func readFailure(err error) string {
	if errors.Is(err, winsys.ErrPowerValueNotPresent) {
		return "not set"
	}
	return "cannot read: " + err.Error()
}

// schemeName returns the name of a built-in power scheme, or "a custom
// plan". Spork never reads the name of a plan, because a user can give a
// plan any name.
func schemeName(scheme string) string {
	switch strings.ToLower(scheme) {
	case "381b4222-f694-41f0-9685-ff5bb260df2e":
		return "Balanced"
	case "8c5e7fda-e8bf-4a96-9a85-a6e23a8c635c":
		return "High performance"
	case "a1841308-3541-4fab-bc81-f71556f20b4a":
		return "Power saver"
	case "e9a42b02-d5df-448d-aa00-03f14749eb61":
		return "Ultimate Performance"
	}
	return "a custom plan"
}

// timeoutWords gives a timeout in words that parseTimeoutWords reads back:
// "never", "1 minute", "10 minutes", or seconds when the minutes are not
// whole.
func timeoutWords(t winsys.PowerTimeout) string {
	if t.Never {
		return "never"
	}
	if t.After%time.Minute == 0 {
		return plural(int64(t.After/time.Minute), "minute")
	}
	return plural(int64(t.After/time.Second), "second")
}

// parseTimeoutWords reads the words of timeoutWords.
func parseTimeoutWords(s string) (winsys.PowerTimeout, error) {
	if s == "never" {
		return winsys.PowerTimeout{Never: true}, nil
	}
	var n int64
	var unit string
	if _, err := fmt.Sscanf(s, "%d %s", &n, &unit); err != nil || n <= 0 {
		return winsys.PowerTimeout{}, fmt.Errorf("read the timeout %q: not a timeout in words", s)
	}
	switch unit {
	case "minute", "minutes":
		return winsys.PowerTimeout{After: time.Duration(n) * time.Minute}, nil
	case "second", "seconds":
		return winsys.PowerTimeout{After: time.Duration(n) * time.Second}, nil
	}
	return winsys.PowerTimeout{}, fmt.Errorf("read the timeout %q: not a timeout in words", s)
}

// powerActions are the actions with a name, in the order of their numbers.
func powerActions() []winsys.PowerAction {
	return []winsys.PowerAction{winsys.PowerActionNothing, winsys.PowerActionSleep,
		winsys.PowerActionHibernate, winsys.PowerActionShutDown, winsys.PowerActionDisplayOff}
}

// actionWords gives an action in words that parseActionWords reads back.
func actionWords(a winsys.PowerAction) string {
	switch a {
	case winsys.PowerActionNothing:
		return "do nothing"
	case winsys.PowerActionSleep:
		return "sleep"
	case winsys.PowerActionHibernate:
		return "hibernate"
	case winsys.PowerActionShutDown:
		return "shut down"
	case winsys.PowerActionDisplayOff:
		return "turn off the display"
	}
	return fmt.Sprintf("action %d", uint32(a))
}

// parseActionWords reads the words of actionWords.
func parseActionWords(s string) (winsys.PowerAction, error) {
	for _, a := range powerActions() {
		if actionWords(a) == s {
			return a, nil
		}
	}
	var n uint32
	if _, err := fmt.Sscanf(s, "action %d", &n); err == nil {
		return winsys.PowerAction(n), nil
	}
	return 0, fmt.Errorf("read the action %q: not an action in words", s)
}

// plural gives a count with its unit, such as "1 day" or "3 days".
func plural(n int64, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

// durationWords gives a duration in days and hours, or in minutes below an
// hour.
func durationWords(d time.Duration) string {
	if d < time.Hour {
		return plural(int64(d/time.Minute), "minute")
	}
	days := int64(d / (24 * time.Hour))
	hours := int64(d % (24 * time.Hour) / time.Hour)
	switch {
	case days == 0:
		return plural(hours, "hour")
	case hours == 0:
		return plural(days, "day")
	}
	return plural(days, "day") + " and " + plural(hours, "hour")
}

// onOff gives a setting as on or off.
func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

// stopsTheMachine says whether an action ends the work of the machine:
// sleep, hibernate or shut down.
func stopsTheMachine(a winsys.PowerAction) bool {
	return a == winsys.PowerActionSleep || a == winsys.PowerActionHibernate || a == winsys.PowerActionShutDown
}

// powerSleep checks the sleep and display timeouts of the active power plan
// and the sleep guard setting. It offers the battery sleep fix when the sleep
// timeout on battery is shorter than minBatterySleep and no policy sets it.
func powerSleep(power PowerStore, sleepGuard bool) Check {
	c := Check{ID: "power.sleep", Title: "Sleep and display timeouts", Group: GroupPower,
		Run: func(context.Context) Result {
			reads, err := newPowerReads(power)
			if err != nil {
				return powerUnreadable(err, nil)
			}
			// A plan can hold battery values on a machine without a battery.
			// Those values do nothing, so they are not read or graded there.
			batteries := true
			if caps, err := power.Capabilities(); err == nil && !caps.BatteriesPresent {
				batteries = false
			}
			acSleep, acOK := reads.timeout("sleep on AC", winsys.SleepTimeout, winsys.PowerSourceAC)
			var dcSleep winsys.PowerTimeout
			dcOK := false
			if batteries {
				dcSleep, dcOK = reads.timeout("sleep on battery", winsys.SleepTimeout, winsys.PowerSourceBattery)
			} else {
				reads.add("battery", "none")
			}
			reads.timeout("display off on AC", winsys.DisplayTimeout, winsys.PowerSourceAC)
			if batteries {
				reads.timeout("display off on battery", winsys.DisplayTimeout, winsys.PowerSourceBattery)
			}
			reads.add("sleep guard setting", onOff(sleepGuard))
			if !acOK && !dcOK {
				return powerUnreadable(nil, reads.evidence)
			}
			const risk = "Sleep with a model in memory can crash this machine, and a timeout this short starts a sleep in a short pause."
			if dcOK && !dcSleep.Never && dcSleep.After < minBatterySleep {
				r := Result{Status: apitypes.DoctorWarn,
					Summary:     "On battery, Windows puts the machine to sleep after " + timeoutWords(dcSleep) + " without input.",
					Explanation: risk + " The fix raises it to 10 minutes in the active power plan.",
					FieldNote:   "FN-01", OfferFix: true}
				if locked, err := power.TimeoutSetByPolicy(winsys.SleepTimeout, winsys.PowerSourceBattery); err == nil && locked {
					reads.add("sleep on battery set by", "your organisation")
					r.OfferFix = false
					r.Explanation = risk + " Your organisation sets this timeout by policy, so Spork offers no fix: ask the administrator of the machine."
				}
				r.Evidence = reads.evidence
				return r
			}
			if !sleepGuard && ((acOK && !acSleep.Never) || (dcOK && !dcSleep.Never)) {
				return Result{Status: apitypes.DoctorWarn,
					Summary: "The sleep guard is off, and Windows puts the machine to sleep after a time without input.",
					Explanation: "Sleep with a model in memory can crash this machine. Turn the sleep guard on with " +
						"\"spork config set power.sleep_guard true\", or set the sleep timeouts to never while the machine serves.",
					Evidence: reads.evidence, FieldNote: "FN-01"}
			}
			return Result{Status: apitypes.DoctorOK, Summary: "The sleep settings do not put a loaded model at risk.",
				Evidence: reads.evidence, FieldNote: "FN-01"}
		}}
	if power != nil {
		c.Fix = batterySleepFix(power)
	}
	return c
}

// powerLid checks what the lid and the power button do. It offers the lid
// fix when closing the lid on AC power stops the machine and no policy sets
// the action.
func powerLid(power PowerStore) Check {
	c := Check{ID: "power.lid", Title: "The lid and the power button", Group: GroupPower,
		Run: func(context.Context) Result {
			reads, err := newPowerReads(power)
			if err != nil {
				return powerUnreadable(err, nil)
			}
			lidAC, lidOK := reads.action("lid on AC", winsys.LidAction, winsys.PowerSourceAC)
			reads.action("lid on battery", winsys.LidAction, winsys.PowerSourceBattery)
			reads.action("power button on AC", winsys.PowerButtonAction, winsys.PowerSourceAC)
			reads.action("power button on battery", winsys.PowerButtonAction, winsys.PowerSourceBattery)
			if caps, err := power.Capabilities(); err == nil && !caps.LidPresent {
				reads.add("lid", "none")
				return Result{Status: apitypes.DoctorInfo, Summary: "This machine has no lid.",
					Explanation: guardNote, Evidence: reads.evidence, FieldNote: "FN-03"}
			}
			if !lidOK {
				return powerUnreadable(nil, reads.evidence)
			}
			if stopsTheMachine(lidAC) {
				r := Result{Status: apitypes.DoctorWarn,
					Summary: "Closing the lid on AC power makes Windows " + actionWords(lidAC) + ".",
					Explanation: guardNote + " Sleep with a model in memory can crash this machine. " +
						"The fix sets the lid action on AC power to do nothing. The action on battery stays as it is.",
					FieldNote: "FN-03", OfferFix: true}
				if locked, err := power.ActionSetByPolicy(winsys.LidAction, winsys.PowerSourceAC); err == nil && locked {
					reads.add("lid on AC set by", "your organisation")
					r.OfferFix = false
					r.Explanation = guardNote + " Your organisation sets the lid action by policy, so Spork offers no fix: ask the administrator of the machine."
				}
				r.Evidence = reads.evidence
				return r
			}
			return Result{Status: apitypes.DoctorOK, Summary: "Closing the lid on AC power does not stop the machine.",
				Explanation: guardNote, Evidence: reads.evidence, FieldNote: "FN-03"}
		}}
	if power != nil {
		c.Fix = lidOnACFix(power)
	}
	return c
}

// powerMode checks the power mode of Windows. Best performance is ok. Another
// mode is a warning on AC power and information on battery, where the mode is
// the user's choice for the battery.
func powerMode(power PowerStore) Check {
	return Check{ID: "power.mode", Title: "The power mode", Group: GroupPower,
		Run: func(context.Context) Result {
			if power == nil {
				return powerUnreadable(nil, nil)
			}
			mode, err := power.Mode()
			if err != nil {
				return powerUnreadable(err, nil)
			}
			evidence := []apitypes.DoctorEvidence{{Label: "power mode", Value: mode.String()}}
			status, serr := power.Status()
			onBattery := serr == nil && status.Source == winsys.PowerSourceBattery
			switch {
			case serr != nil || status.Source == winsys.PowerSourceUnknown:
				evidence = append(evidence, apitypes.DoctorEvidence{Label: "power source", Value: "unknown"})
			case onBattery:
				evidence = append(evidence, apitypes.DoctorEvidence{Label: "power source", Value: "battery"})
			default:
				evidence = append(evidence, apitypes.DoctorEvidence{Label: "power source", Value: "AC"})
			}
			const why = "The power mode changes the speed of the GPU: one owner measured 54.7 against 66.4 TFLOPS. "
			switch {
			case mode == winsys.PowerModeBestPerformance:
				return Result{Status: apitypes.DoctorOK, Summary: "The power mode is Best performance.",
					Evidence: evidence, FieldNote: "FN-13"}
			case mode == winsys.PowerModeOther:
				// Spork cannot judge a mode that it has no name for.
				return Result{Status: apitypes.DoctorInfo, Summary: "The power mode is another mode, which Spork does not name.",
					Explanation: why + "Check the mode in Settings, System, Power & battery. Choose Best performance on external power.",
					Evidence:    evidence, FieldNote: "FN-13"}
			case onBattery:
				return Result{Status: apitypes.DoctorInfo, Summary: "On battery, the power mode is " + mode.String() + ".",
					Explanation: why + "On battery, the mode is your choice. On external power, choose Best performance.",
					Evidence:    evidence, FieldNote: "FN-13"}
			}
			return Result{Status: apitypes.DoctorWarn, Summary: "The power mode is " + mode.String() + ".",
				Explanation: why + "Choose Best performance in Settings, System, Power & battery, while the machine serves on external power.",
				Evidence:    evidence, FieldNote: "FN-13"}
		}}
}

// powerStates reports the sleep states of the machine. It is information.
func powerStates(power PowerStore) Check {
	return Check{ID: "power.states", Title: "The sleep states", Group: GroupPower,
		Run: func(context.Context) Result {
			if power == nil {
				return powerUnreadable(nil, nil)
			}
			caps, err := power.Capabilities()
			if err != nil {
				return powerUnreadable(err, nil)
			}
			evidence := []apitypes.DoctorEvidence{
				{Label: "Modern Standby", Value: yesNo(caps.ModernStandby)},
				{Label: "S3 sleep", Value: yesNo(caps.SleepS3)},
				{Label: "hibernation (S4)", Value: yesNo(caps.HibernateS4)},
				{Label: "hibernation file", Value: yesNo(caps.HibernationFile)},
			}
			summary := "The machine reports no sleep state."
			switch {
			case caps.ModernStandby && !caps.SleepS3:
				summary = "The only sleep state is Modern Standby."
			case caps.SleepS3:
				summary = "The machine has S3 sleep."
			}
			return Result{Status: apitypes.DoctorInfo, Summary: summary,
				Explanation: "On this platform, sleep means Modern Standby. The sleep guard keeps the machine out of it while a model is loaded. Spork never offers S3 as a fix.",
				Evidence:    evidence, FieldNote: "FN-04"}
		}}
}

// powerUptime reports the time since the last full start. It is
// information.
func powerUptime(power PowerStore) Check {
	return Check{ID: "power.uptime", Title: "Time since the last full start", Group: GroupPower,
		Run: func(context.Context) Result {
			if power == nil {
				return powerUnreadable(nil, nil)
			}
			up, err := power.Uptime()
			if err != nil {
				return powerUnreadable(err, nil)
			}
			words := durationWords(up)
			return Result{Status: apitypes.DoctorInfo, Summary: "The last full start was " + words + " ago.",
				Explanation: "\"Shut down\" with Fast Startup does not start Windows afresh. Some stuck power states clear only after a full start: choose Restart.",
				Evidence:    []apitypes.DoctorEvidence{{Label: "since the last full start", Value: words}},
				FieldNote:   "FN-12"}
		}}
}
