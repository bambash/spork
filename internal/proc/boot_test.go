package proc

import (
	"runtime"
	"testing"
)

func TestBootIDNamesThisRunOfTheSystem(t *testing.T) {
	first, err := BootID()
	if err != nil {
		t.Fatalf("BootID: %v", err)
	}
	second, err := BootID()
	if err != nil {
		t.Fatalf("BootID again: %v", err)
	}
	if first != second {
		t.Errorf("BootID = %q, then %q: want the same text for one run of the system", first, second)
	}
	if (runtime.GOOS == "linux") == (first == "") {
		t.Errorf("BootID = %q on %s: want a text on Linux and an empty text elsewhere", first, runtime.GOOS)
	}
}
