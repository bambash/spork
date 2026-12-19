package telemetry

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
)

// The arguments of the one command that Spork runs for the numbers of the
// GPU.
//
// Never add an argument, and never run the tool with another list. Other
// arguments of the tool change settings of the driver. A test pins the
// texts.
//
// The name stands last, because a name can hold a comma. Sizes come in
// units of 2^20 bytes, the use in percent, the temperature in degrees
// Celsius and the power in watts. --loop=2 makes the tool print a line for
// each device every two seconds, which is Interval, until it is ended.
const (
	gpuQueryFields = "--query-gpu=index,memory.total,memory.used,utilization.gpu,temperature.gpu,power.draw,name"
	gpuQueryFormat = "--format=csv,noheader,nounits"
	gpuQueryLoop   = "--loop=2"
)

// gpuFields is the number of fields of a line.
const gpuFields = 7

// mebibyte is the unit of a memory size in the output of the tool.
const mebibyte = 1 << 20

// gpuLine is one line of the tool: the numbers of one device. A nil field
// is a value that the device does not report.
type gpuLine struct {
	index       int
	name        string
	totalBytes  *int64
	usedBytes   *int64
	utilization *float64
	temperature *float64
	power       *float64
}

// parseGPULine reads one line of the tool, such as
// "0, 98304, 41210, 37, 52, 18.40, Example GPU".
//
// A field that says that the device has no such value gives nil: an empty
// field, or a text in square brackets such as "[N/A]" or "[Not Supported]".
// Any other field that is not a number makes the line an error. A header
// line is an error too, because its first field is not a device number.
func parseGPULine(line string) (gpuLine, error) {
	line = strings.TrimSpace(strings.TrimPrefix(line, "\uFEFF"))
	if strings.ContainsFunc(line, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return gpuLine{}, errors.New("the line holds a character that is not text")
	}
	fields := strings.SplitN(line, ",", gpuFields)
	if len(fields) < gpuFields {
		return gpuLine{}, fmt.Errorf("the line has %d of the %d fields", len(fields), gpuFields)
	}
	for i := range fields {
		fields[i] = strings.TrimSpace(fields[i])
	}
	if !isDigits(fields[0]) {
		return gpuLine{}, fmt.Errorf("the line starts with %q, which is not the number of a device", fields[0])
	}
	index, err := strconv.Atoi(fields[0])
	if err != nil {
		return gpuLine{}, fmt.Errorf("the device number %q is too large", fields[0])
	}
	parsed := gpuLine{index: index}
	if parsed.totalBytes, err = mebibytes(fields[1]); err != nil {
		return gpuLine{}, fmt.Errorf("memory.total: %w", err)
	}
	if parsed.usedBytes, err = mebibytes(fields[2]); err != nil {
		return gpuLine{}, fmt.Errorf("memory.used: %w", err)
	}
	if parsed.utilization, err = number(fields[3]); err != nil {
		return gpuLine{}, fmt.Errorf("utilization.gpu: %w", err)
	}
	if parsed.temperature, err = number(fields[4]); err != nil {
		return gpuLine{}, fmt.Errorf("temperature.gpu: %w", err)
	}
	if parsed.power, err = number(fields[5]); err != nil {
		return gpuLine{}, fmt.Errorf("power.draw: %w", err)
	}
	if !noValue(fields[6]) {
		parsed.name = fields[6]
	}
	return parsed, nil
}

// noValue reports whether a field says that the device has no such value.
func noValue(field string) bool {
	return field == "" || (strings.HasPrefix(field, "[") && strings.HasSuffix(field, "]"))
}

// isDigits reports whether a text holds one or more of the digits 0 to 9,
// and nothing else.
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

// mebibytes reads a memory size in units of 2^20 bytes and returns it in
// bytes, or nil for a field without a value.
func mebibytes(field string) (*int64, error) {
	if noValue(field) {
		return nil, nil
	}
	if !isDigits(field) {
		return nil, fmt.Errorf("%q is not a whole number", field)
	}
	count, err := strconv.ParseUint(field, 10, 64)
	if err != nil || count > math.MaxInt64/mebibyte {
		return nil, fmt.Errorf("%q is more than Spork can count", field)
	}
	size := int64(count) * mebibyte
	return &size, nil
}

// number reads a number that is zero or more, or nil for a field without a
// value.
func number(field string) (*float64, error) {
	if noValue(field) {
		return nil, nil
	}
	value, err := strconv.ParseFloat(field, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
		return nil, fmt.Errorf("%q is not a number of zero or more", field)
	}
	return &value, nil
}

// chooseGPU returns the GPU of a set of lines: the device with the largest
// memory size, and of two with the same size the one with the lower number.
// It never looks at the place of a line: the NPU can come before or after
// the GPU. The result is false when no line reports a memory size above
// zero.
func chooseGPU(lines []gpuLine) (gpuLine, bool) {
	var best gpuLine
	found := false
	for _, line := range lines {
		if line.totalBytes == nil || *line.totalBytes <= 0 {
			continue
		}
		if !found || *line.totalBytes > *best.totalBytes ||
			(*line.totalBytes == *best.totalBytes && line.index < best.index) {
			best, found = line, true
		}
	}
	return best, found
}

// wire returns the numbers of a line as the sample holds them.
func (l gpuLine) wire() GPU {
	return GPU{
		Name:               l.name,
		UtilizationPercent: l.utilization,
		MemoryUsedBytes:    l.usedBytes,
		MemoryTotalBytes:   l.totalBytes,
		TemperatureCelsius: l.temperature,
		PowerWatts:         l.power,
	}
}
