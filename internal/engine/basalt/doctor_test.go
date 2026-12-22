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

// The text rule of Explain names the cuBLAS cause from the real lines of the
// failing doctor. Those lines hold "cannot open shared object file".
func TestExplainTextRuleOnTheRealLines(t *testing.T) {
	got := New(Options{}).Explain(1, readTestdata(t, "doctor-cublas-fail-lines.txt"))
	if got.Cause != CauseCublasMissing || got.Class != engine.ExitMissingLibrary {
		t.Errorf("Explain = %+v, want the cuBLAS cause", got)
	}
}
