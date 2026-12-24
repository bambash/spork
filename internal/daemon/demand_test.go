package daemon

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/fleet"
	"github.com/bambash/spork/internal/gateway"
)

func TestLoadFailureOfKeepsTheFieldsOfTheFleet(t *testing.T) {
	at := time.Date(2031, time.March, 4, 5, 6, 7, 0, time.UTC)
	cause := &fleet.LoadError{
		Model: "demo-tern-3b", Class: "refused_setting", Code: "engine_exited",
		Reason: "The engine refused the model or its launch settings, so the same load fails again.", FailedAt: at, Marked: true,
	}
	var failed *gateway.LoadFailure
	if !errors.As(loadFailureOf(fmt.Errorf("swap the models: %w", cause)), &failed) {
		t.Fatal("loadFailureOf gives no LoadFailure for a LoadError of the fleet")
	}
	want := gateway.LoadFailure{Class: cause.Class, Code: cause.Code, Reason: cause.Reason, At: at, Marked: true}
	if *failed != want {
		t.Errorf("LoadFailure = %+v, want %+v", *failed, want)
	}
	other := errors.New("another failure")
	if got := loadFailureOf(other); !errors.Is(got, other) {
		t.Errorf("loadFailureOf(another error) = %v, want it unchanged", got)
	}
	if got := loadFailureOf(nil); got != nil {
		t.Errorf("loadFailureOf(nil) = %v, want nil", got)
	}
}

// TestLoadFailureOfNamesARefusalForAPin: a refusal for a pin is a failure of
// the class model_pinned, and the model ID of the fleet error stays out of it.
func TestLoadFailureOfNamesARefusalForAPin(t *testing.T) {
	pinned := &fleet.Error{
		Code:    apitypes.CodeModelPinned,
		Message: "The loaded model is pinned.",
		Detail:  map[string]any{"instance": "i-abcd2345", "model": "demo-tern-3b"},
	}
	var failed *gateway.LoadFailure
	if !errors.As(loadFailureOf(fmt.Errorf("prepare the load: %w", pinned)), &failed) {
		t.Fatal("loadFailureOf gives no LoadFailure for a refusal for a pin")
	}
	want := gateway.LoadFailure{Class: apitypes.CodeModelPinned, Code: apitypes.CodeModelPinned, Marked: true}
	if *failed != want {
		t.Errorf("LoadFailure = %+v, want %+v", *failed, want)
	}
	busy := &fleet.Error{Code: apitypes.CodeBusy, Message: "Another load has the place."}
	if got := loadFailureOf(busy); !errors.Is(got, busy) {
		t.Errorf("loadFailureOf(a busy error) = %v, want it unchanged", got)
	}
}

// TestLoadFailureOfKeepsTheTimeOfTheNextTry: a marked load that ran out of
// memory keeps the time until the fleet tries it again. Without that time the
// gateway states no Retry-After.
func TestLoadFailureOfKeepsTheTimeOfTheNextTry(t *testing.T) {
	at := time.Date(2031, time.March, 4, 5, 6, 7, 0, time.UTC)
	cause := &fleet.LoadError{
		Model: "demo-tern-3b", Class: "out_of_memory", Code: "engine_exited",
		Reason: "The engine ran out of memory while it loaded the model.", FailedAt: at, Marked: true,
		RetryAfter: 4 * time.Minute,
	}
	var failed *gateway.LoadFailure
	if !errors.As(loadFailureOf(fmt.Errorf("prepare the load: %w", cause)), &failed) {
		t.Fatal("loadFailureOf gives no LoadFailure for a marked load that ran out of memory")
	}
	want := gateway.LoadFailure{Class: "out_of_memory", Code: "engine_exited", Reason: cause.Reason, At: at,
		Marked: true, RetryAfter: 4 * time.Minute}
	if *failed != want {
		t.Errorf("LoadFailure = %+v, want %+v", *failed, want)
	}
}

// TestLoadFailureOfNamesAnUnconfirmedStop: a refusal of a load while the end of
// an earlier engine is not confirmed keeps its class and its code, and it is
// marked, so the gateway gives no Retry-After and no time.
func TestLoadFailureOfNamesAnUnconfirmedStop(t *testing.T) {
	cause := &fleet.LoadError{
		Model: "demo-tern-3b", Class: "stop_unconfirmed", Code: apitypes.FailureStopFailed,
		Reason: "Spork could not confirm that the engine of an earlier model has ended.", Marked: true,
	}
	var failed *gateway.LoadFailure
	if !errors.As(loadFailureOf(fmt.Errorf("swap the models: %w", cause)), &failed) {
		t.Fatal("loadFailureOf gives no LoadFailure for an unconfirmed stop")
	}
	want := gateway.LoadFailure{Class: "stop_unconfirmed", Code: apitypes.FailureStopFailed, Reason: cause.Reason, Marked: true}
	if *failed != want {
		t.Errorf("LoadFailure = %+v, want %+v", *failed, want)
	}
}
