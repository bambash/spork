package machine

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// This file holds the policy of the Linux facts. It has no build tag, so its
// tests run on every system. The only Linux code is the opening of a file,
// in sysfiles_linux.go.
//
// The facts go into reports that people publish. So each fact is a closed
// reading of one file and one key, and it leaves out what a person could
// have written into it: a name, a path, an address or a serial number.

// errNoProcessor is the reason why the processor of a Linux file has no name
// or no core count. It is for the code; a person reads noProcessorMessage.
var errNoProcessor = errors.New("linux gives no name or no core count for this processor")

// noProcessorMessage is the sentence that the profile shows for errNoProcessor.
// It names no other system.
const noProcessorMessage = "Linux gives no name or no core count for this processor."

// The words of the rules. Each one is a whole text, or the start of one.
var (
	// versionText matches a version of the distribution, such as "24.04".
	versionText = regexp.MustCompile(`^[0-9A-Za-z._-]{1,32}$`)
	// kernelNumbers matches the numbers at the start of a kernel release.
	kernelNumbers = regexp.MustCompile(`^[0-9]+\.[0-9]+(\.[0-9]+)?`)
	// drivePath matches a path that starts with a drive letter, as Windows writes it.
	drivePath = regexp.MustCompile(`[A-Za-z]:/`)
	// unixPath matches a path: a slash that starts a word or follows a
	// character that is not a letter or a digit. "GNU/Linux" passes.
	unixPath = regexp.MustCompile(`(^|[^\p{L}\p{N}])~?/\S`)
	// address matches an address, such as a mail address. "CPU @ 3.60GHz" passes.
	address = regexp.MustCompile(`\S@\S`)
	// hardwareAddress matches a hardware address of six pairs of digits or letters.
	hardwareAddress = regexp.MustCompile(`(?i)\b[0-9a-f]{2}([:-][0-9a-f]{2}){5}\b`)
)

// linux reads the Linux part of the profile: the distribution, its version,
// the kernel and the WSL2 mark. No read of a file fails it: a missing or
// unreadable file leaves out its own fact, and the others stay.
//
// The WSL2 mark comes from the kernel release. WSL1 has a release that ends
// with "-Microsoft" and holds neither word, so it reads false. A WSL2 system
// whose kernel a person renamed also reads false. Both are stated in
// D1450-2.
func (r *Reader) linux() *Linux {
	out := &Linux{}
	if data, err := r.deps.Files.ReadFile(FileOSRelease); err == nil {
		out.Distribution, out.Version = parseOSRelease(data)
	}
	if data, err := r.deps.Files.ReadFile(FileKernelRelease); err == nil {
		release := strings.TrimSpace(string(data))
		out.Kernel = kernelVersion(release)
		out.WSL2 = isWSL2(release)
	}
	return out
}

// linuxDevice reads the maker and the model of the device. wsl2 is the WSL2
// mark of the Linux part. Under WSL2 the DMI files hold the name of the
// virtual machine, so the profile reads none of them.
func (r *Reader) linuxDevice(wsl2 bool) (*Device, *Absent) {
	if wsl2 {
		return nil, &Absent{
			Code:    AbsentNotFound,
			Message: "WSL2 does not show Linux the maker and the model of the device.",
		}
	}
	const what = "the maker and the model of the device"
	product, err := r.deps.Files.ReadFile(FileProductName)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, &Absent{
			Code:    AbsentReadFailed,
			Message: fmt.Sprintf("Spork could not read %s: %s.", what, cause(err)),
		}
	}
	model := deviceText(string(product))
	if model == "" {
		return nil, &Absent{
			Code:    AbsentNotFound,
			Message: "The firmware gives Linux no product name for this device.",
		}
	}
	// A maker that cannot be read is empty, and that is no error.
	maker := ""
	if data, err := r.deps.Files.ReadFile(FileProductVendor); err == nil {
		maker = deviceText(string(data))
	}
	return &Device{Maker: maker, Model: model}, nil
}

// linuxProcessor reads the name of the processor and the counts of its
// cores, from the file of the logical processors. wsl2 is the WSL2 mark of
// the Linux part.
func (r *Reader) linuxProcessor(wsl2 bool) (*Processor, *Absent) {
	data, err := r.deps.Files.ReadFile(FileCPUInfo)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, &Absent{Code: AbsentNotFound, Message: noProcessorMessage}
		}
		return nil, &Absent{
			Code:    AbsentReadFailed,
			Message: fmt.Sprintf("Spork could not read the processor: %s.", cause(err)),
		}
	}
	processor, err := parseCPUInfo(data, wsl2)
	if err != nil {
		return nil, &Absent{Code: AbsentNotFound, Message: noProcessorMessage}
	}
	return &processor, nil
}

