package winsys

import "testing"

func TestThrottlingMasks(t *testing.T) {
	tests := []struct {
		name        string
		throttling  PowerThrottling
		wantControl uint32
		wantState   uint32
	}{
		{"both kinds left to Windows", PowerThrottling{}, 0x0, 0x0},
		{"execution speed off", PowerThrottling{ExecutionSpeed: ThrottleOff}, 0x1, 0x0},
		{"execution speed on", PowerThrottling{ExecutionSpeed: ThrottleOn}, 0x1, 0x1},
		{"timer resolution off", PowerThrottling{IgnoreTimerResolution: ThrottleOff}, 0x4, 0x0},
		{"timer resolution on", PowerThrottling{IgnoreTimerResolution: ThrottleOn}, 0x4, 0x4},
		{"on and off", PowerThrottling{ExecutionSpeed: ThrottleOn, IgnoreTimerResolution: ThrottleOff}, 0x5, 0x1},
		{"off and on", PowerThrottling{ExecutionSpeed: ThrottleOff, IgnoreTimerResolution: ThrottleOn}, 0x5, 0x4},
		{"both on", PowerThrottling{ExecutionSpeed: ThrottleOn, IgnoreTimerResolution: ThrottleOn}, 0x5, 0x5},
		{"both off", PowerThrottling{ExecutionSpeed: ThrottleOff, IgnoreTimerResolution: ThrottleOff}, 0x5, 0x0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			control, state, err := throttlingMasks(tt.throttling)
			if err != nil {
				t.Fatalf("throttlingMasks(%+v): %v", tt.throttling, err)
			}
			if control != tt.wantControl || state != tt.wantState {
				t.Errorf("throttlingMasks(%+v) = control %#x, state %#x; want control %#x, state %#x",
					tt.throttling, control, state, tt.wantControl, tt.wantState)
			}
			if back := throttlingFromMasks(control, state); back != tt.throttling {
				t.Errorf("throttlingFromMasks(%#x, %#x) = %+v, want %+v", control, state, back, tt.throttling)
			}
		})
	}
}

func TestThrottlingMasksRefusesAnUnknownMode(t *testing.T) {
	bad := []PowerThrottling{
		{ExecutionSpeed: ThrottleMode(3)},
		{ExecutionSpeed: ThrottleMode(-1)},
		{IgnoreTimerResolution: ThrottleMode(3)},
		{ExecutionSpeed: ThrottleOn, IgnoreTimerResolution: ThrottleMode(9)},
	}
	for _, throttling := range bad {
		if control, state, err := throttlingMasks(throttling); err == nil {
			t.Errorf("throttlingMasks(%+v) = control %#x, state %#x, and no error", throttling, control, state)
		}
	}
}

func TestThrottlingFromMasks(t *testing.T) {
	tests := []struct {
		name    string
		control uint32
		state   uint32
		want    PowerThrottling
	}{
		{
			name:    "bits that the package does not know are left out",
			control: 0xFFFFFFFA, state: 0xFFFFFFFF,
			want: PowerThrottling{},
		},
		{
			name:    "a state bit without its control bit means nothing",
			control: 0x0, state: 0x5,
			want: PowerThrottling{},
		},
		{
			name:    "known bits beside unknown bits",
			control: 0xFFFFFFFF, state: 0xFFFFFFFB,
			want: PowerThrottling{ExecutionSpeed: ThrottleOn, IgnoreTimerResolution: ThrottleOff},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := throttlingFromMasks(tt.control, tt.state); got != tt.want {
				t.Errorf("throttlingFromMasks(%#x, %#x) = %+v, want %+v", tt.control, tt.state, got, tt.want)
			}
		})
	}
}
