package winsys

import "testing"

func TestPowerSetByPolicy(t *testing.T) {
	needHardware(t)

	sleepBattery, err := PowerTimeoutSetByPolicy(SleepTimeout, PowerSourceBattery)
	if err != nil {
		t.Fatalf("PowerTimeoutSetByPolicy: %v", err)
	}
	lidAC, err := PowerActionSetByPolicy(LidAction, PowerSourceAC)
	if err != nil {
		t.Fatalf("PowerActionSetByPolicy: %v", err)
	}
	t.Logf("policy sets sleep on battery: %v; policy sets lid on AC: %v", sleepBattery, lidAC)
}
