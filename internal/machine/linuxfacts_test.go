package machine

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// TestReadOnLinuxFillsTheSystem reads recorded Linux systems. The rows are the
// machines of the plan: an x86-64 machine with a GPU of its own, WSL2 on an
// x86-64 machine, WSL2 on Arm64, a machine with no file, and a read error on
// each file.
func TestReadOnLinuxFillsTheSystem(t *testing.T) {
	gpu := "0, 16384, 550.10, Example GPU 16\r\n"
	wsl := exampleFiles()
	wsl.texts[FileKernelRelease] = "5.15.167.4-microsoft-standard-WSL2\n"
	delete(wsl.texts, FileProductName)
	delete(wsl.texts, FileProductVendor)

	tests := []struct {
		name   string
		files  SystemFiles
		goarch string
		output string
		check  func(t *testing.T, got Profile)
	}{
		{
			name:   "native amd64 with a discrete GPU",
			files:  exampleFiles(),
			goarch: "amd64",
			output: gpu,
			check: func(t *testing.T, got Profile) {
				if got.OS != OSLinux || got.Architecture != ArchAMD64 || got.MemoryKind != MemoryDiscrete {
					t.Errorf("OS, Architecture, MemoryKind = %q, %q, %q", got.OS, got.Architecture, got.MemoryKind)
				}
				want := &Linux{Distribution: "Example Linux", Version: "24.04", Kernel: "6.8.0", WSL2: false}
				if !reflect.DeepEqual(got.Linux, want) {
					t.Errorf("Linux = %+v, want %+v", got.Linux, want)
				}
				if got.Device == nil || *got.Device != (Device{Maker: "Example Maker", Model: "Example Tower 1"}) {
					t.Errorf("Device = %+v with the reason %+v", got.Device, got.DeviceAbsent)
				}
				wantProcessor := &Processor{
					Name:              "Example Processor 2C",
					Cores:             2,
					LogicalProcessors: 2,
					CoreClasses:       []CoreClass{{EfficiencyClass: 0, Cores: 2}},
				}
				if !reflect.DeepEqual(got.Processor, wantProcessor) {
					t.Errorf("Processor = %+v with the reason %+v", got.Processor, got.ProcessorAbsent)
				}
			},
		},
		{
			name:   "WSL2 on amd64 reads no device",
			files:  wsl,
			goarch: "amd64",
			output: gpu,
			check: func(t *testing.T, got Profile) {
				if got.Linux == nil || !got.Linux.WSL2 || got.Linux.Kernel != "5.15.167" {
					t.Errorf("Linux = %+v, want the WSL2 mark and the kernel 5.15.167", got.Linux)
				}
				if got.Device != nil || got.DeviceAbsent == nil || got.DeviceAbsent.Code != AbsentNotFound {
					t.Errorf("Device = %+v, want no device with the code %q", got.Device, AbsentNotFound)
				}
				if got.DeviceAbsent != nil && !strings.Contains(got.DeviceAbsent.Message, "WSL2") {
					t.Errorf("the reason %q does not name WSL2", got.DeviceAbsent.Message)
				}
			},
		},
		{
			name:   "WSL2 on arm64 with one GPU is unified",
			files:  wsl,
			goarch: "arm64",
			output: gpu,
			check: func(t *testing.T, got Profile) {
				if got.MemoryKind != MemoryUnified {
					t.Errorf("MemoryKind = %q, want %q", got.MemoryKind, MemoryUnified)
				}
			},
		},
		{
			name:   "no file at all",
			files:  fakeFiles{},
			goarch: "amd64",
			output: gpu,
			check: func(t *testing.T, got Profile) {
				if got.Linux == nil || *got.Linux != (Linux{}) {
					t.Errorf("Linux = %+v, want empty texts", got.Linux)
				}
				if got.Device != nil || got.DeviceAbsent == nil || got.DeviceAbsent.Code != AbsentNotFound {
					t.Errorf("Device = %+v with the reason %+v", got.Device, got.DeviceAbsent)
				}
				if got.Processor != nil || got.ProcessorAbsent == nil || got.ProcessorAbsent.Code != AbsentNotFound {
					t.Errorf("Processor = %+v with the reason %+v", got.Processor, got.ProcessorAbsent)
				}
				if got.Memory == nil {
					t.Errorf("the memory is missing: %+v", got.MemoryAbsent)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tool := &fakeTool{output: tt.output}
			got := mustRead(t, newLinuxReader(tt.files, tool, tt.goarch))
			checkProfile(t, got)
			tt.check(t, got)
		})
	}

	// A read error of any file leaves out its own fact and fails no read.
	for _, file := range []SystemFile{FileOSRelease, FileKernelRelease, FileProductName, FileProductVendor, FileCPUInfo} {
		t.Run(fmt.Sprintf("a read error of file %d", file), func(t *testing.T) {
			files := exampleFiles()
			files.errs = map[SystemFile]error{file: errors.New("example refusal")}
			got := mustRead(t, newLinuxReader(files, &fakeTool{output: gpu}, "amd64"))
			checkProfile(t, got)
			switch file {
			case FileProductName:
				if got.DeviceAbsent == nil || got.DeviceAbsent.Code != AbsentReadFailed {
					t.Errorf("DeviceAbsent = %+v, want the code %q", got.DeviceAbsent, AbsentReadFailed)
				}
			case FileCPUInfo:
				if got.ProcessorAbsent == nil || got.ProcessorAbsent.Code != AbsentReadFailed {
					t.Errorf("ProcessorAbsent = %+v, want the code %q", got.ProcessorAbsent, AbsentReadFailed)
				}
			}
		})
	}
}

func TestParseOSRelease(t *testing.T) {
	tests := []struct {
		name        string
		data        string
		wantName    string
		wantVersion string
	}{
		{"no quotes", "NAME=Example\nVERSION_ID=24.04\n", "Example", "24.04"},
		{"double quotes", `NAME="Example Linux"` + "\n" + `VERSION_ID="1.0"`, "Example Linux", "1.0"},
		{"single quotes", "NAME='Example Linux'\nVERSION_ID='2.1'\n", "Example Linux", "2.1"},
		{"escaped quote", `NAME="Example \"Q\" Linux"`, `Example "Q" Linux`, ""},
		{"escaped dollar", `NAME="Example \$ Linux"`, "Example $ Linux", ""},
		{"backslash stays and is refused", `NAME="Example \x"`, "", ""},
		{"escaped backslash is refused", `NAME="Example \\ Linux"`, "", ""},
		{"comment line", "# NAME=Wrong\nNAME=Right\n", "Right", ""},
		{"last assignment wins", "NAME=First\nNAME=Second\n", "Second", ""},
		{"no version", "NAME=Example\n", "Example", ""},
		{"version with a space is refused", `VERSION_ID="2 4"`, "", ""},
		{"Debian text passes", `NAME="Debian GNU/Linux"`, "Debian GNU/Linux", ""},
		{"a path as the name is refused", `NAME="/opt/example"`, "", ""},
		{"host name is not read", "DEFAULT_HOSTNAME=example-host\nNAME=Example\n", "Example", ""},
		{"CRLF", "NAME=Example\r\nVERSION_ID=2.1\r\n", "Example", "2.1"},
		{"text that is not UTF-8", "NAME=\xff\xfe\n", "", ""},
		{"empty", "", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			name, version := parseOSRelease([]byte(tt.data))
			if name != tt.wantName || version != tt.wantVersion {
				t.Errorf("parseOSRelease = %q, %q, want %q, %q", name, version, tt.wantName, tt.wantVersion)
			}
		})
	}
}