// parseOSRelease reads the NAME and the VERSION_ID of an os-release file. Each
// line holds one assignment. A line that starts with "#" is a comment. The
// last assignment of a key wins. The file is not run and not expanded.
func parseOSRelease(data []byte) (name, version string) {
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, raw, found := strings.Cut(line, "=")
		if !found {
			continue
		}
		switch strings.TrimSpace(key) {
		case "NAME":
			name = factText(unquoteOSRelease(raw))
		case "VERSION_ID":
			value := unquoteOSRelease(raw)
			version = ""
			if versionText.MatchString(value) {
				version = value
			}
		}
	}
	return name, version
}

// unquoteOSRelease returns the value of an assignment without its quotes. A
// double-quoted value undoes the escapes that a shell undoes inside double
// quotes: \" \\ \$ and \`. A single-quoted value holds no escape.
func unquoteOSRelease(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) < 2 {
		return raw
	}
	first, last := raw[0], raw[len(raw)-1]
	switch {
	case first == '\'' && last == '\'':
		return raw[1 : len(raw)-1]
	case first == '"' && last == '"':
		return undoDoubleQuotes(raw[1 : len(raw)-1])
	}
	return raw
}

// undoDoubleQuotes undoes the escapes of a double-quoted value. A backslash
// before any other character stays a backslash.
func undoDoubleQuotes(text string) string {
	var b strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] == '\\' && i+1 < len(text) && strings.IndexByte(`"\$`+"`", text[i+1]) >= 0 {
			i++
		}
		b.WriteByte(text[i])
	}
	return b.String()
}

// kernelVersion returns the numbers at the start of a kernel release, such as
// "6.8.0" for "6.8.0-45-generic". The rest of the release is left out: a
// person who builds a kernel can put a name there.
func kernelVersion(release string) string {
	return kernelNumbers.FindString(strings.TrimSpace(release))
}

// isWSL2 reports whether a kernel release is the kernel of WSL2. It looks at
// the word "microsoft-standard" and at "wsl2", without regard to case.
func isWSL2(release string) bool {
	lower := strings.ToLower(release)
	return strings.Contains(lower, "microsoft-standard") || strings.Contains(lower, "wsl2")
}

// parseCPUInfo reads the processor list of a Linux cpuinfo file. The logical
// processors are the blocks that start with "processor" and hold digits. The
// cores are the number of different pairs of "physical id" and "core id".
// The name is the first "model name" that factText keeps.
//
// A file with no "model name" is an Arm64 file, and parseARMCores reads it.
// A file with both keeps the x86-64 reading: its "model name" wins. wsl2 is
// the WSL2 mark of the Linux part; it matters only for an Arm64 file.
//
// A file with a model name is x86-64, and Linux gives it no efficiency class,
// so every core is in one class. The reader never reads the key "Serial" that
// some Arm boards have.
func parseCPUInfo(data []byte, wsl2 bool) (Processor, error) {
	var (
		name    string
		sawName bool
		logical int
		// physical and core hold the ids of the block that is read now.
		physical, core string
		// pairs holds each pair of ids that is a core.
		pairs = map[[2]string]bool{}
	)
	// flush adds the core of the block that ends.
	flush := func() {
		if core != "" {
			pairs[[2]string{physical, core}] = true
		}
		physical, core = "", ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		key, value, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		switch key {
		case "processor":
			flush()
			if isDigits(value) {
				logical++
			}
		case "model name":
			sawName = true
			if name == "" {
				name = factText(value)
			}
		case "physical id":
			physical = value
		case "core id":
			core = value
		}
	}
	flush()
	if !sawName {
		return parseARMCores(data, wsl2)
	}

	cores := len(pairs)
	if name == "" || cores < 1 || logical < cores {
		return Processor{}, errNoProcessor
	}
	return Processor{
		Name:              name,
		Cores:             cores,
		LogicalProcessors: logical,
		CoreClasses:       []CoreClass{{EfficiencyClass: 0, Cores: cores}},
	}, nil
}

// armCore is an Arm core that Spork names. fast orders the kinds of cores of
// one machine: the higher number is the faster kind.
type armCore struct {
	name string
	fast int
}

