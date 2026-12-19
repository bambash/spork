package engine

import (
	"math"
	"strings"
	"testing"
)

const promPage = `# HELP stub:prompt_tokens_total Number of prompt tokens processed.
# TYPE stub:prompt_tokens_total counter
stub:prompt_tokens_total 1234
stub:decode_seconds_total 12.5

stub:requests_running{model="mirepoix-9b"} 2.0
stub:generated_tokens_total{model="mirepoix-9b",slot="0"} 4.5e+03
stub:generated_tokens_total{model="mirepoix-9b",slot="1"} 500
with_timestamp 7 1700000000000
special{kind="nan"} NaN
special{kind="inf"} +Inf
escaped{path="a\\b",quote="say \"hi\"",lines="a\nb"} 1
trailing_comma{a="1",} 4
empty_labels{} 5
spaced_labels{ a = "1" , b = "2" } 6
`

func TestParsePrometheus(t *testing.T) {
	samples, skipped, err := ParsePrometheus([]byte(promPage))
	if err != nil {
		t.Fatal(err)
	}
	if len(samples) != 12 || skipped != 0 {
		t.Fatalf("got %d samples and %d skipped lines, want 12 and 0", len(samples), skipped)
	}

	if v, ok := samples.Value("stub:prompt_tokens_total"); !ok || v != 1234 {
		t.Errorf("prompt tokens = %v, %v", v, ok)
	}
	if v, ok := samples.Value("stub:decode_seconds_total"); !ok || v != 12.5 {
		t.Errorf("decode seconds = %v, %v", v, ok)
	}
	if v, ok := samples.Value("stub:requests_running"); !ok || v != 2 {
		t.Errorf("running = %v, %v", v, ok)
	}
	// Value gives the first sample and Sum adds up the labelled ones.
	if v, ok := samples.Value("stub:generated_tokens_total"); !ok || v != 4500 {
		t.Errorf("first generated tokens = %v, %v", v, ok)
	}
	if v, ok := samples.Sum("stub:generated_tokens_total"); !ok || v != 5000 {
		t.Errorf("sum of generated tokens = %v, %v", v, ok)
	}
	if v, ok := samples.Value("with_timestamp"); !ok || v != 7 {
		t.Errorf("a sample with a time stamp = %v, %v", v, ok)
	}

	// A metric that the page does not have stays unknown.
	if _, ok := samples.Value("stub:kv_cache_usage_ratio"); ok {
		t.Error("Value found a metric that the page does not have")
	}
	if _, ok := samples.Sum("stub:kv_cache_usage_ratio"); ok {
		t.Error("Sum found a metric that the page does not have")
	}
	// A name is matched whole.
	if _, ok := samples.Value("stub:prompt_tokens"); ok {
		t.Error("Value matched the start of a name")
	}

	byName := func(name string) Sample {
		for _, s := range samples {
			if s.Name == name {
				return s
			}
		}
		t.Fatalf("no sample with the name %s", name)
		return Sample{}
	}
	if s := byName("stub:prompt_tokens_total"); s.Labels != nil {
		t.Errorf("a sample without labels has %v", s.Labels)
	}
	if s := byName("stub:generated_tokens_total"); s.Labels["model"] != "mirepoix-9b" || s.Labels["slot"] != "0" {
		t.Errorf("labels = %v", s.Labels)
	}
	if s := byName("escaped"); s.Labels["path"] != `a\b` || s.Labels["quote"] != `say "hi"` || s.Labels["lines"] != "a\nb" {
		t.Errorf("escaped labels = %q", s.Labels)
	}
	if s := byName("trailing_comma"); len(s.Labels) != 1 || s.Value != 4 {
		t.Errorf("a label list that ends with a comma = %+v", s)
	}
	if s := byName("empty_labels"); len(s.Labels) != 0 || s.Value != 5 {
		t.Errorf("an empty label list = %+v", s)
	}
	if s := byName("spaced_labels"); s.Labels["a"] != "1" || s.Labels["b"] != "2" || s.Value != 6 {
		t.Errorf("a label list with blanks = %+v", s)
	}

	var nan, inf float64
	for _, s := range samples {
		if s.Name == "special" && s.Labels["kind"] == "nan" {
			nan = s.Value
		}
		if s.Name == "special" && s.Labels["kind"] == "inf" {
			inf = s.Value
		}
	}
	if !math.IsNaN(nan) || !math.IsInf(inf, 1) {
		t.Errorf("special values = %v and %v, want NaN and +Inf", nan, inf)
	}
}

