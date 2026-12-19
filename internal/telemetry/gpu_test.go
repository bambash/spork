package telemetry

import (
	"strconv"
	"testing"
	"time"
)

func TestTheGPUQueryIsPinned(t *testing.T) {
	if gpuQueryFields != "--query-gpu=index,memory.total,memory.used,utilization.gpu,temperature.gpu,power.draw,name" {
		t.Errorf("gpuQueryFields = %q", gpuQueryFields)
	}
	if gpuQueryFormat != "--format=csv,noheader,nounits" {
		t.Errorf("gpuQueryFormat = %q", gpuQueryFormat)
	}
	if want := "--loop=" + strconv.Itoa(int(Interval/time.Second)); gpuQueryLoop != want {
		t.Errorf("gpuQueryLoop = %q, want %q", gpuQueryLoop, want)
	}
}

func TestParseGPULine(t *testing.T) {
	tests := []struct {
		name    string
		line    string
		want    gpuLine
		wantErr bool
	}{
		{"a GPU", "0, 98304, 41210, 37, 52, 18.40, Example GPU",
			gpuLine{index: 0, name: "Example GPU", totalBytes: ptr(int64(98304) << 20), usedBytes: ptr(int64(41210) << 20),
				utilization: ptr(37.0), temperature: ptr(52.0), power: ptr(18.4)}, false},
		{"a name with a comma", "2, 8192, 0, 0, 40, 5.00, Example GPU, Laptop",
			gpuLine{index: 2, name: "Example GPU, Laptop", totalBytes: ptr(int64(8192) << 20), usedBytes: ptr(int64(0)),
				utilization: ptr(0.0), temperature: ptr(40.0), power: ptr(5.0)}, false},
		{"an NPU with empty fields", "1, , , , , , Example NPU", gpuLine{index: 1, name: "Example NPU"}, false},
		{"an NPU with N/A fields", "1, [N/A], [N/A], [N/A], [N/A], [N/A], Example NPU", gpuLine{index: 1, name: "Example NPU"}, false},
		{"power not supported", "0, 98304, 100, 3, 45, [Not Supported], Example GPU",
			gpuLine{index: 0, name: "Example GPU", totalBytes: ptr(int64(98304) << 20), usedBytes: ptr(int64(100) << 20),
				utilization: ptr(3.0), temperature: ptr(45.0)}, false},
		{"a byte order mark and a Windows line end", "\uFEFF0, 1024, 1, 1, 30, 1.5, Example GPU\r",
			gpuLine{index: 0, name: "Example GPU", totalBytes: ptr(int64(1024) << 20), usedBytes: ptr(int64(1) << 20),
				utilization: ptr(1.0), temperature: ptr(30.0), power: ptr(1.5)}, false},
		{"a header", "index, memory.total [MiB], memory.used [MiB], utilization.gpu [%], temperature.gpu, power.draw [W], name", gpuLine{}, true},
		{"too few fields", "0, 98304, 41210", gpuLine{}, true},
		{"a size that is not a number", "0, lots, 1, 1, 30, 1.5, Example GPU", gpuLine{}, true},
		{"a negative temperature", "0, 1024, 1, 1, -5, 1.5, Example GPU", gpuLine{}, true},
		{"a control character", "0, 1024, 1, 1, 30, 1.5, Example\x1b GPU", gpuLine{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseGPULine(tt.line)
			if tt.wantErr {
				if err == nil {
					t.Errorf("parseGPULine(%q) = %+v, want an error", tt.line, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseGPULine(%q): %v", tt.line, err)
			}
			if !sameLine(got, tt.want) {
				t.Errorf("parseGPULine(%q) = %s, want %s", tt.line, showLine(got), showLine(tt.want))
			}
		})
	}
}

func TestChooseGPUTakesTheLargestMemoryAndNotThePlace(t *testing.T) {
	npu := gpuLine{index: 0, name: "Example NPU"}
	small := gpuLine{index: 1, name: "Example Small GPU", totalBytes: ptr(int64(8 << 30))}
	big := gpuLine{index: 2, name: "Example GPU", totalBytes: ptr(int64(96 << 30))}
	twin := gpuLine{index: 3, name: "Example Twin GPU", totalBytes: ptr(int64(96 << 30))}

	if got, ok := chooseGPU([]gpuLine{npu, small, twin, big}); !ok || got.index != 2 {
		t.Errorf("chooseGPU = device %d (%v), want device 2", got.index, ok)
	}
	if _, ok := chooseGPU([]gpuLine{npu}); ok {
		t.Error("chooseGPU found a GPU among lines without a memory size")
	}
	if _, ok := chooseGPU(nil); ok {
		t.Error("chooseGPU found a GPU in no lines")
	}
}

// sameLine compares two lines by their values.
func sameLine(a, b gpuLine) bool {
	return a.index == b.index && a.name == b.name && sameInt(a.totalBytes, b.totalBytes) &&
		sameInt(a.usedBytes, b.usedBytes) && sameFloat(a.utilization, b.utilization) &&
		sameFloat(a.temperature, b.temperature) && sameFloat(a.power, b.power)
}

func sameInt(a, b *int64) bool     { return (a == nil) == (b == nil) && (a == nil || *a == *b) }
func sameFloat(a, b *float64) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

// showLine writes a line for a test message.
func showLine(l gpuLine) string {
	show := func(p any) string {
		switch v := p.(type) {
		case *int64:
			if v != nil {
				return strconv.FormatInt(*v, 10)
			}
		case *float64:
			if v != nil {
				return strconv.FormatFloat(*v, 'f', -1, 64)
			}
		}
		return "nil"
	}
	return "{" + strconv.Itoa(l.index) + " " + strconv.Quote(l.name) + " total=" + show(l.totalBytes) +
		" used=" + show(l.usedBytes) + " util=" + show(l.utilization) + " temp=" + show(l.temperature) +
		" power=" + show(l.power) + "}"
}
