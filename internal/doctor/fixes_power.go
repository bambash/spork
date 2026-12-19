package doctor

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"spork/internal/api/apitypes"
	"spork/internal/winsys"
)

// The IDs of the power fixes.
const (
	fixLidOnAC      = "power.lid-ac-nothing"
	fixBatterySleep = "power.battery-sleep-10m"
)

// activeScheme is the Target of a power fix: the active scheme at preview
// and at apply. Undo uses the scheme that the journal recorded.
func activeScheme(power PowerStore) func(context.Context) (string, error) {
	return func(context.Context) (string, error) { return power.ActiveScheme() }
}

// policyRefusal returns the refusal of a fix whose setting group policy
// sets, or nil. A failed read of the policy does not stop the fix: the write
// then shows what Windows allows.
func policyRefusal(locked bool, err error) error {
	if err == nil && locked {
		return &Error{Code: apitypes.CodeFixRefused,
			Message: "Your organisation sets this power setting by policy, so a change by Spork would have no effect. Ask the administrator of the machine."}
	}
	return nil
}

// powerWriteResult turns the error of a power write into the error of a fix.
// ErrPowerValueNotApplied means that the plan holds the value and Windows
// uses it when that plan is active, so the change counts as done. Access
// denied becomes a refusal that says what to do: Spork never asks for
// elevation and never tries again as another user.
func powerWriteResult(fixID string, err error) error {
	switch {
	case err == nil, errors.Is(err, winsys.ErrPowerValueNotApplied):
		return nil
	case errors.Is(err, fs.ErrPermission):
		return &Error{Code: apitypes.CodeFixRefused, Message: fmt.Sprintf(
			"Windows refused the change: it needs administrator rights on this machine. Run \"spork doctor --fix %s\" in a terminal that runs as administrator.", fixID)}
	}
	return fmt.Errorf("write the power setting: %w", err)
}

// lidOnACFix sets the lid action on AC power of the active scheme to do
// nothing. It changes that one value and no other.
func lidOnACFix(power PowerStore) *Fix {
	return &Fix{
		ID:       fixLidOnAC,
		Change:   "Sets what closing the lid does on AC power, in the active power plan, to do nothing. The action on battery stays as it is.",
		Proposed: actionWords(winsys.PowerActionNothing),
		Target:   activeScheme(power),
		Read: func(_ context.Context, scheme string) (string, error) {
			a, err := power.ReadAction(scheme, winsys.LidAction, winsys.PowerSourceAC)
			if err != nil {
				return "", fmt.Errorf("read the lid action on AC power: %w", err)
			}
			return actionWords(a), nil
		},
		Apply: func(_ context.Context, scheme string) error {
			if err := policyRefusal(power.ActionSetByPolicy(winsys.LidAction, winsys.PowerSourceAC)); err != nil {
				return err
			}
			return powerWriteResult(fixLidOnAC, power.WriteAction(scheme, winsys.LidAction, winsys.PowerSourceAC, winsys.PowerActionNothing))
		},
		Restore: func(_ context.Context, scheme, previous string) error {
			a, err := parseActionWords(previous)
			if err != nil {
				return err
			}
			return powerWriteResult(fixLidOnAC, power.WriteAction(scheme, winsys.LidAction, winsys.PowerSourceAC, a))
		},
	}
}

// batterySleepFix raises the sleep timeout on battery of the active scheme
// to minBatterySleep. It changes only a timeout that is shorter, and that
// one value only.
func batterySleepFix(power PowerStore) *Fix {
	target := winsys.PowerTimeout{After: minBatterySleep}
	return &Fix{
		ID:       fixBatterySleep,
		Change:   "Sets the sleep timeout on battery, in the active power plan, to 10 minutes.",
		Proposed: timeoutWords(target),
		Target:   activeScheme(power),
		Read: func(_ context.Context, scheme string) (string, error) {
			t, err := power.ReadTimeout(scheme, winsys.SleepTimeout, winsys.PowerSourceBattery)
			if err != nil {
				return "", fmt.Errorf("read the sleep timeout on battery: %w", err)
			}
			return timeoutWords(t), nil
		},
		Apply: func(_ context.Context, scheme string) error {
			if err := policyRefusal(power.TimeoutSetByPolicy(winsys.SleepTimeout, winsys.PowerSourceBattery)); err != nil {
				return err
			}
			t, err := power.ReadTimeout(scheme, winsys.SleepTimeout, winsys.PowerSourceBattery)
			if err != nil {
				return fmt.Errorf("read the sleep timeout on battery: %w", err)
			}
			if t.Never || t.After >= minBatterySleep {
				return &Error{Code: apitypes.CodeFixRefused, Message: fmt.Sprintf(
					"The sleep timeout on battery is %s. Spork raises only a timeout that is shorter than 10 minutes.", timeoutWords(t))}
			}
			return powerWriteResult(fixBatterySleep, power.WriteTimeout(scheme, winsys.SleepTimeout, winsys.PowerSourceBattery, target))
		},
		Restore: func(_ context.Context, scheme, previous string) error {
			t, err := parseTimeoutWords(previous)
			if err != nil {
				return err
			}
			return powerWriteResult(fixBatterySleep, power.WriteTimeout(scheme, winsys.SleepTimeout, winsys.PowerSourceBattery, t))
		},
	}
}
