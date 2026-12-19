package winsys

import "testing"

func TestUptime(t *testing.T) {
	needHardware(t)

	up, err := Uptime()
	if err != nil {
		t.Fatalf("Uptime: %v", err)
	}
	if up <= 0 {
		t.Errorf("Uptime = %v, want more than zero", up)
	}
	t.Logf("time since the last full start: %v", up)
}
