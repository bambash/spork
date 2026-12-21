package advisor

import (
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
)

// noFreePortNextStep is the next step for a load that finds no free port.
const noFreePortNextStep = "Unload a model, or close the program that holds the engine ports, then load again."

// AdviseRefusal returns the advice for a load that the daemon refused before
// any process started. code is the error code of the refusal, as the wire
// types name it. key is the launch setting that the refusal names, when it
// names one. The second result is false for a code that carries no advice:
// the caller then keeps its message as it is.
//
// The key enters the text only when it is a plain option name, and the
// caller must pass only a key that the start sent.
func AdviseRefusal(code, key string) (Advice, bool) {
	switch code {
	case apitypes.CodeLaunchRefused:
		return refusedSetting(key), true
	case apitypes.CodeNoFreePort:
		return Advice{
			Code:     "no_free_port",
			Certain:  true,
			Cause:    "Every port of the engine port range is in use, so the engine has no port to listen on.",
			NextStep: noFreePortNextStep,
			Action:   ActionNone,
			Harmless: []int{},
		}, true
	}
	return Advice{}, false
}

// refusedSetting is the advice for a refused launch setting. The setting name
// enters the text only when it is a plain option name.
func refusedSetting(key string) Advice {
	r := ruleOf(Rules(), "setting_refused")
	a := Advice{
		Code:      r.Code,
		Certain:   r.Certain,
		Cause:     r.Cause,
		NextStep:  r.NextStep,
		Action:    r.Action,
		FieldNote: r.FieldNote,
		Harmless:  []int{},
	}
	if key != "" && engine.CheckKey(key) == nil {
		a.Setting = key
		a.Cause = strings.ReplaceAll(r.CauseNamed, "{setting}", key)
		a.NextStep = strings.ReplaceAll(r.NextStepNamed, "{setting}", key)
	}
	return a
}
