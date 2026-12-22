package apitypes

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestVitalsWireForm(t *testing.T) {
	at := time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)
	tests := []struct {
		name  string
		value any
		want  string
	}{
		{
			"a full sample",
			Vitals{
				At: at,
				GPU: VitalsGPU{Name: "Example GPU", UtilizationPercent: ptr(37.0), MemoryUsedBytes: ptr(int64(1 << 30)),
					MemoryTotalBytes: ptr(int64(96 << 30)), TemperatureCelsius: ptr(52.0), PowerWatts: ptr(18.4)},
				Memory: VitalsMemory{AvailableBytes: ptr(int64(12 << 30)), TotalBytes: ptr(int64(32 << 30)),
					CommitChargeBytes: ptr(int64(40 << 30)), CommitLimitBytes: ptr(int64(130 << 30))},
				CPUUsePercent: ptr(25.0),
				Disks:         []VitalsDisk{{Role: MachineFolderHome, FreeBytes: ptr(int64(100 << 30)), TotalBytes: ptr(int64(900 << 30))}},
				Power:         VitalsPower{Source: VitalsPowerAC, BatteryPercent: ptr(80)},
			},
			`{"at":"2031-03-04T05:06:07Z","gpu":{"name":"Example GPU","utilization_percent":37,` +
				`"memory_used_bytes":1073741824,"memory_total_bytes":103079215104,"temperature_celsius":52,"power_watts":18.4},` +
				`"memory":{"available_bytes":12884901888,"total_bytes":34359738368,"commit_charge_bytes":42949672960,` +
				`"commit_limit_bytes":139586437120},"cpu_use_percent":25,` +
				`"disks":[{"role":"home","free_bytes":107374182400,"total_bytes":966367641600}],` +
				`"power":{"source":"ac","battery_percent":80}}`,
		},
		{
			"a sample with nothing known",
			Vitals{At: at, Disks: []VitalsDisk{}, Power: VitalsPower{Source: VitalsPowerUnknown}},
			`{"at":"2031-03-04T05:06:07Z","gpu":{"name":"","utilization_percent":null,"memory_used_bytes":null,` +
				`"memory_total_bytes":null,"temperature_celsius":null,"power_watts":null},` +
				`"memory":{"available_bytes":null,"total_bytes":null,"commit_charge_bytes":null,"commit_limit_bytes":null},` +
				`"cpu_use_percent":null,"disks":[],"power":{"source":"unknown","battery_percent":null}}`,
		},
		{
			"a Linux sample with the commit limit not enforced",
			Vitals{At: at, Memory: VitalsMemory{AvailableBytes: ptr(int64(12 << 30)), TotalBytes: ptr(int64(32 << 30)),
				System: MemorySystemLinux},
				Disks: []VitalsDisk{}, Power: VitalsPower{Source: VitalsPowerUnknown}},
			`{"at":"2031-03-04T05:06:07Z","gpu":{"name":"","utilization_percent":null,"memory_used_bytes":null,` +
				`"memory_total_bytes":null,"temperature_celsius":null,"power_watts":null},` +
				`"memory":{"available_bytes":12884901888,"total_bytes":34359738368,"commit_charge_bytes":null,` +
				`"commit_limit_bytes":null,"system":"linux"},` +
				`"cpu_use_percent":null,"disks":[],"power":{"source":"unknown","battery_percent":null}}`,
		},
		{"no sample yet", VitalsResponse{}, `{"sample":null}`},
		{"an empty history", VitalsHistoryResponse{Samples: []Vitals{}}, `{"samples":[]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(tt.value)
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("JSON = %s\nwant   %s", got, tt.want)
			}
			back := reflect.New(reflect.TypeOf(tt.value))
			if err := json.Unmarshal(got, back.Interface()); err != nil {
				t.Fatalf("Unmarshal: %v", err)
			}
			again, err := json.Marshal(back.Elem().Interface())
			if err != nil || string(again) != tt.want {
				t.Errorf("the JSON after a round trip = %s (error %v), want %s", again, err, tt.want)
			}
		})
	}
	if TopicVitals != "vitals.sample" {
		t.Errorf("TopicVitals = %q, want vitals.sample", TopicVitals)
	}
}