func TestKernelVersionKeepsNumbersOnly(t *testing.T) {
	tests := map[string]string{
		"6.8.0-45-generic":                   "6.8.0",
		"5.15.167.4-microsoft-standard-WSL2": "5.15.167",
		"6.9.1-example-name":                 "6.9.1",
		"6.9":                                "6.9",
		"":                                   "",
		"example kernel":                     "",
	}
	for release, want := range tests {
		if got := kernelVersion(release); got != want {
			t.Errorf("kernelVersion(%q) = %q, want %q", release, got, want)
		}
	}
}

func TestIsWSL2(t *testing.T) {
	tests := map[string]bool{
		"5.15.167.4-microsoft-standard-WSL2": true,
		"5.15.90.1-microsoft-standard":       true,
		"6.6.87-wsl2":                        true,
		"4.4.0-19041-Microsoft":              false,
		"6.8.0-45-generic":                   false,
		"":                                   false,
	}
	for release, want := range tests {
		if got := isWSL2(release); got != want {
			t.Errorf("isWSL2(%q) = %t, want %t", release, got, want)
		}
	}
}

func TestDeviceTextLeavesOutPlaceholders(t *testing.T) {
	var none []string
	none = append(none, placeholderTexts()...)
	none = append(none, virtualMachineTexts()...)
	none = append(none, "To be filled by O.E.M.", "VIRTUALBOX", "Unknown.", "VMware Virtual Platform", "Standard PC (Q35 + ICH9, 2009)", "KVM/QEMU", "qemu standard")
	for _, text := range none {
		if got := deviceText(text); got != "" {
			t.Errorf("deviceText(%q) = %q, want no name", text, got)
		}
	}
	for _, text := range []string{"Example Tower 1", "Example Maker Co."} {
		if got := deviceText(text); got != text {
			t.Errorf("deviceText(%q) = %q, want the name", text, got)
		}
	}
}

