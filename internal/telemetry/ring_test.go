package telemetry

import (
	"testing"
	"time"
)

func sampleAt(second int) Sample {
	return Sample{At: time.Date(2031, 3, 4, 5, 6, second, 0, time.UTC)}
}

func TestRingKeepsTheNewestSamplesOldestFirst(t *testing.T) {
	r := newRing(3)
	if _, ok := r.last(); ok {
		t.Error("an empty ring has a last sample")
	}
	if all := r.all(); all == nil || len(all) != 0 {
		t.Errorf("all of an empty ring = %#v, want an empty list that is not nil", all)
	}
	for second := range 5 {
		r.add(sampleAt(second))
	}
	all := r.all()
	if len(all) != 3 {
		t.Fatalf("the ring holds %d samples, want 3", len(all))
	}
	for i, want := range []int{2, 3, 4} {
		if !all[i].At.Equal(sampleAt(want).At) {
			t.Errorf("sample %d is at %v, want %v", i, all[i].At, sampleAt(want).At)
		}
	}
	if last, ok := r.last(); !ok || !last.At.Equal(sampleAt(4).At) {
		t.Errorf("last = %v, %v, want the sample at second 4", last.At, ok)
	}
}
