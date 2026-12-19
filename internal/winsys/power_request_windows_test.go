package winsys

import "testing"

// The test holds a system-required request and a display-required request
// for a moment each. Both end with the test: the cleanup clears and closes
// the request also when a step fails.
//
// The test does not read the list of power requests, because
// "powercfg /requests" needs administrator rights. It checks that every call
// succeeds.
func TestPowerRequestSetClearClose(t *testing.T) {
	needHardware(t)

	request, err := CreatePowerRequest("Spork test: a power request that lasts a moment")
	if err != nil {
		t.Fatalf("CreatePowerRequest: %v", err)
	}
	t.Cleanup(func() {
		// Close ends every type that is still set. The clears before it
		// are a second guard. Their errors do not matter: after a test
		// that passed, both types are clear already and the request is
		// closed.
		_ = request.Clear(PowerRequestDisplayRequired)
		_ = request.Clear(PowerRequestSystemRequired)
		if err := request.Close(); err != nil {
			t.Errorf("Close in the cleanup: %v", err)
		}
	})

	if err := request.Set(PowerRequestSystemRequired); err != nil {
		t.Fatalf("Set system required: %v", err)
	}
	if err := request.Clear(PowerRequestSystemRequired); err != nil {
		t.Fatalf("Clear system required: %v", err)
	}

	// The display request is cleared in the next statement, so that the
	// display policy of the machine is held for a moment only.
	if err := request.Set(PowerRequestDisplayRequired); err != nil {
		t.Fatalf("Set display required: %v", err)
	}
	if err := request.Clear(PowerRequestDisplayRequired); err != nil {
		t.Fatalf("Clear display required: %v", err)
	}

	// Windows counts the calls: two sets need two clears. Windows does not
	// document what one clear too many does, so the test only logs it.
	for range 2 {
		if err := request.Set(PowerRequestSystemRequired); err != nil {
			t.Fatalf("Set system required: %v", err)
		}
	}
	for range 2 {
		if err := request.Clear(PowerRequestSystemRequired); err != nil {
			t.Fatalf("Clear system required: %v", err)
		}
	}
	t.Logf("one clear more than sets: error = %v", request.Clear(PowerRequestSystemRequired))

	if err := request.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := request.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
	if err := request.Set(PowerRequestSystemRequired); err == nil {
		t.Error("Set on a closed request reported no error")
	}
}
