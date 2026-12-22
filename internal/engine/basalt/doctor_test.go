package basalt

import (
	"strings"
	"testing"

	"github.com/bambash/spork/internal/engine"
)

// The answers and the log lines of doctor-ok.json, doctor-cublas-fail.json
// and doctor-cublas-fail-lines.txt are the real output of Basalt v0.10.0 on a
// Linux WSL2 machine. Only the folder of the engine copy is replaced. The
// other answers in this file are invented. They have the shape of the real
// answer, and only the fields id, status and message, the six check IDs and
// the status ok were seen. Their status words are the ones that the engine
// documents.
func TestExplainDoctor(t *testing.T) {
	realFail := []byte(readTestdata(t, "doctor-cublas-fail.json"))
	realOK := []byte(readTestdata(t, "doctor-ok.json"))
	realLines := readTestdata(t, "doctor-cublas-fail-lines.txt")

	cases := []struct {
		name    string
		answer  string
		tail    string
		want    string
		mustSay []string
	}{
		{name: "real failing answer", answer: string(realFail), tail: realLines,
			want: CauseCublasMissing, mustSay: []string{"libcublas.so.13", "ldconfig"}},
		{name: "real passing answer, and a log that says cuBLAS is not found", answer: string(realOK),
			tail: "error: libcublas.so.13 not found\n", want: ""},
		{name: "invented: cuBLAS failed on one line", answer: `{"checks":[{"id":"cublas","status":"fail","message":"invented problem"}]}`,
			want: CauseCublasMissing, mustSay: []string{"libcublas.so.13"}},
		{name: "invented: healthy cuBLAS beside a failed GPU", answer: `{"checks":[{"id":"gpu","status":"fail","message":"not found"},{"id":"cublas","status":"ok","message":"cuBLAS 13.4.1"}]}`,
			want: ""},
		{name: "invented: cuBLAS with the status warn beside a failed GPU", answer: `{"checks":[{"id":"gpu","status":"fail","message":"GPU missing"},{"id":"cublas","status":"warn","message":"invented warning"}]}`,
			want: ""},
		{name: "invented: no cuBLAS check, and the log names the library", answer: `{"checks":[{"id":"gpu","status":"fail","message":"GPU missing"}]}`,
			tail: "error: libcublas.so.13 not found\n", want: CauseCublasMissing},
		{name: "invented: cuBLAS without a status", answer: `{"checks":[{"id":"cublas","message":"invented problem"}]}`, want: ""},
		{name: "invented: cuBLAS failed with a number as the message", answer: `{"checks":[{"id":"cublas","status":"fail","message":42}]}`,
			want: CauseCublasMissing, mustSay: []string{"libcublas.so.13"}},
		{name: "invented: the answer is not JSON, and the log names the library", answer: "cuBLAS 13 did not load\n",
			tail: "error: libcublas.so.13 not found\n", want: CauseCublasMissing},
		{name: "invented: an empty answer and an empty log", answer: "", want: ""},
	}
	a := New(Options{})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := a.ExplainDoctor(1, []byte(tc.answer), tc.tail)
			if got.Cause != tc.want {
				t.Fatalf("cause = %q, want %q (%+v)", got.Cause, tc.want, got)
			}
			if tc.want == "" {
				return
			}
			if got.Class != engine.ExitMissingLibrary {
				t.Errorf("class = %q, want %q", got.Class, engine.ExitMissingLibrary)
			}
			for _, s := range tc.mustSay {
				if !strings.Contains(got.Message, s) {
					t.Errorf("message %q does not hold %q", got.Message, s)
				}
			}
		})
	}
}

// TestFailedChecks reads the lines of the failed checks of an answer.
func TestFailedChecks(t *testing.T) {
	cases := []struct {
		name   string
		answer string
		want   []string
	}{
		{name: "invented: one failed check, and its message holds two spaces",
			answer: `{"checks":[{"id":"driver","status":"fail","message":"the path  C:\\x is wrong"}]}`,
			want:   []string{`Failed check driver: the path  C:\x is wrong`}},
		{name: "invented: no message, a null message, and a number as the message",
			answer: `{"checks":[{"id":"gpu","status":"fail"},{"id":"gpu","status":"fail","message":null},{"id":"gpu","status":"fail","message":7}]}`,
			want:   []string{"Failed check gpu", "Failed check gpu", "Failed check gpu"}},
		{name: "invented: no ID", answer: `{"checks":[{"status":"fail","message":"an invented problem"}]}`,
			want: []string{"Failed check: an invented problem"}},
		{name: "invented: line breaks in a message become one line",
			answer: `{"checks":[{"id":"ram","status":"fail","message":"first\r\nsecond\nthird\rfourth"}]}`,
			want:   []string{"Failed check ram: first second third fourth"}},
		{name: "invented: two failed checks with a warning and an ok between them, in order",
			answer: `{"checks":[{"id":"driver","status":"fail","message":"one"},{"id":"ram","status":"warn","message":"two"},{"id":"gpu","status":"ok","message":"three"},{"id":"port","status":"fail","message":"four"}]}`,
			want:   []string{"Failed check driver: one", "Failed check port: four"}},
		{name: "invented: a passing answer", answer: `{"checks":[{"id":"gpu","status":"ok","message":"fine"}]}`},
		{name: "empty answer", answer: ""},
		{name: "answer that is not JSON", answer: "an invented answer line"},
		{name: "answer cut in the middle", answer: `{"checks":[{"id":"driver","status":"fail","mes`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := FailedChecks([]byte(tc.answer))
			if len(got) != len(tc.want) {
				t.Fatalf("FailedChecks = %q, want %q", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("line %d = %q, want %q", i, got[i], tc.want[i])
				}
			}
		})
	}
}

// The real answer keeps its long message in one line that starts with the
// name of the check.
func TestFailedChecksOnTheRealAnswer(t *testing.T) {
	got := FailedChecks([]byte(readTestdata(t, "doctor-cublas-fail.json")))
	if len(got) != 1 || !strings.HasPrefix(got[0], "Failed check cublas: cuBLAS 13 did not load") {
		t.Errorf("FailedChecks = %q, want one line that starts with the cuBLAS check", got)
	}
	if got := FailedChecks([]byte(readTestdata(t, "doctor-ok.json"))); len(got) != 0 {
		t.Errorf("FailedChecks of the passing answer = %q, want none", got)
	}
}

// The text rule of Explain names the cuBLAS cause from the real lines of the
// failing doctor. Those lines hold "cannot open shared object file".
func TestExplainTextRuleOnTheRealLines(t *testing.T) {
	got := New(Options{}).Explain(1, readTestdata(t, "doctor-cublas-fail-lines.txt"))
	if got.Cause != CauseCublasMissing || got.Class != engine.ExitMissingLibrary {
		t.Errorf("Explain = %+v, want the cuBLAS cause", got)
	}
}
