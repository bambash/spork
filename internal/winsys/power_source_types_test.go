package winsys

import "testing"

func TestPowerStatusFrom(t *testing.T) {
	tests := []struct {
		name    string
		acLine  byte
		percent byte
		saver   byte
		want    PowerStatus
	}{
		{
			name: "on AC with a full battery", acLine: 1, percent: 100,
			want: PowerStatus{Source: PowerSourceAC, BatteryPercent: 100, BatteryPercentKnown: true},
		},
		{
			name: "on battery with the battery saver on", acLine: 0, percent: 37, saver: 1,
			want: PowerStatus{Source: PowerSourceBattery, BatteryPercent: 37, BatteryPercentKnown: true, BatterySaver: true},
		},
		{
			name: "an empty battery", acLine: 0, percent: 0,
			want: PowerStatus{Source: PowerSourceBattery, BatteryPercentKnown: true},
		},
		{
			name: "a machine without a battery", acLine: 1, percent: 255,
			want: PowerStatus{Source: PowerSourceAC},
		},
		{
			name: "Windows knows nothing", acLine: 255, percent: 255,
			want: PowerStatus{},
		},
		{
			name: "a charge above 100 percent is not known", acLine: 1, percent: 101,
			want: PowerStatus{Source: PowerSourceAC},
		},
		{
			name: "a source number without a meaning is not known", acLine: 2, percent: 50,
			want: PowerStatus{BatteryPercent: 50, BatteryPercentKnown: true},
		},
		{
			name: "a saver number without a meaning is off", acLine: 1, percent: 80, saver: 2,
			want: PowerStatus{Source: PowerSourceAC, BatteryPercent: 80, BatteryPercentKnown: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := powerStatusFrom(tt.acLine, tt.percent, tt.saver); got != tt.want {
				t.Errorf("powerStatusFrom(%d, %d, %d) = %+v, want %+v", tt.acLine, tt.percent, tt.saver, got, tt.want)
			}
		})
	}
}
