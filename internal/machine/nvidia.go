package machine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// listing is the list of devices that the NVIDIA tool printed.
type listing struct {
	// gpus holds the devices that report a memory size, in the order of
	// the output.
	gpus []GPU
	// others holds the devices that report no memory size, in the order of
	// the output.
	others []ListedDevice
}

// listedFields is the number of fields of a line: the device number, the
// memory size, the driver version and the name.
const listedFields = 4

// parseListing reads the output of the one query of this package.
//
// Each line is one device: "0, 98304, 621.12, NAME". The memory size is a
// whole number in units of 2^20 bytes, or one of the texts of noSize for a
// device that has no memory of its own. The name is the last field and can
// hold commas.
//
// The parser is strict. The output comes from another program, and a new
// version of the tool can print something else. A line that the parser
// cannot read makes the whole output unreadable: an error says which line,
// and no device comes back. The parser never guesses, because a guess could
// put a wrong memory share into the profile. A header line is such a line:
// the query asks for no header, so a header means that the tool did not
// follow the query.
//
// The output can start with a byte order mark, and its lines can end as
// Windows or as Linux ends them. Blank lines do not count.
func parseListing(output []byte) (listing, error) {
	if !utf8.Valid(output) {
		return listing{}, errors.New("its output is not UTF-8 text")
	}
	text := strings.TrimPrefix(string(output), "\uFEFF")

	var list listing
	seen := map[int]bool{}
	number := 0
	for line := range strings.SplitSeq(text, "\n") {
		number++
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.ContainsFunc(line, notText) {
			return listing{}, fmt.Errorf("line %d of its output holds a character that is not text", number)
		}
		fields := strings.SplitN(line, ",", listedFields)
		if len(fields) < listedFields {
			return listing{}, fmt.Errorf("line %d of its output has %d of the %d fields of a device: %s",
				number, len(fields), listedFields, strconv.Quote(messageText(line)))
		}
		for i := range fields {
			fields[i] = strings.TrimSpace(fields[i])
		}

		index, err := deviceIndex(fields[0])
		if err != nil {
			return listing{}, fmt.Errorf("line %d of its output %w", number, err)
		}
		if seen[index] {
			return listing{}, fmt.Errorf("line %d of its output is the second line for the device number %d", number, index)
		}
		seen[index] = true

		share, sized, err := memorySize(fields[1])
		if err != nil {
			return listing{}, fmt.Errorf("line %d of its output %w", number, err)
		}
		driver, name := given(fields[2]), given(fields[3])
		if sized {
			list.gpus = append(list.gpus, GPU{Index: index, Name: name, DriverVersion: driver, MemoryShareBytes: share})
		} else {
			list.others = append(list.others, ListedDevice{Index: index, Name: name, DriverVersion: driver})
		}
	}
	return list, nil
}

// deviceIndex reads the first field of a line: the number of the device. It
// takes digits only, so it refuses the first field of a header line.
func deviceIndex(field string) (int, error) {
	if !isDigits(field) {
		return 0, fmt.Errorf("starts with %s, which is not the number of a device", strconv.Quote(messageText(field)))
	}
	index, err := strconv.Atoi(field)
	if err != nil {
		return 0, fmt.Errorf("has the device number %s, which is more than Spork can count", messageText(field))
	}
	return index, nil
}

// mebibyte is the unit of a memory size in the output of the tool.
const mebibyte = 1 << 20

// memorySize reads the second field of a line. It returns the size in bytes
// and true for a device with memory, and false for a device without.
//
// A size of zero counts as no size. The share of a GPU in the profile is
// always above zero, so no caller can take a zero for a share.
func memorySize(field string) (size int64, sized bool, err error) {
	if noValue(field) {
		return 0, false, nil
	}
	if !isDigits(field) {
		return 0, false, fmt.Errorf("has the memory size %s, which is not a whole number", strconv.Quote(messageText(field)))
	}
	count, err := strconv.ParseUint(field, 10, 64)
	if err != nil || count > math.MaxInt64/mebibyte {
		return 0, false, fmt.Errorf("has the memory size %s, which is more than Spork can count", messageText(field))
	}
	if count == 0 {
		return 0, false, nil
	}
	return int64(count) * mebibyte, true, nil
}

// notText reports whether a character has no place in a line of the tool: a
// control character, such as the start of a terminal command, or a character
// that shows as nothing. The names of the devices go to a terminal and to
// the workbench.
func notText(r rune) bool {
	return !unicode.IsPrint(r)
}

// noValue reports whether a field says that the device has no such value.
// The tool prints "[N/A]", older versions print "[Not Supported]", and a
// field can be empty.
func noValue(field string) bool {
	return field == "" || strings.EqualFold(field, "[N/A]") || strings.EqualFold(field, "[Not Supported]")
}

// given returns a text field of a line, and an empty text for a field that
// says that the device has no such value.
func given(field string) string {
	if noValue(field) {
		return ""
	}
	return field
}

// isDigits reports whether a text holds one or more of the digits 0 to 9,
// and nothing else. A sign, a space and a decimal point are not digits.
func isDigits(text string) bool {
	if text == "" {
		return false
	}
	for i := range len(text) {
		if text[i] < '0' || text[i] > '9' {
			return false
		}
	}
	return true
}