func TestFactTextLeavesOutWhatIsNotSafe(t *testing.T) {
	// The hardware address is built from pieces, so that this file does not
	// hold one.
	hardware := strings.Join([]string{"0a", "1b", "2c", "3d", "4e", "5f"}, ":")
	bad := map[string]string{
		"a path":             "/example/path",
		"a drive path":       "E:/example",
		"a backslash":        `example\path`,
		"an address":         "example@example.invalid",
		"a hardware address": hardware,
		"a control":          "Example\x07Name",
		"97 characters":      strings.Repeat("a", 97),
		"not UTF-8":          "Example\xff",
	}
	for why, text := range bad {
		if got := factText(text); got != "" {
			t.Errorf("factText (%s) = %q, want no text", why, got)
		}
	}
	good := map[string]string{
		"CPU @ 3.60GHz":      "CPU @ 3.60GHz",
		"Debian GNU/Linux":   "Debian GNU/Linux",
		"96 characters":      strings.Repeat("a", 96),
		"white space joined": "Example \t  Name\n",
	}
	for why, text := range good {
		want := strings.Join(strings.Fields(text), " ")
		if got := factText(text); got != want {
			t.Errorf("factText (%s) = %q, want %q", why, got, want)
		}
	}
}

func TestParseCPUInfo(t *testing.T) {
	var eightCores strings.Builder
	for i := range 16 {
		fmt.Fprintf(&eightCores, "processor\t: %d\nmodel name\t: Example Processor 8C\nphysical id\t: 0\ncore id\t: %d\n\n", i, i/2)
	}
	var twoSockets strings.Builder
	for socket := range 2 {
		for core := range 2 {
			fmt.Fprintf(&twoSockets, "processor\t: %d\nmodel name\t: Example Processor 2S\nphysical id\t: %d\ncore id\t: %d\n\n", socket*2+core, socket, core)
		}
	}
	tests := []struct {
		name    string
		data    string
		want    Processor
		wantErr bool
	}{
		{"8 cores with 16 threads", eightCores.String(), Processor{
			Name: "Example Processor 8C", Cores: 8, LogicalProcessors: 16,
			CoreClasses: []CoreClass{{EfficiencyClass: 0, Cores: 8}},
		}, false},
		{"two sockets", twoSockets.String(), Processor{
			Name: "Example Processor 2S", Cores: 4, LogicalProcessors: 4,
			CoreClasses: []CoreClass{{EfficiencyClass: 0, Cores: 4}},
		}, false},
		{"no core ids", "processor\t: 0\nmodel name\t: Example Processor\n", Processor{}, true},
		{"Arm64 text with no name and no core id", "processor\t: 0\nBogoMIPS\t: 50\nCPU implementer\t: 0x41\n\nprocessor\t: 1\nBogoMIPS\t: 50\n", Processor{}, true},
		{"a serial line is not read", "Serial\t\t: 0000example\nprocessor\t: 0\nmodel name\t: Example Processor\nphysical id\t: 0\ncore id\t: 0\n", Processor{
			Name: "Example Processor", Cores: 1, LogicalProcessors: 1,
			CoreClasses: []CoreClass{{EfficiencyClass: 0, Cores: 1}},
		}, false},
		{"empty", "", Processor{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseCPUInfo([]byte(tt.data), false)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseCPUInfo error = %v, want an error: %t", err, tt.wantErr)
			}
			if !tt.wantErr && !reflect.DeepEqual(got, tt.want) {
				t.Errorf("parseCPUInfo = %+v, want %+v", got, tt.want)
			}
			if strings.Contains(fmt.Sprintf("%+v", got), "0000example") {
				t.Errorf("the processor holds the serial line: %+v", got)
			}
		})
	}
}

