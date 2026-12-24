package prep

import (
	"math"
	"regexp"
	"strconv"
)

// LineKind says what a line of the converter output is.
type LineKind int

const (
	// LineOther is a line that no pattern matches.
	LineOther LineKind = iota
	// LineStage is a line that starts a stage, such as "writing sections:".
	LineStage
	// LineSection is the row of a section that the converter wrote.
	LineSection
	// LineDone is the last line of a successful conversion.
	LineDone
	// LinePart is the line of a part that the converter wrote.
	LinePart
	// LineError is a fatal error of the converter, or the last line of a Python traceback.
	LineError
	// LineWarning is a warning of the converter.
	LineWarning
)

// Line is one parsed line of the converter output.
type Line struct {
	// Kind says what the line is.
	Kind LineKind
	// Section is the name of the section, for LineSection.
	Section string
	// Bytes is the size of the section for LineSection, and the size of the
	// part for LinePart.
	Bytes int64
	// Text is the text of a stage, error or warning, and the output path for
	// LineDone.
	Text string
}

var (
	ansiCode   = regexp.MustCompile(`\x1b\[[0-9;]*m`)
	sectionRow = regexp.MustCompile(`^  (\S+)\s+(\d+\.\d{3}) GiB\s+(\d+|inf) MB/s$`)
	doneRow    = regexp.MustCompile(`^done: (\d+) sections, (\d+\.\d{3}) GiB, (\d+(?:\.\d+)?) s -> (.+)$`)
	partRow    = regexp.MustCompile(`^part (.+?)  (\d+) bytes$`)
	errorRow   = regexp.MustCompile(`^convert: (.+)$`)
	// usageRow is an error of the argument parser of the converter.
	usageRow = regexp.MustCompile(`^convert\.py: error: (.+)$`)
	// exceptionRow is the last line of a Python traceback, such as "KeyError: 'x'".
	// The converter ends with one when it did not expect a fault.
	exceptionRow = regexp.MustCompile(`^(?:(?:[A-Za-z_]\w*\.)*[A-Za-z_]\w*(?:Error|Exception)|(?:[A-Za-z_]\w*\.)+error)(?:: .+)?$`)
	warningRow   = regexp.MustCompile(`^WARNING: (.+)$`)
	stageRow     = regexp.MustCompile(`^(reading the source GGUFs|writing sections:|planning sections:)`)
)

// gibibyte is the size of one GiB in bytes.
const gibibyte = 1 << 30

// ParseLine parses one line of the converter output. ANSI colour codes are removed
// first. A line that no pattern matches is LineOther.
func ParseLine(s string) Line {
	s = ansiCode.ReplaceAllString(s, "")
	if m := sectionRow.FindStringSubmatch(s); m != nil {
		gib, _ := strconv.ParseFloat(m[2], 64)
		return Line{Kind: LineSection, Section: m[1], Bytes: int64(math.Round(gib * gibibyte))}
	}
	if m := doneRow.FindStringSubmatch(s); m != nil {
		return Line{Kind: LineDone, Text: m[4]}
	}
	if m := partRow.FindStringSubmatch(s); m != nil {
		n, _ := strconv.ParseInt(m[2], 10, 64)
		return Line{Kind: LinePart, Text: m[1], Bytes: n}
	}
	if m := errorRow.FindStringSubmatch(s); m != nil {
		return Line{Kind: LineError, Text: m[1]}
	}
	if m := usageRow.FindStringSubmatch(s); m != nil {
		return Line{Kind: LineError, Text: m[1]}
	}
	if exceptionRow.MatchString(s) {
		return Line{Kind: LineError, Text: s}
	}
	if m := warningRow.FindStringSubmatch(s); m != nil {
		return Line{Kind: LineWarning, Text: m[1]}
	}
	if m := stageRow.FindStringSubmatch(s); m != nil {
		return Line{Kind: LineStage, Text: s}
	}
	return Line{Kind: LineOther, Text: s}
}