// devices holds the devices of a listing by what they are to Spork.
type devices struct {
	// gpu is the GPU that Spork uses. It is nil when no device reports a
	// memory size.
	gpu *GPU
	// otherGPUs holds the other devices that report a memory size, in the
	// order of their numbers. It is never nil.
	otherGPUs []GPU
	// npu is the NPU. It is nil when the listing has none.
	npu *ListedDevice
	// others holds the devices without a memory size that are not the NPU,
	// in the order of their numbers. It is never nil.
	others []ListedDevice
}

// choose says what each device of a listing is. It looks at what a line
// says and never at its place in the output: the order of the lines can
// change with a restart or with a new driver.
//
// The GPU is the device with the largest memory share, and of two with the
// same share the one with the lower number. The NPU is the device without a
// memory size whose name has the word NPU, and of two the one with the lower
// number.
func choose(list listing) devices {
	chosen := devices{otherGPUs: []GPU{}, others: []ListedDevice{}}

	gpus := slices.Clone(list.gpus)
	slices.SortStableFunc(gpus, func(a, b GPU) int {
		if a.MemoryShareBytes != b.MemoryShareBytes {
			return cmp.Compare(b.MemoryShareBytes, a.MemoryShareBytes)
		}
		return cmp.Compare(a.Index, b.Index)
	})
	if len(gpus) > 0 {
		chosen.gpu = &gpus[0]
		chosen.otherGPUs = append(chosen.otherGPUs, gpus[1:]...)
		slices.SortStableFunc(chosen.otherGPUs, func(a, b GPU) int { return cmp.Compare(a.Index, b.Index) })
	}

	others := slices.Clone(list.others)
	slices.SortStableFunc(others, func(a, b ListedDevice) int { return cmp.Compare(a.Index, b.Index) })
	for _, device := range others {
		if chosen.npu == nil && namesNPU(device.Name) {
			chosen.npu = &device
			continue
		}
		chosen.others = append(chosen.others, device)
	}
	return chosen
}

// namesNPU reports whether a device name has the word NPU. It looks at whole
// words, so a name that only holds the letters inside another word does not
// count.
func namesNPU(name string) bool {
	notInWord := func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }
	for word := range strings.FieldsFuncSeq(name, notInWord) {
		if strings.EqualFold(word, "NPU") {
			return true
		}
	}
	return false
}

// askTool runs the tool with its time limit and reads its output. It returns
// the devices, or the reason why Spork has no list of devices. Both are
// empty when ctx ended: the caller then reports the end of ctx.
func (r *Reader) askTool(ctx context.Context) (listing, *Absent) {
	toolCtx, cancel := context.WithTimeout(ctx, r.toolTimeout)
	defer cancel()
	output, err := r.deps.Tool.Query(toolCtx)
	if ctx.Err() != nil {
		return listing{}, nil
	}
	if err != nil {
		// ctx has not ended, so an end of toolCtx is the time limit.
		return listing{}, toolAbsent(err, toolCtx.Err() != nil, r.toolTimeout)
	}
	list, err := parseListing(output)
	if err != nil {
		return listing{}, &Absent{
			Code:    AbsentBadOutput,
			Message: fmt.Sprintf("The NVIDIA tool printed something that Spork cannot read as its list of devices: %s.", err),
		}
	}
	return list, nil
}

// toolAbsent turns the error of a Tool into the reason why Spork has no list
// of devices. timedOut says that the time limit of the tool passed before
// the Tool returned, and timeout is that limit.
func toolAbsent(err error, timedOut bool, timeout time.Duration) *Absent {
	var exit *ToolExitError
	switch {
	case timedOut:
		return &Absent{
			Code:    AbsentTimedOut,
			Message: fmt.Sprintf("The NVIDIA tool did not end within %s, and Spork ended it.", seconds(timeout)),
		}
	case errors.Is(err, ErrToolMissing):
		return &Absent{
			Code:    AbsentToolMissing,
			Message: "Spork did not find the NVIDIA tool, nvidia-smi. The NVIDIA driver installs it, so this machine has no NVIDIA driver, or the tool is not in the system folder and not on PATH.",
		}
	case errors.Is(err, ErrToolOutput):
		return &Absent{
			Code:    AbsentBadOutput,
			Message: "The NVIDIA tool wrote far more than a list of devices holds, and Spork did not read it.",
		}
	case errors.As(err, &exit):
		message := fmt.Sprintf("The NVIDIA tool ended with the exit code %d and wrote nothing.", exit.Code)
		if exit.Line != "" {
			message = fmt.Sprintf("The NVIDIA tool ended with the exit code %d. Its first line was: %s", exit.Code, strconv.Quote(exit.Line))
		}
		return &Absent{Code: AbsentToolFailed, Message: message}
	default:
		return &Absent{
			Code:    AbsentToolFailed,
			Message: fmt.Sprintf("Spork could not run the NVIDIA tool: %s.", cause(err)),
		}
	}
}

// seconds writes a time limit for a message, such as "5 seconds".
func seconds(limit time.Duration) string {
	if limit == time.Second {
		return "1 second"
	}
	return strconv.FormatFloat(limit.Seconds(), 'f', -1, 64) + " seconds"
}