// armBlocks returns count processor blocks of an Arm64 cpuinfo file, numbered
// from first, that all have the part. The lines are those that the kernel
// prints, with the features cut to two words and no serial line.
func armBlocks(first, count int, part string) string {
	var b strings.Builder
	for i := first; i < first+count; i++ {
		fmt.Fprintf(&b, "processor\t: %d\nBogoMIPS\t: 2000.00\nFeatures\t: fp asimd\nCPU implementer\t: 0x41\nCPU architecture: 8\nCPU variant\t: 0x0\nCPU part\t: %s\nCPU revision\t: 1\n\n", i, part)
	}
	return b.String()
}

func TestParseARMCores(t *testing.T) {
	mixed := armBlocks(0, 12, "0xd85") + armBlocks(12, 8, "0xd87")
	tests := []struct {
		name    string
		data    string
		want    Processor
		wantErr bool
	}{
		{"recorded file of 20 cores of one kind", armBlocks(0, 20, "0xd87"), Processor{
			Name: "20x Cortex-A725", Cores: 20, LogicalProcessors: 20,
			CoreClasses: []CoreClass{{EfficiencyClass: 0, Cores: 20}},
		}, false},
		{"upper-case hex is the same part", armBlocks(0, 20, "0xD87"), Processor{
			Name: "20x Cortex-A725", Cores: 20, LogicalProcessors: 20,
			CoreClasses: []CoreClass{{EfficiencyClass: 0, Cores: 20}},
		}, false},
		{"one kind of the faster part is class 0", armBlocks(0, 10, "0xd85"), Processor{
			Name: "10x Cortex-X925", Cores: 10, LogicalProcessors: 10,
			CoreClasses: []CoreClass{{EfficiencyClass: 0, Cores: 10}},
		}, false},
		{"many unknown parts: the name lists four and the number of the others", armBlocks(0, 1, "0xf01") + armBlocks(1, 1, "0xf02") + armBlocks(2, 1, "0xf03") + armBlocks(3, 1, "0xf04") + armBlocks(4, 1, "0xf05") + armBlocks(5, 1, "0xf06"), Processor{
			Name:  "Arm64, 6 cores (implementer 0x41, part 0xf01: 1; implementer 0x41, part 0xf02: 1; implementer 0x41, part 0xf03: 1; implementer 0x41, part 0xf04: 1; and 2 more kinds)",
			Cores: 6, LogicalProcessors: 6,
			CoreClasses: []CoreClass{{EfficiencyClass: 0, Cores: 6}},
		}, false},
		{"two kinds of ten: the faster kind is named first", armBlocks(0, 10, "0xd85") + armBlocks(10, 10, "0xd87"), Processor{
			Name: "10x Cortex-X925 + 10x Cortex-A725", Cores: 20, LogicalProcessors: 20,
			CoreClasses: []CoreClass{{EfficiencyClass: 1, Cores: 10}, {EfficiencyClass: 0, Cores: 10}},
		}, false},
		{"two kinds: the faster kind is named first", mixed, Processor{
			Name: "12x Cortex-X925 + 8x Cortex-A725", Cores: 20, LogicalProcessors: 20,
			CoreClasses: []CoreClass{{EfficiencyClass: 1, Cores: 12}, {EfficiencyClass: 0, Cores: 8}},
		}, false},
		{"a part that is not in the table gives no core name", armBlocks(0, 2, "0xfff"), Processor{
			Name: "Arm64, 2 cores (implementer 0x41, part 0xfff)", Cores: 2, LogicalProcessors: 2,
			CoreClasses: []CoreClass{{EfficiencyClass: 0, Cores: 2}},
		}, false},
		{"a known and an unknown part: no core name at all", armBlocks(0, 2, "0xd87") + armBlocks(2, 1, "0xfff"), Processor{
			Name: "Arm64, 3 cores (implementer 0x41, part 0xd87: 2; implementer 0x41, part 0xfff: 1)", Cores: 3, LogicalProcessors: 3,
			CoreClasses: []CoreClass{{EfficiencyClass: 0, Cores: 3}},
		}, false},
		{"a block with no part is absent", armBlocks(0, 2, "0xd87") + "processor\t: 2\nCPU implementer\t: 0x41\n\n", Processor{}, true},
		{"a block with no implementer is absent", "processor\t: 0\nCPU part\t: 0xd87\n", Processor{}, true},
		{"a part that is not hex is absent", armBlocks(0, 1, "0xzz"), Processor{}, true},
		{"a part without the prefix is absent", armBlocks(0, 1, "d87"), Processor{}, true},
		{"a processor number that is not a digit is not a core", "processor\t: x\nCPU implementer\t: 0x41\nCPU part\t: 0xd87\n", Processor{}, true},
		{"a serial line is not read", "Serial\t\t: 0000example\n" + armBlocks(0, 1, "0xd87"), Processor{
			Name: "1x Cortex-A725", Cores: 1, LogicalProcessors: 1,
			CoreClasses: []CoreClass{{EfficiencyClass: 0, Cores: 1}},
		}, false},
		{"a model name wins over the Arm64 parts", "processor\t: 0\nmodel name\t: Example Processor\nphysical id\t: 0\ncore id\t: 0\nCPU implementer\t: 0x41\nCPU part\t: 0xd87\n\n", Processor{
			Name: "Example Processor", Cores: 1, LogicalProcessors: 1,
			CoreClasses: []CoreClass{{EfficiencyClass: 0, Cores: 1}},
		}, false},
		{"empty", "", Processor{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseCPUInfo([]byte(tt.data), false)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseCPUInfo error = %v, want an error: %t", err, tt.wantErr)
			}
			if !tt.wantErr && !reflect.DeepEqual(got, tt.want) {
				t.Errorf("parseCPUInfo = %+v, want %+v", got, tt.want)
			}
			if strings.Contains(fmt.Sprintf("%+v", got), "0000example") {
				t.Errorf("the processor holds the serial line: %+v", got)
			}
		})
	}
}

