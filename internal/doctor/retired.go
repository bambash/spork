package doctor

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/winsys"
)

// The IDs of the retired fixes. Each one changed one value of a power plan.
// Doctor does not offer them: the right power settings differ by machine and
// by owner, and a write of a plan makes Windows apply every stored value of
// that plan. An undo journal can still hold an entry of one, so Undo can
// still put its old value back.
const (
	fixLidOnAC      = "power.lid-ac-nothing"
	fixBatterySleep = "power.battery-sleep-10m"
)

// retiredTitle is the title of the finding of an applied retired fix.
const retiredTitle = "An applied fix that Spork no longer offers"

// retiredExplanation is the explanation of the finding of an applied
// retired fix.
const retiredExplanation = "Doctor does not check or change power settings, because the right values differ by machine and by owner. " +
	"The fix stays in place until you undo it. The undo puts back the value from before the fix."

// retiredFixes returns the retired fixes, in the order of the report. They
// have Read and Restore only, because Doctor never previews or applies them.
// With a nil power store every read and write fails and changes nothing.
func retiredFixes(power PowerStore) []*Fix {
	return []*Fix{lidOnACFix(power), batterySleepFix(power)}
}

// lidOnACFix reads and puts back the lid action on AC power of the scheme
// that the journal recorded.
func lidOnACFix(power PowerStore) *Fix {
	return &Fix{
		ID:     fixLidOnAC,
		Change: "Sets what closing the lid does on AC power, in the active power plan, to do nothing. The action on battery stays as it is.",
		Read: func(_ context.Context, scheme string) (string, error) {
			if power == nil {
				return "", winsys.ErrUnsupported
			}
			a, err := power.ReadAction(scheme, winsys.LidAction, winsys.PowerSourceAC)
			if err != nil {
				return "", fmt.Errorf("read the lid action on AC power: %w", err)
			}
			return actionWords(a), nil
		},
		Restore: func(_ context.Context, scheme, previous string) error {
			if power == nil {
				return winsys.ErrUnsupported
			}
			a, err := parseActionWords(previous)
			if err != nil {
				return err
			}
			return powerWriteResult(fixLidOnAC, power.WriteAction(scheme, winsys.LidAction, winsys.PowerSourceAC, a))
		},
	}
}

// batterySleepFix reads and puts back the sleep timeout on battery of the
// scheme that the journal recorded.
func batterySleepFix(power PowerStore) *Fix {
	return &Fix{
		ID:     fixBatterySleep,
		Change: "Sets the sleep timeout on battery, in the active power plan, to 10 minutes.",
		Read: func(_ context.Context, scheme string) (string, error) {
			if power == nil {
				return "", winsys.ErrUnsupported
			}
			t, err := power.ReadTimeout(scheme, winsys.SleepTimeout, winsys.PowerSourceBattery)
			if err != nil {
				return "", fmt.Errorf("read the sleep timeout on battery: %w", err)
			}
			return timeoutWords(t), nil
		},
		Restore: func(_ context.Context, scheme, previous string) error {
			if power == nil {
				return winsys.ErrUnsupported
			}
			t, err := parseTimeoutWords(previous)
			if err != nil {
				return err
			}
			return powerWriteResult(fixBatterySleep, power.WriteTimeout(scheme, winsys.SleepTimeout, winsys.PowerSourceBattery, t))
		},
	}
}

// retiredFix returns the retired fix with an ID, or nil.
func (d *Doctor) retiredFix(id string) *Fix {
	for _, f := range d.retired {
		if f.ID == id {
			return f
		}
	}
	return nil
}

// retiredFindings returns one finding for each retired fix that the undo
// journal holds, in the order of retiredFixes. The finding names the fix as
// applied, so the report shows how to undo it. A journal that cannot be read
// gives none, with a warning in the log.
func (d *Doctor) retiredFindings() []apitypes.DoctorFinding {
	var out []apitypes.DoctorFinding
	for _, f := range d.retired {
		e, ok, err := d.journal.find(f.ID)
		if err != nil {
			d.log.Warn("the doctor cannot read its undo journal", "error", err)
			return nil
		}
		if !ok {
			continue
		}
		w := f.wire(true)
		out = append(out, apitypes.DoctorFinding{
			Check:       f.ID,
			Title:       retiredTitle,
			Status:      apitypes.DoctorInfo,
			Summary:     fmt.Sprintf("Spork applied the fix %s to a power plan, and no longer offers it.", f.ID),
			Explanation: retiredExplanation,
			Evidence: []apitypes.DoctorEvidence{
				{Label: "value before the fix", Value: e.Previous},
				{Label: "value that the fix set", Value: e.Value},
				{Label: "applied at", Value: e.AppliedAt.UTC().Format(time.RFC3339)},
			},
			Fix: &w,
		})
	}
	return out
}

// powerWriteResult turns the error of a power write into the error of an
// undo. ErrPowerValueNotApplied means that the plan holds the value and
// Windows uses it when that plan is active, so the write counts as done.
// Access denied becomes a refusal that says what to do: Spork never asks for
// elevation and never tries again as another user.
func powerWriteResult(fixID string, err error) error {
	switch {
	case err == nil, errors.Is(err, winsys.ErrPowerValueNotApplied):
		return nil
	case errors.Is(err, fs.ErrPermission):
		return &Error{Code: apitypes.CodeFixRefused, Message: fmt.Sprintf(
			"Windows refused the change: it needs administrator rights on this machine. Run \"spork doctor --undo %s\" in a terminal that runs as administrator.", fixID)}
	}
	return fmt.Errorf("write the power setting: %w", err)
}

// timeoutWords gives a timeout in words that parseTimeoutWords reads back:
// "never", "1 minute", "10 minutes", or seconds when the minutes are not
// whole. The journal holds these words, so they must not change.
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

// actionWords gives an action in words that parseActionWords reads back. The
// journal holds these words, so they must not change.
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

// plural gives a count with its unit, such as "1 minute" or "3 minutes".
func plural(n int64, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}
