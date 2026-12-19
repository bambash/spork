package engine

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Sample is one value of a metrics page in the Prometheus text format.
type Sample struct {
	Name   string
	Labels map[string]string
	Value  float64
}

// Samples are the values of one metrics page, in the order of the page.
type Samples []Sample

// Value returns the value of the first sample with the name. The second
// result is false when the page has no such sample, so a metric that an
// engine does not report stays unknown.
func (s Samples) Value(name string) (float64, bool) {
	for _, sample := range s {
		if sample.Name == name {
			return sample.Value, true
		}
	}
	return 0, false
}

// Sum returns the sum of every sample with the name. An engine that labels
// its metrics reports one sample for each set of labels.
func (s Samples) Sum(name string) (float64, bool) {
	var sum float64
	found := false
	for _, sample := range s {
		if sample.Name == name {
			sum += sample.Value
			found = true
		}
	}
	return sum, found
}

// Number returns the sum of every sample with the name. It is unknown when
// the page has no such sample, and when the sum is not a finite number: an
// engine writes NaN for a value that it has not measured yet.
func (s Samples) Number(name string) Opt[float64] {
	v, ok := s.Sum(name)
	if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
		return Opt[float64]{}
	}
	return Known(v)
}

// Count returns the sum of every sample with the name as a whole number,
// for a metric that counts things. It drops a fraction. It is unknown when
// Number is, and when the sum is negative or too large to be a count.
func (s Samples) Count(name string) Opt[int64] {
	v, ok := s.Number(name).Get()
	if !ok || v < 0 || v >= 1<<63 {
		return Opt[int64]{}
	}
	return Known(int64(v))
}

// ParsePrometheus reads a metrics page in the Prometheus text format, which
// all the engines can write. It keeps the samples and leaves out the
// comments.
//
// A line that is not a sample is skipped, so one line that an engine writes
// in a new way does not cost the other numbers of the page. The second
// result is the number of skipped lines: report it in Metrics.SkippedLines.
// A number from a skipped line stays unknown, as every number that the page
// does not hold. It never becomes 0.
//
// A page that holds lines and not one sample is not a metrics page, for
// example the HTML page of an error. It gives an error, which never repeats
// a text of the page.
func ParsePrometheus(data []byte) (samples Samples, skipped int, err error) {
	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		sample, ok := parseSample(line)
		if !ok {
			skipped++
			continue
		}
		samples = append(samples, sample)
	}
	if len(samples) == 0 && skipped > 0 {
		return nil, skipped, fmt.Errorf("read the metrics: not one of the %d lines is a sample", skipped)
	}
	return samples, skipped, nil
}

func parseSample(line string) (Sample, bool) {
	end := 0
	for end < len(line) && isMetricNameByte(line[end], end == 0) {
		end++
	}
	if end == 0 {
		return Sample{}, false
	}
	sample := Sample{Name: line[:end]}
	rest := line[end:]
	if strings.HasPrefix(rest, "{") {
		labels, after, ok := parseLabels(rest[1:])
		if !ok {
			return Sample{}, false
		}
		sample.Labels, rest = labels, after
	}
	// A blank ends the name and the labels.
	if !strings.HasPrefix(rest, " ") && !strings.HasPrefix(rest, "\t") {
		return Sample{}, false
	}
	// The value is the first field. A time stamp may follow it.
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return Sample{}, false
	}
	value, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return Sample{}, false
	}
	sample.Value = value
	return sample, true
}

// parseLabels reads the labels after the opening brace and returns the text
// after the closing brace.
func parseLabels(s string) (labels map[string]string, rest string, ok bool) {
	labels = make(map[string]string)
	for {
		s = strings.TrimLeft(s, " \t")
		if strings.HasPrefix(s, "}") {
			return labels, s[1:], true
		}
		end := 0
		for end < len(s) && isLabelNameByte(s[end], end == 0) {
			end++
		}
		if end == 0 {
			return nil, "", false
		}
		name := s[:end]
		s = strings.TrimLeft(s[end:], " \t")
		if !strings.HasPrefix(s, "=") {
			return nil, "", false
		}
		s = strings.TrimLeft(s[1:], " \t")
		if !strings.HasPrefix(s, `"`) {
			return nil, "", false
		}
		value, after, ok := parseLabelValue(s[1:])
		if !ok {
			return nil, "", false
		}
		labels[name] = value
		s = strings.TrimLeft(after, " \t")
		switch {
		case strings.HasPrefix(s, ","):
			s = s[1:]
		case strings.HasPrefix(s, "}"):
		default:
			return nil, "", false
		}
	}
}

// parseLabelValue reads a label value after its opening quote. The format
// escapes a backslash, a quote and a line feed.
func parseLabelValue(s string) (value, rest string, ok bool) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			return b.String(), s[i+1:], true
		case '\\':
			i++
			if i == len(s) {
				return "", "", false
			}
			switch s[i] {
			case 'n':
				b.WriteByte('\n')
			case '\\', '"':
				b.WriteByte(s[i])
			default:
				return "", "", false
			}
		default:
			b.WriteByte(s[i])
		}
	}
	return "", "", false
}

func isMetricNameByte(c byte, first bool) bool {
	return c == ':' || isLabelNameByte(c, first)
}

func isLabelNameByte(c byte, first bool) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c == '_':
		return true
	case c >= '0' && c <= '9':
		return !first
	default:
		return false
	}
}
