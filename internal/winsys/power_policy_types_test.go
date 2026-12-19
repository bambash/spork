package winsys

import "testing"

func TestPowerPolicyPlace(t *testing.T) {
	sleepBattery, err := timeoutValue(SleepTimeout, PowerSourceBattery)
	if err != nil {
		t.Fatalf("timeoutValue(SleepTimeout, battery): %v", err)
	}
	key, name := powerPolicyPlace(sleepBattery)
	if want := `SOFTWARE\Policies\Microsoft\Power\PowerSettings\29f6c1db-86da-48c5-9fdb-f2b67b1f44da`; key != want {
		t.Errorf("key = %q, want %q", key, want)
	}
	if name != "DCSettingIndex" {
		t.Errorf("name = %q, want DCSettingIndex", name)
	}

	lidAC, err := actionValue(LidAction, PowerSourceAC)
	if err != nil {
		t.Fatalf("actionValue(LidAction, AC): %v", err)
	}
	key, name = powerPolicyPlace(lidAC)
	if want := `SOFTWARE\Policies\Microsoft\Power\PowerSettings\5ca83367-6e45-459f-a27b-476b1d01c936`; key != want {
		t.Errorf("key = %q, want %q", key, want)
	}
	if name != "ACSettingIndex" {
		t.Errorf("name = %q, want ACSettingIndex", name)
	}
}