// armCores names the Arm cores that Spork knows, by the implementer and the
// part of the processor. The names are those of the Linux kernel's
// arch/arm64/include/asm/cputype.h: 0x41 is Arm (ARM_CPU_IMP_ARM), 0xd85 is
// Cortex-X925 (ARM_CPU_PART_CORTEX_X925) and 0xd87 is Cortex-A725
// (ARM_CPU_PART_CORTEX_A725). A pair that is not here gets no core name.
var armCores = map[[2]string]armCore{
	{"0x41", "0xd85"}: {name: "Cortex-X925", fast: 1},
	{"0x41", "0xd87"}: {name: "Cortex-A725", fast: 0},
}

// parseARMCores reads the processors of an Arm64 cpuinfo file. The file names
// no processor, so the name comes from the pair of "CPU implementer" and "CPU
// part" in armCores. Each block that starts with "processor" and holds digits
// is one core with one thread, because the file gives no thread count. A
// block with no pair, or with a value that is not hex, gives errNoProcessor.
// wsl2 is the WSL2 mark: see armProcessor.
func parseARMCores(data []byte, wsl2 bool) (Processor, error) {
	var (
		counts  = map[[2]string]int{}
		total   int
		bad     bool
		inBlock bool
		// implementer and part hold the values of the block that is read now.
		implementer, part string
	)
	// flush adds the core of the block that ends.
	flush := func() {
		if !inBlock {
			return
		}
		inBlock = false
		key, ok := armKey(implementer, part)
		if !ok {
			bad = true
			return
		}
		counts[key]++
		total++
	}
	for _, line := range strings.Split(string(data), "\n") {
		key, value, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		switch key {
		case "processor":
			flush()
			implementer, part = "", ""
			inBlock = isDigits(value)
		case "CPU implementer":
			implementer = value
		case "CPU part":
			part = value
		}
	}
	flush()
	if bad || total < 1 {
		return Processor{}, errNoProcessor
	}
	return armProcessor(counts, total, wsl2), nil
}

// armKey returns the pair of an implementer and a part, in the form of the
// keys of armCores. It returns false when either value is not hex.
func armKey(implementer, part string) ([2]string, bool) {
	a, okA := hexValue(implementer)
	b, okB := hexValue(part)
	return [2]string{a, b}, okA && okB
}

// hexValue returns a value of the form "0x" and hex digits in lower case. Any
// other text, and a sign, give false.
func hexValue(text string) (string, bool) {
	digits, found := strings.CutPrefix(strings.ToLower(text), "0x")
	if !found {
		return "", false
	}
	n, err := strconv.ParseUint(digits, 16, 64)
	if err != nil {
		return "", false
	}
	return "0x" + strconv.FormatUint(n, 16), true
}

// armProcessor builds the processor of the counted pairs. When every pair is in
// armCores, the name lists the kinds of the faster kind first, such as
// "10x Cortex-X925 + 10x Cortex-A725", and the classes come in the same order.
// Otherwise the name says the count and the pairs, and no core name. A machine
// of one kind has the class 0 only.
//
// Under WSL2 the name says the count of processors and no core name. On one
// RTX Spark, Linux under WSL2 reported one part for all twenty processors,
// while Windows reported two kinds of ten. So under WSL2 the part does not
// name the hardware. The counts are those of the virtual machine. The rule
// depends on the WSL2 mark of the kernel release: when that release cannot be
// read, or a custom WSL2 kernel has no mark, the core name is shown.
func armProcessor(counts map[[2]string]int, total int, wsl2 bool) Processor {
	if wsl2 {
		return Processor{
			Name:              fmt.Sprintf("Arm64, %d processors", total),
			Cores:             total,
			LogicalProcessors: total,
			CoreClasses:       []CoreClass{{EfficiencyClass: 0, Cores: total}},
		}
	}
	keys := make([][2]string, 0, len(counts))
	known := true
	for key := range counts {
		keys = append(keys, key)
		if _, ok := armCores[key]; !ok {
			known = false
		}
	}
	slices.SortFunc(keys, func(a, b [2]string) int {
		return cmp.Or(cmp.Compare(armCores[a].fast, armCores[b].fast), strings.Compare(a[0]+a[1], b[0]+b[1]))
	})
	if !known {
		return Processor{
			Name:              unknownArmName(keys, counts, total),
			Cores:             total,
			LogicalProcessors: total,
			CoreClasses:       []CoreClass{{EfficiencyClass: 0, Cores: total}},
		}
	}
	// The keys are sorted from the slowest kind to the fastest. The name and the
	// classes list the fastest kind first.
	var (
		names   []string
		classes []CoreClass
	)
	for i := len(keys) - 1; i >= 0; i-- {
		key := keys[i]
		class := armCores[key].fast
		if len(keys) == 1 {
			class = 0
		}
		classes = append(classes, CoreClass{EfficiencyClass: class, Cores: counts[key]})
		names = append(names, fmt.Sprintf("%dx %s", counts[key], armCores[key].name))
	}
	return Processor{
		Name:              strings.Join(names, " + "),
		Cores:             total,
		LogicalProcessors: total,
		CoreClasses:       classes,
	}
}

