package daemon

import (
	"errors"
	"fmt"
	"testing"
	"time"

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