func TestSamplesNumberAndCount(t *testing.T) {
	samples, _, err := ParsePrometheus([]byte(promPage + `negative_total -3
huge_total 1e30
fraction_total 41.9
part_nan{slot="0"} 5
part_nan{slot="1"} NaN
`))
	if err != nil {
		t.Fatal(err)
	}
	numbers := map[string]Opt[float64]{
		"stub:decode_seconds_total":   Known(12.5),
		"stub:generated_tokens_total": Known(5000.0),
		"negative_total":              Known(-3.0),
		"huge_total":                  Known(1e30),
		// A value that the engine has not measured is unknown, and so is a
		// sum with such a part.
		"special":  {},
		"part_nan": {},
		// A metric that the page does not have is unknown.
		"stub:kv_cache_usage_ratio": {},
	}
	for name, want := range numbers {
		if got := samples.Number(name); got != want {
			t.Errorf("Number(%q) = %v, want %v", name, got, want)
		}
	}
	counts := map[string]Opt[int64]{
		"stub:prompt_tokens_total":    Known(int64(1234)),
		"stub:generated_tokens_total": Known(int64(5000)),
		"stub:requests_running":       Known(int64(2)),
		"fraction_total":              Known(int64(41)),
		// A count is never negative, and never larger than a count can be.
		"negative_total":            {},
		"huge_total":                {},
		"special":                   {},
		"part_nan":                  {},
		"stub:kv_cache_usage_ratio": {},
	}
	for name, want := range counts {
		if got := samples.Count(name); got != want {
			t.Errorf("Count(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestParsePrometheusOtherLineEnds(t *testing.T) {
	samples, skipped, err := ParsePrometheus([]byte("# a comment\r\na_total 1\r\nb_total{x=\"y\"} 2\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(samples) != 2 || skipped != 0 || samples[1].Labels["x"] != "y" || samples[1].Value != 2 {
		t.Errorf("samples = %+v, skipped = %d", samples, skipped)
	}

	// The last line needs no line end.
	samples, skipped, err = ParsePrometheus([]byte("a_total 1"))
	if err != nil || len(samples) != 1 || skipped != 0 {
		t.Errorf("a page with no line end at the end: %+v, %d, %v", samples, skipped, err)
	}
	// A page with no sample and no other line is an engine that reports
	// nothing. That is not an error.
	for name, page := range map[string]string{"an empty page": "", "blank lines": "\n \n\t\n", "comments only": "# HELP a_total A.\n# TYPE a_total counter\n"} {
		samples, skipped, err = ParsePrometheus([]byte(page))
		if err != nil || len(samples) != 0 || skipped != 0 {
			t.Errorf("%s: %+v, %d, %v, want nothing and no error", name, samples, skipped, err)
		}
	}
}

// badLines are lines that are not samples.
func badLines() map[string]string {
	return map[string]string{
		"no value":                   "a_total",
		"value that is not a number": "a_total many",
		"labels with no end":         `a_total{x="y" 1`,
		"label value with no end":    `a_total{x="y} 1`,
		"label with no value":        `a_total{x} 1`,
		"label value with no quotes": `a_total{x=y} 1`,
		"unknown escape":             `a_total{x="a\tb"} 1`,
		"escape at the end":          `a_total{x="a\`,
		"name that starts badly":     "9lives 1",
		"no name":                    `{x="y"} 1`,
		"text that is not a page":    "<html><body>not found</body></html>",
		"name glued to junk":         "a_total=1",
		"no blank before the value":  `a_total{x="y"}1`,
	}
}

func TestParsePrometheusSkipsALineThatIsNotASample(t *testing.T) {
	for name, line := range badLines() {
		t.Run(name, func(t *testing.T) {
			page := "ok_total 1\n" + line + "\nalso_ok_total 2\n"
			samples, skipped, err := ParsePrometheus([]byte(page))
			if err != nil {
				t.Fatalf("one line that is not a sample failed the whole page: %v", err)
			}
			if skipped != 1 {
				t.Errorf("skipped = %d, want 1", skipped)
			}
			// The lines around the skipped one keep their numbers.
			if len(samples) != 2 || samples.Number("ok_total") != Known(1.0) || samples.Number("also_ok_total") != Known(2.0) {
				t.Errorf("samples = %+v, want the two good lines", samples)
			}
			// The number of the skipped line is unknown. It is never 0.
			if got := samples.Number("a_total"); got.IsKnown() {
				t.Errorf("the number of a skipped line is %v, want unknown", got)
			}
			if got := samples.Count("a_total"); got.IsKnown() {
				t.Errorf("the count of a skipped line is %v, want unknown", got)
			}
		})
	}

	// Every skipped line is counted.
	var page strings.Builder
	page.WriteString("first_total 1\n")
	for _, line := range badLines() {
		page.WriteString(line + "\n")
	}
	page.WriteString("last_total 2\n")
	samples, skipped, err := ParsePrometheus([]byte(page.String()))
	if err != nil || len(samples) != 2 || skipped != len(badLines()) {
		t.Errorf("got %d samples, %d skipped lines and %v, want 2, %d and no error", len(samples), skipped, err, len(badLines()))
	}
}

func TestParsePrometheusRefusesAPageWithNoSample(t *testing.T) {
	pages := map[string]string{
		"a page of HTML":     "<html>\n<body>not found</body>\n</html>\n",
		"a reply in JSON":    `{"error":{"message":"the model is loading"}}`,
		"one line of text":   "service unavailable",
		"comments and junk":  "# a comment\nnot a sample at all\n",
		"a sample with junk": "a_total many\n",
	}
	for name, page := range pages {
		t.Run(name, func(t *testing.T) {
			samples, skipped, err := ParsePrometheus([]byte(page))
			if err == nil {
				t.Fatalf("ParsePrometheus accepted a page with no sample: %+v", samples)
			}
			if samples != nil || skipped == 0 {
				t.Errorf("samples = %+v and skipped = %d, want no samples and the number of lines", samples, skipped)
			}
			// The page of a broken engine can hold anything. The error must
			// not repeat it.
			for line := range strings.SplitSeq(strings.TrimSpace(page), "\n") {
				if strings.Contains(err.Error(), line) {
					t.Errorf("the error repeats a line of the page: %v", err)
				}
			}
		})
	}
}
