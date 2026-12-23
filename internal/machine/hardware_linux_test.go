package machine

import (
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// driverForm is the form of a driver version on Linux: two or three numbers.
var driverForm = regexp.MustCompile(`^[0-9]{3,4}(\.[0-9]+){1,2}$`)

// The bounds of the GPU memory. They are far from the size of any RTX GPU, so
// they catch a wrong unit and name no product.
const (
	leastGPUMemory = 2 * gib
	mostGPUMemory  = 1024 * gib
)

// withheldText stands for a text that the output must not hold.
const withheldText = "(withheld)"

// TestHardwareLinuxProfile reads the profile of the real machine: a Linux
// x86-64 system with an NVIDIA RTX GPU, with or without WSL2. It only reads.
// tools/preflight.sh runs it with SPORK_TEST_HARDWARE=1. People paste its
// output, so it logs no path and no raw text of the kernel or the firmware.
func TestHardwareLinuxProfile(t *testing.T) {
	if os.Getenv("SPORK_TEST_HARDWARE") != "1" {
		t.Skip("this test reads the real machine: tools/preflight.sh runs it with SPORK_TEST_HARDWARE=1")
	}
	private := privateWords()
	home := t.TempDir()
	reader := New(SystemDeps(func() Folders { return Folders{Home: home} }))
	start := time.Now()
	profile, err := reader.Read(t.Context())
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}

	// The GPU comes first: without one, every later line is noise.
	if profile.GPU == nil {
		t.Fatalf("Spork found no NVIDIA GPU. %s", shown(absentMessage(profile.GPUAbsent), private))
	}
	gpu := *profile.GPU
	if profile.Verdict.Kind != VerdictRTXLinux {
		t.Errorf("the verdict is %q, want %q: this machine needs an NVIDIA RTX GPU. The GPU is %s.",
			profile.Verdict.Kind, VerdictRTXLinux, shown(gpu.Name, private))
	}
	if gpu.MemoryShareBytes < leastGPUMemory || gpu.MemoryShareBytes > mostGPUMemory {
		t.Errorf("the GPU memory is %d bytes, want %d to %d", gpu.MemoryShareBytes, leastGPUMemory, mostGPUMemory)
	}
	driver := gpu.DriverVersion
	if !driverForm.MatchString(driver) {
		t.Error("the driver version is not two or three numbers")
		driver = "not read"
	}
	if profile.MemoryKind != MemoryDiscrete {
		t.Errorf("MemoryKind = %q, want %q", profile.MemoryKind, MemoryDiscrete)
	}
	t.Logf("GPU: %s, %.1f GiB, driver %s, other GPUs: %d",
		shown(gpu.Name, private), float64(gpu.MemoryShareBytes)/float64(gib), driver, len(profile.OtherGPUs))
	if path, err := newSMI().find(); err == nil {
		place := "on the PATH"
		if path == wslToolPath {
			place = "in the WSL2 folder"
		}
		t.Logf("nvidia-smi: %s", place)
	}

	checkProfile(t, profile)
	if profile.OS != OSLinux || profile.Architecture != ArchAMD64 {
		t.Errorf("the system is %s on %s, want %s on %s", profile.OS, profile.Architecture, OSLinux, ArchAMD64)
	}
	if profile.Windows != nil {
		t.Error("the profile of Linux holds a Windows part")
	}

	if profile.Linux == nil {
		t.Fatal("the profile has no Linux part")
	}
	checkKernel(t, *profile.Linux)
	if profile.Linux.Distribution == "" {
		t.Error("the distribution has no name")
	}
	t.Logf("system: %s %s, kernel %s, WSL2: %t", shown(profile.Linux.Distribution, private),
		shown(profile.Linux.Version, private), profile.Linux.Kernel, profile.Linux.WSL2)

	// The firmware can hold a text of a person, so the log only says whether
	// Spork read the device.
	if profile.Linux.WSL2 && profile.Device != nil {
		t.Error("the profile has a device under WSL2")
	}
	t.Logf("device: read: %t", profile.Device != nil)

	if processor := profile.Processor; processor == nil {
		t.Error("the profile has no processor")
	} else {
		// NumCPU counts the processors that this process can use, which can be
		// fewer than the system has.
		if processor.LogicalProcessors < runtime.NumCPU() {
			t.Errorf("the processor has %d logical processors, and this process can use %d",
				processor.LogicalProcessors, runtime.NumCPU())
		}
		t.Logf("processor: %s, %d cores, %d logical processors",
			shown(processor.Name, private), processor.Cores, processor.LogicalProcessors)
	}
	if profile.Memory == nil {
		t.Error("the profile has no memory")
	} else {
		if profile.Memory.VisibleBytes < gib {
			t.Errorf("Linux sees %d bytes of RAM, want 1 GiB at least", profile.Memory.VisibleBytes)
		}
		t.Logf("RAM: %.1f GiB", float64(profile.Memory.VisibleBytes)/float64(gib))
	}
	if len(profile.Disks) != 1 || len(profile.FoldersWithoutDisk) != 0 {
		t.Errorf("want one disk for the home folder: %d disks, %d folders without one",
			len(profile.Disks), len(profile.FoldersWithoutDisk))
	}
	for _, disk := range profile.Disks {
		t.Logf("disk of the test folder: %.1f GiB free of %.1f GiB",
			float64(disk.FreeBytes)/float64(gib), float64(disk.TotalBytes)/float64(gib))
	}
	t.Logf("verdict: %s, read in %s", profile.Verdict.Kind, elapsed.Round(time.Millisecond))
	if limit := ToolTimeout + DiskTimeout + time.Second; elapsed > limit {
		t.Errorf("Read took %s, want %s at most", elapsed, limit)
	}
}

