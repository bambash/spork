package daemon

import (
	"slices"
	"testing"

	"github.com/bambash/spork/internal/gateway"
)

// recordingObserver keeps the instance of every record that it observes.
type recordingObserver struct{ seen *[]string }

func (r recordingObserver) Observe(f gateway.Finished) { *r.seen = append(*r.seen, f.InstanceID) }

func TestObserversPassEachRequestToEveryObserver(t *testing.T) {
	var first, second []string
	all := observers{recordingObserver{&first}, recordingObserver{&second}}
	all.Observe(gateway.Finished{InstanceID: "i-abcd2345"})
	all.Observe(gateway.Finished{InstanceID: "i-wxyz2345"})
	want := []string{"i-abcd2345", "i-wxyz2345"}
	if !slices.Equal(first, want) || !slices.Equal(second, want) {
		t.Errorf("the observers saw %v and %v, want %v each", first, second, want)
	}
}

func TestDemandRefCountsNothingBeforeTheGateway(t *testing.T) {
	var none *demandRef
	if n := none.InFlight("i-abcd2345"); n != 0 {
		t.Errorf("InFlight of no ref = %d, want 0", n)
	}
	if n := (&demandRef{}).InFlight("i-abcd2345"); n != 0 {
		t.Errorf("InFlight before the gateway = %d, want 0", n)
	}
}
