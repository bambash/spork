package winsys

import "testing"

func TestEffectivePowerMode(t *testing.T) {
	needHardware(t)

	mode, err := EffectivePowerMode()
	if err != nil {
		t.Fatalf("EffectivePowerMode: %v", err)
	}
	t.Logf("effective power mode: %s", mode)
}