// maxNamedPairs is the number of pairs that an unknown name lists. A file can
// hold more kinds of processor, and the text stays short without them.
const maxNamedPairs = 4

// unknownArmName says the count and the pairs of a processor that Spork does
// not name. It is the text for a pair that is not in armCores. It lists at
// most maxNamedPairs pairs, and then the number of the others.
func unknownArmName(keys [][2]string, counts map[[2]string]int, total int) string {
	shown := keys
	if len(shown) > maxNamedPairs {
		shown = shown[:maxNamedPairs]
	}
	entries := make([]string, 0, len(shown)+1)
	for _, key := range shown {
		entry := fmt.Sprintf("implementer %s, part %s", key[0], key[1])
		if len(keys) > 1 {
			entry += fmt.Sprintf(": %d", counts[key])
		}
		entries = append(entries, entry)
	}
	if extra := len(keys) - len(shown); extra > 0 {
		entries = append(entries, fmt.Sprintf("and %d more kinds", extra))
	}
	return fmt.Sprintf("Arm64, %d cores (%s)", total, strings.Join(entries, "; "))
}

// factText returns a text of the system if it is safe to show in a report. It
// joins the white space of the text to single spaces. It returns "" for a text
// that is not valid UTF-8, a text of more than 96 characters, a character
// that a line of the tool refuses, or a text that holds a path, an address or
// a hardware address.
func factText(raw string) string {
	if !utf8.ValidString(raw) {
		return ""
	}
	text := strings.Join(strings.Fields(raw), " ")
	if text == "" || utf8.RuneCountInString(text) > 96 {
		return ""
	}
	if strings.ContainsRune(text, '\\') || strings.IndexFunc(text, notText) >= 0 {
		return ""
	}
	if drivePath.MatchString(text) || unixPath.MatchString(text) || address.MatchString(text) || hardwareAddress.MatchString(text) {
		return ""
	}
	return text
}

// deviceText returns a name of the device that a file gives, or "" for a
// text that names no device: a placeholder that firmware writes when it has no
// name, or the name of a virtual machine. The case of the text and a period at
// its end do not count.
func deviceText(raw string) string {
	text := factText(raw)
	if text == "" {
		return ""
	}
	key := strings.TrimSuffix(strings.ToLower(text), ".")
	for _, placeholder := range placeholderTexts() {
		if key == placeholder {
			return ""
		}
	}
	for _, whole := range virtualMachineTexts() {
		if key == whole {
			return ""
		}
	}
	for _, start := range virtualMachineStarts() {
		if strings.HasPrefix(key, start) {
			return ""
		}
	}
	return text
}

// placeholderTexts returns the whole texts that firmware writes for a name
// that it does not have. Each text is in lower case, without a period.
func placeholderTexts() []string {
	return []string{
		"to be filled by o.e.m", "to be filled by oem", "o.e.m", "oem",
		"system product name", "system name", "system manufacturer", "system version",
		"product name", "default string", "default", "not specified", "not applicable",
		"not available", "not defined", "undefined", "unknown", "none", "n/a", "na",
		"empty", "invalid", "type1productconfigid", "all series", "0", "1", "123456789", "x.x",
	}
}

// virtualMachineTexts returns the whole texts that a virtual machine writes
// for its name. Each text is in lower case, without a period.
func virtualMachineTexts() []string {
	return []string{
		"virtual machine", "virtualbox", "kvm", "bochs", "hvm domu", "bhyve",
		"google compute engine", "droplet",
	}
}

// virtualMachineStarts returns the starts of the texts that a virtual machine
// writes for its name, followed by more words. Each start is in lower case.
func virtualMachineStarts() []string {
	return []string{"vmware", "standard pc", "qemu", "openstack", "parallels", "alibaba cloud", "kvm/"}
}