// checkKernel compares the Linux part with /proc/version, another text of the
// kernel. No message holds that text: it can hold the name of the person who
// built the kernel.
func checkKernel(t *testing.T, got Linux) {
	t.Helper()
	data, err := os.ReadFile("/proc/version")
	if err != nil {
		t.Fatal("the test could not read the version text of the kernel")
	}
	fields := strings.Fields(string(data))
	if len(fields) < 3 || fields[0] != "Linux" || fields[1] != "version" {
		t.Fatal("the version text of the kernel has another form than the test knows")
	}
	release := fields[2]
	if got.Kernel == "" || !strings.HasPrefix(release, got.Kernel) {
		t.Errorf("the kernel is %q, and the version text of the kernel has another number", got.Kernel)
	}
	if want := isWSL2(release); got.WSL2 != want {
		t.Errorf("WSL2 = %t, and the version text of the kernel says %t", got.WSL2, want)
	}
	// Under WSL2, a program reaches the GPU through this device only. Another
	// virtual machine can have the device too, so the reverse is no rule.
	if _, err := os.Stat("/dev/dxg"); got.WSL2 && err != nil {
		t.Error("WSL2 = true, and the system has no GPU device of WSL2")
	}
}

// privateWords returns the names of this machine and of the person who runs
// the test, in lower case. An account that every fresh system has is no name
// of a person. A text of one or two characters is left out: product names hold
// it by chance.
func privateWords() []string {
	var words []string
	add := func(texts ...string) {
		for _, text := range texts {
			text = strings.ToLower(strings.TrimSpace(text))
			if len(text) >= 3 && !slices.Contains(genericAccounts, text) {
				words = append(words, text)
			}
		}
	}
	if host, err := os.Hostname(); err == nil {
		short, _, _ := strings.Cut(host, ".")
		add(host, short)
	}
	add(os.Getenv("USER"), os.Getenv("LOGNAME"))
	if home, err := os.UserHomeDir(); err == nil {
		add(filepath.Base(home))
	}
	if current, err := user.Current(); err == nil {
		add(current.Username)
		add(strings.Fields(current.Name)...)
	}
	return words
}

// shown returns a text for the log, or withheldText when the text holds a
// private word, a path or an address.
func shown(text string, private []string) string {
	lower := strings.ToLower(text)
	for _, word := range private {
		if strings.Contains(lower, word) {
			return withheldText
		}
	}
	if unixPath.MatchString(text) || drivePath.MatchString(text) || address.MatchString(text) ||
		hardwareAddress.MatchString(text) || strings.Contains(text, `\`) {
		return withheldText
	}
	return text
}

// TestShownWithholdsPrivateText checks the filter of the log lines. It reads
// nothing from the machine.
func TestShownWithholdsPrivateText(t *testing.T) {
	private := []string{"example-host", "sample"}
	tests := []struct {
		name, text, want string
	}{
		{"a product name", "NVIDIA Example RTX 1000", "NVIDIA Example RTX 1000"},
		{"a slash inside a name", "Example GNU/Linux", "Example GNU/Linux"},
		{"a clock speed", "Example CPU @ 3.60GHz", "Example CPU @ 3.60GHz"},
		{"an empty text", "", ""},
		{"the host name", "Linux on Example-Host", withheldText},
		{"the user name inside a word", "Samples Linux", withheldText},
		{"a path", "cannot open /srv/example/file", withheldText},
		{"a mail address", "built by a@example.com", withheldText},
		{"a backslash", `a\b`, withheldText},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := shown(tt.text, private); got != tt.want {
				t.Errorf("shown(%q) = %q, want %q", tt.text, got, tt.want)
			}
		})
	}
}
