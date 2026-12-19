package machine

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

// bom is the byte order mark of UTF-8.
const bom = "\xEF\xBB\xBF"

func TestParseListing(t *testing.T) {
	gpu, npu := referenceGPU(), referenceNPU()
	tests := []struct {
		name   string
		output string
		want   listing
	}{
		{
			name:   "the output of the reference machine",
			output: referenceListing,
			want:   listing{gpus: []GPU{gpu}, others: []ListedDevice{npu}},
		},
		{
			name:   "the two lines in the other order",
			output: referenceNPULine + "\r\n" + referenceGPULine + "\r\n",
			want:   listing{gpus: []GPU{gpu}, others: []ListedDevice{npu}},
		},
		{
			name:   "one device",
			output: referenceGPULine + "\r\n",
			want:   listing{gpus: []GPU{gpu}},
		},
		{
			name:   "the line ends of Linux",
			output: referenceGPULine + "\n" + referenceNPULine + "\n",
			want:   listing{gpus: []GPU{gpu}, others: []ListedDevice{npu}},
		},
		{
			name:   "no line end after the last line",
			output: referenceGPULine + "\r\n" + referenceNPULine,
			want:   listing{gpus: []GPU{gpu}, others: []ListedDevice{npu}},
		},
		{
			name:   "a byte order mark and the line ends of Windows",
			output: bom + referenceListing,
			want:   listing{gpus: []GPU{gpu}, others: []ListedDevice{npu}},
		},
		{
			name:   "blank lines around the devices",
			output: "\r\n" + referenceGPULine + "\r\n\r\n   \r\n" + referenceNPULine + "\r\n\r\n",
			want:   listing{gpus: []GPU{gpu}, others: []ListedDevice{npu}},
		},
		{
			name:   "no line",
			output: "",
		},
		{
			name:   "only a byte order mark and blank lines",
			output: bom + "\r\n  \r\n",
		},
		{
			name:   "two GPUs",
			output: "0, 16384, 700.01, Example GPU One\n1, 24576, 700.01, Example GPU Two\n",
			want: listing{gpus: []GPU{
				{Index: 0, Name: "Example GPU One", DriverVersion: "700.01", MemoryShareBytes: 16 * gib},
				{Index: 1, Name: "Example GPU Two", DriverVersion: "700.01", MemoryShareBytes: 24 * gib},
			}},
		},
		{
			name:   "a name with commas",
			output: "0, 8192, 700.01, Example GPU, 8 GB, rev. B\n",
			want: listing{gpus: []GPU{
				{Index: 0, Name: "Example GPU, 8 GB, rev. B", DriverVersion: "700.01", MemoryShareBytes: 8 * gib},
			}},
		},
		{
			name:   "a name that ends with a comma",
			output: "0, 8192, 700.01, Example GPU,\n",
			want: listing{gpus: []GPU{
				{Index: 0, Name: "Example GPU,", DriverVersion: "700.01", MemoryShareBytes: 8 * gib},
			}},
		},
		{
			name: "the three forms of a size that is not there",
			output: "0, [N/A], 700.01, Example Device A\n" +
				"1, [Not Supported], 700.01, Example Device B\n" +
				"2, , 700.01, Example Device C\n" +
				"3,,700.01,Example Device D\n" +
				"4, [n/a], 700.01, Example Device E\n",
			want: listing{others: []ListedDevice{
				{Index: 0, Name: "Example Device A", DriverVersion: "700.01"},
				{Index: 1, Name: "Example Device B", DriverVersion: "700.01"},
				{Index: 2, Name: "Example Device C", DriverVersion: "700.01"},
				{Index: 3, Name: "Example Device D", DriverVersion: "700.01"},
				{Index: 4, Name: "Example Device E", DriverVersion: "700.01"},
			}},
		},
		{
			name:   "a size of zero is no size",
			output: "0, 0, 700.01, Example Device\n",
			want:   listing{others: []ListedDevice{{Index: 0, Name: "Example Device", DriverVersion: "700.01"}}},
		},
		{
			name:   "fields without spaces, and with many",
			output: "0,4096,700.01,Example GPU One\n   1 ,   2048 ,   700.02 ,   Example GPU Two   \n",
			want: listing{gpus: []GPU{
				{Index: 0, Name: "Example GPU One", DriverVersion: "700.01", MemoryShareBytes: 4 * gib},
				{Index: 1, Name: "Example GPU Two", DriverVersion: "700.02", MemoryShareBytes: 2 * gib},
			}},
		},
		{
			name:   "a driver version and a name that are not there",
			output: "0, 4096, [N/A], [N/A]\n1, [N/A], , \n",
			want: listing{
				gpus:   []GPU{{Index: 0, MemoryShareBytes: 4 * gib}},
				others: []ListedDevice{{Index: 1}},
			},
		},
		{
			name:   "a size with zeros in front",
			output: "0, 004096, 700.01, Example GPU\n",
			want:   listing{gpus: []GPU{{Index: 0, Name: "Example GPU", DriverVersion: "700.01", MemoryShareBytes: 4 * gib}}},
		},
		{
			name:   "the largest size that fits",
			output: "0, 8796093022207, 700.01, Example GPU\n",
			want: listing{gpus: []GPU{
				{Index: 0, Name: "Example GPU", DriverVersion: "700.01", MemoryShareBytes: 8796093022207 * mib},
			}},
		},
		{
			name:   "a name with letters of another script",
			output: "0, 4096, 700.01, Beispiel-Gerät Ω\n",
			want:   listing{gpus: []GPU{{Index: 0, Name: "Beispiel-Gerät Ω", DriverVersion: "700.01", MemoryShareBytes: 4 * gib}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseListing([]byte(tt.output))
			if err != nil {
				t.Fatalf("parseListing: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("parseListing:\n got %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

// One line that the parser cannot read makes the whole output unreadable.
// Each case has a good line too: no device of it may come back.
func TestParseListingRefusesOtherOutput(t *testing.T) {
	tests := []struct {
		name   string
		output string
		// wantLine is the number of the line that the error must name.
		wantLine int
	}{
		{"a line with three fields", referenceGPULine + "\n1, [N/A], 621.12\n", 2},
		{"a line with one field", "NVIDIA-SMI has failed\n" + referenceGPULine + "\n", 1},
		{"a line with two fields", "0, 98304\n", 1},
		{"the header line that the tool adds without noheader",
			"index, memory.total [MiB], driver_version, name\n" + referenceGPULine + "\n", 1},
		{"a size with the unit that the tool adds without nounits", "0, 98304 MiB, 621.12, Example GPU\n", 1},
		{"a size that is a word", referenceGPULine + "\n1, plenty, 621.12, Example GPU\n", 2},
		{"a size that is an error of the tool", "0, [Unknown Error], 621.12, Example GPU\n", 1},
		{"a size with a sign", "0, -98304, 621.12, Example GPU\n", 1},
		{"a size with a plus sign", "0, +98304, 621.12, Example GPU\n", 1},
		{"a size with a decimal point", "0, 98304.0, 621.12, Example GPU\n", 1},
		{"a size in another base", "0, 0x18000, 621.12, Example GPU\n", 1},
		{"a size with a space inside", "0, 98 304, 621.12, Example GPU\n", 1},
		{"a size one above the largest that fits", "0, 8796093022208, 621.12, Example GPU\n", 1},
		{"a size that does not fit 64 bits", "0, 99999999999999999999999, 621.12, Example GPU\n", 1},
		{"a device number that is a word", "GPU, 98304, 621.12, Example GPU\n", 1},
		{"a device number with a sign", "-1, 98304, 621.12, Example GPU\n", 1},
		{"a device number that is not there", ", 98304, 621.12, Example GPU\n", 1},
		{"a device number that does not fit", "99999999999999999999999, 98304, 621.12, Example GPU\n", 1},
		{"the same device number twice", referenceGPULine + "\n" + referenceGPULine + "\n", 2},
		{"a control character in a name", "0, 98304, 621.12, Example\x1b[31m GPU\n", 1},
		{"a tab in a line", "0,\t98304, 621.12, Example GPU\n", 1},
		{"a zero byte in a line", "0, 98304, 621.12, Example\x00GPU\n", 1},
		{"a carriage return inside a line", "0, 98304, 621.12, Example\rGPU\n", 1},
		{"a byte order mark that is not at the start", referenceGPULine + "\n" + bom + referenceNPULine + "\n", 2},
		{"a blank line does not shift the line numbers", "\n\n0, 98304\n", 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseListing([]byte(tt.output))
			if err == nil {
				t.Fatalf("parseListing = %+v, and no error", got)
			}
			if len(got.gpus) != 0 || len(got.others) != 0 {
				t.Errorf("parseListing returned devices with an error: %+v", got)
			}
			if want := fmt.Sprintf("line %d ", tt.wantLine); !strings.HasPrefix(err.Error(), want) {
				t.Errorf("error = %q, want it to start with %q", err, want)
			}
		})
	}
}

func TestParseListingRefusesBytesThatAreNotText(t *testing.T) {
	tests := map[string][]byte{
		"UTF-16 with a byte order mark": {0xFF, 0xFE, '0', 0, ',', 0, ' ', 0, '1', 0, '\r', 0, '\n', 0},
		"a byte that is not UTF-8":      []byte("0, 98304, 621.12, Example \xff GPU\n"),
		"a cut character at the end":    []byte("0, 98304, 621.12, Example GPU \xe2\x82"),
	}
	for name, output := range tests {
		t.Run(name, func(t *testing.T) {
			if got, err := parseListing(output); err == nil {
				t.Errorf("parseListing = %+v, and no error", got)
			}
		})
	}
}

// An error of the parser goes into a message for a person. It shows a piece
// of the output at most, however long the output is.
func TestParseListingKeepsItsErrorsShort(t *testing.T) {
	long := strings.Repeat("x", 100_000)
	outputs := map[string]string{
		"a long line with one field":  long + "\n",
		"a long first field":          long + ", 98304, 621.12, Example GPU\n",
		"a long size":                 "0, " + long + ", 621.12, Example GPU\n",
		"a long size of digits":       "0, " + strings.Repeat("9", 100_000) + ", 621.12, Example GPU\n",
		"a long number of the device": strings.Repeat("9", 100_000) + ", 98304, 621.12, Example GPU\n",
	}
	for name, output := range outputs {
		t.Run(name, func(t *testing.T) {
			_, err := parseListing([]byte(output))
			if err == nil {
				t.Fatal("no error")
			}
			if length := len(err.Error()); length > 2*maxMessageLine {
				t.Errorf("the error has %d bytes: %.80s...", length, err)
			}
		})
	}
}

// The parser must hold for any bytes. Without the -fuzz flag the test runs
// the outputs that are listed here.
func FuzzParseListing(f *testing.F) {
	f.Add([]byte(referenceListing))
	f.Add([]byte(bom + referenceListing))
	f.Add([]byte("index, memory.total [MiB], driver_version, name\n"))
	f.Add([]byte("0, , ,\n1,,,\n"))
	f.Add([]byte("0, 8796093022207, a, b\n"))
	f.Add([]byte{0xFF, 0xFE, '0', 0})
	f.Fuzz(func(t *testing.T, output []byte) {
		list, err := parseListing(output)
		if err != nil {
			if len(list.gpus) != 0 || len(list.others) != 0 {
				t.Errorf("an error and devices: %+v", list)
			}
			return
		}
		seen := map[int]bool{}
		for _, gpu := range list.gpus {
			if gpu.MemoryShareBytes <= 0 || gpu.MemoryShareBytes%mib != 0 {
				t.Errorf("a GPU with a share of %d bytes", gpu.MemoryShareBytes)
			}
			if gpu.Index < 0 || seen[gpu.Index] {
				t.Errorf("the device number %d is below zero or there twice", gpu.Index)
			}
			seen[gpu.Index] = true
		}
		for _, device := range list.others {
			if device.Index < 0 || seen[device.Index] {
				t.Errorf("the device number %d is below zero or there twice", device.Index)
			}
			seen[device.Index] = true
		}
	})
}

func TestChoose(t *testing.T) {
	gpu := func(index int, name string, gibibytes int64) GPU {
		return GPU{Index: index, Name: name, DriverVersion: "700.01", MemoryShareBytes: gibibytes * gib}
	}
	other := func(index int, name string) ListedDevice {
		return ListedDevice{Index: index, Name: name, DriverVersion: "700.01"}
	}
	tests := []struct {
		name string
		list listing
		want devices
	}{
		{
			name: "no device",
			list: listing{},
			want: devices{},
		},
		{
			name: "the reference machine",
			list: listing{gpus: []GPU{referenceGPU()}, others: []ListedDevice{referenceNPU()}},
			want: devices{gpu: ptr(referenceGPU()), npu: ptr(referenceNPU())},
		},
		{
			name: "the larger share wins, whatever its place and its number",
			list: listing{gpus: []GPU{gpu(0, "Example GPU One", 16), gpu(1, "Example GPU Two", 24)}},
			want: devices{gpu: ptr(gpu(1, "Example GPU Two", 24)), otherGPUs: []GPU{gpu(0, "Example GPU One", 16)}},
		},
		{
			name: "the larger share wins when it is listed first",
			list: listing{gpus: []GPU{gpu(3, "Example GPU Two", 24), gpu(5, "Example GPU One", 16)}},
			want: devices{gpu: ptr(gpu(3, "Example GPU Two", 24)), otherGPUs: []GPU{gpu(5, "Example GPU One", 16)}},
		},
		{
			name: "of two equal shares the lower number wins",
			list: listing{gpus: []GPU{gpu(2, "Example GPU Two", 16), gpu(1, "Example GPU One", 16)}},
			want: devices{gpu: ptr(gpu(1, "Example GPU One", 16)), otherGPUs: []GPU{gpu(2, "Example GPU Two", 16)}},
		},
		{
			name: "the other GPUs stand in the order of their numbers",
			list: listing{gpus: []GPU{gpu(4, "D", 8), gpu(2, "B", 12), gpu(3, "C", 48), gpu(1, "A", 8)}},
			want: devices{gpu: ptr(gpu(3, "C", 48)), otherGPUs: []GPU{gpu(1, "A", 8), gpu(2, "B", 12), gpu(4, "D", 8)}},
		},
		{
			name: "a device without a size is the NPU only when its name says so",
			list: listing{others: []ListedDevice{other(0, "Example Capture Device"), other(1, "Example NPU")}},
			want: devices{npu: ptr(other(1, "Example NPU")), others: []ListedDevice{other(0, "Example Capture Device")}},
		},
		{
			name: "of two NPUs the lower number is the NPU",
			list: listing{others: []ListedDevice{other(7, "Example NPU B"), other(4, "Example NPU A")}},
			want: devices{npu: ptr(other(4, "Example NPU A")), others: []ListedDevice{other(7, "Example NPU B")}},
		},
		{
			name: "a device with a size is a GPU, also when its name says NPU",
			list: listing{gpus: []GPU{gpu(0, "Example NPU with memory", 4)}},
			want: devices{gpu: ptr(gpu(0, "Example NPU with memory", 4))},
		},
		{
			name: "devices without a size and no NPU",
			list: listing{others: []ListedDevice{other(1, "Example Device B"), other(0, "Example Device A")}},
			want: devices{others: []ListedDevice{other(0, "Example Device A"), other(1, "Example Device B")}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := choose(tt.list)
			if got.otherGPUs == nil || got.others == nil {
				t.Errorf("choose returned a nil list: %+v", got)
			}
			// The lists of want are nil where they are empty.
			if len(got.otherGPUs) == 0 {
				got.otherGPUs = nil
			}
			if len(got.others) == 0 {
				got.others = nil
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("choose:\n got %s\nwant %s", describe(got), describe(tt.want))
			}
		})
	}
}

// choose must not change the listing that it reads.
func TestChooseLeavesTheListingAlone(t *testing.T) {
	list := listing{
		gpus:   []GPU{{Index: 5, MemoryShareBytes: gib}, {Index: 1, MemoryShareBytes: 2 * gib}},
		others: []ListedDevice{{Index: 9, Name: "Example NPU"}, {Index: 2}},
	}
	choose(list)
	if list.gpus[0].Index != 5 || list.gpus[1].Index != 1 || list.others[0].Index != 9 || list.others[1].Index != 2 {
		t.Errorf("choose changed the order of the listing: %+v", list)
	}
}

func TestNamesNPU(t *testing.T) {
	tests := map[string]bool{
		"NVIDIA NPU":             true,
		"Example NPU":            true,
		"npu":                    true,
		"Example Npu (rev. 2)":   true,
		"Example-NPU-2":          true,
		"Example (NPU)":          true,
		"":                       false,
		"Example GPU":            false,
		"Example INPUT device":   false,
		"Example NPUX":           false,
		"Example NPU2":           false,
		"Example Neural Engine":  false,
		"N P U":                  false,
		"Example device, no NPU": true,
	}
	for name, want := range tests {
		if got := namesNPU(name); got != want {
			t.Errorf("namesNPU(%q) = %t, want %t", name, got, want)
		}
	}
}

// Each failure of the tool gives its own reason, with its own code.
func TestToolAbsent(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		timedOut bool
		wantCode AbsentCode
		wantText string
	}{
		{"the tool is missing", ErrToolMissing, false, AbsentToolMissing, "did not find"},
		{"the tool is missing, with a wrapped error", fmt.Errorf("query: %w", ErrToolMissing), false, AbsentToolMissing, "did not find"},
		{"the tool failed with a message", &ToolExitError{Code: 9, Line: "Example failure of the tool"}, false,
			AbsentToolFailed, `exit code 9. Its first line was: "Example failure of the tool"`},
		{"the tool failed without a message", &ToolExitError{Code: 255}, false, AbsentToolFailed, "exit code 255 and wrote nothing"},
		{"the tool wrote too much", ErrToolOutput, false, AbsentBadOutput, "far more than a list of devices"},
		{"the tool did not start", systemError("example: the program is not a program."), false,
			AbsentToolFailed, "could not run the NVIDIA tool: example: the program is not a program."},
		{"the tool did not end in time", fmt.Errorf("run: %w", context.DeadlineExceeded), true, AbsentTimedOut, "within 5 seconds"},
		{"the time limit passed and the tool reports its exit", &ToolExitError{Code: 1}, true, AbsentTimedOut, "within 5 seconds"},
		{"a deadline of the tool itself is not the time limit", context.DeadlineExceeded, false, AbsentToolFailed, "could not run"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := toolAbsent(tt.err, tt.timedOut, ToolTimeout)
			if got.Code != tt.wantCode {
				t.Errorf("Code = %q, want %q", got.Code, tt.wantCode)
			}
			if !strings.Contains(got.Message, tt.wantText) {
				t.Errorf("Message = %q, want it to hold %q", got.Message, tt.wantText)
			}
			checkMessage(t, got.Message)
		})
	}
}

func TestSeconds(t *testing.T) {
	tests := map[time.Duration]string{
		ToolTimeout:             "5 seconds",
		DiskTimeout:             "2 seconds",
		time.Second:             "1 second",
		1500 * time.Millisecond: "1.5 seconds",
		50 * time.Millisecond:   "0.05 seconds",
	}
	for limit, want := range tests {
		if got := seconds(limit); got != want {
			t.Errorf("seconds(%v) = %q, want %q", limit, got, want)
		}
	}
}

// ptr returns a pointer to a copy of a value.
func ptr[T any](value T) *T {
	return &value
}

// describe writes the devices of a choice with the values behind its
// pointers.
func describe(chosen devices) string {
	text := "gpu: none"
	if chosen.gpu != nil {
		text = fmt.Sprintf("gpu: %+v", *chosen.gpu)
	}
	text += fmt.Sprintf(", other GPUs: %+v", chosen.otherGPUs)
	if chosen.npu != nil {
		text += fmt.Sprintf(", npu: %+v", *chosen.npu)
	} else {
		text += ", npu: none"
	}
	return text + fmt.Sprintf(", others: %+v", chosen.others)
}

// checkMessage checks a message for people: whole sentences on one line,
// with a period at the end, and without an exclamation mark.
func checkMessage(t *testing.T, message string) {
	t.Helper()
	switch {
	case message == "":
		t.Error("the message is empty")
	case strings.TrimSpace(message) != message:
		t.Errorf("the message has a space at an end: %q", message)
	case strings.ContainsAny(message, "\r\n\t!"):
		t.Errorf("the message has a line break, a tab or an exclamation mark: %q", message)
	case !strings.HasSuffix(message, ".") && !strings.HasSuffix(message, `"`):
		t.Errorf("the message does not end with a period or a quoted text: %q", message)
	case strings.Contains(message, ".."):
		t.Errorf("the message has two periods in a row: %q", message)
	}
}