// TestReadOnARM64NamesTheProcessor reads the recorded file of an RTX Spark
// under WSL2 through the whole path of the files, and checks the name.
func TestReadOnARM64NamesTheProcessor(t *testing.T) {
	files := exampleFiles()
	files.texts[FileCPUInfo] = armBlocks(0, 20, "0xd87")
	got := mustRead(t, newLinuxReader(files, &fakeTool{}, ArchARM64))
	checkProfile(t, got)
	if got.Processor == nil || got.Processor.Name != "20x Cortex-A725" || got.Processor.Cores != 20 {
		t.Errorf("Processor = %+v with the reason %+v, want 20 cores named Cortex-A725", got.Processor, got.ProcessorAbsent)
	}
}

// TestARMCoresUnderWSL2 checks that under WSL2 no core is named, and that the
// same file without WSL2 names its cores. A WSL2 file has one part for every
// processor, so the part does not name the hardware.
func TestARMCoresUnderWSL2(t *testing.T) {
	tests := []struct {
		name string
		data string
		wsl2 bool
		want Processor
	}{
		{"the recorded file under WSL2 names no core", armBlocks(0, 20, "0xd87"), true, Processor{
			Name: "Arm64, 20 processors", Cores: 20, LogicalProcessors: 20,
			CoreClasses: []CoreClass{{EfficiencyClass: 0, Cores: 20}},
		}},
		{"the recorded file without WSL2 names its core", armBlocks(0, 20, "0xd87"), false, Processor{
			Name: "20x Cortex-A725", Cores: 20, LogicalProcessors: 20,
			CoreClasses: []CoreClass{{EfficiencyClass: 0, Cores: 20}},
		}},
		{"two kinds under WSL2 name no core", armBlocks(0, 10, "0xd85") + armBlocks(10, 10, "0xd87"), true, Processor{
			Name: "Arm64, 20 processors", Cores: 20, LogicalProcessors: 20,
			CoreClasses: []CoreClass{{EfficiencyClass: 0, Cores: 20}},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseCPUInfo([]byte(tt.data), tt.wsl2)
			if err != nil {
				t.Fatalf("parseCPUInfo error = %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("parseCPUInfo = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestReadOnARM64UnderWSL2NamesNoCore reads the recorded file through the whole
// path of the files, with the WSL2 kernel release, and checks that no core is
// named.
func TestReadOnARM64UnderWSL2NamesNoCore(t *testing.T) {
	files := exampleFiles()
	files.texts[FileKernelRelease] = "5.15.167.4-microsoft-standard-WSL2\n"
	files.texts[FileCPUInfo] = armBlocks(0, 20, "0xd87")
	got := mustRead(t, newLinuxReader(files, &fakeTool{}, ArchARM64))
	checkProfile(t, got)
	if got.Linux == nil || !got.Linux.WSL2 {
		t.Fatalf("Linux = %+v, want the WSL2 mark", got.Linux)
	}
	if got.Processor == nil || got.Processor.Name != "Arm64, 20 processors" || got.Processor.Cores != 20 {
		t.Errorf("Processor = %+v with the reason %+v, want 20 processors and no core name", got.Processor, got.ProcessorAbsent)
	}
}
