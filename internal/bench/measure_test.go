package bench

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

// stepClock returns t0 plus n seconds on the n-th call, from 0.
type stepClock struct {
	t0 time.Time
	n  int
}

func (c *stepClock) Now() time.Time {
	t := c.t0.Add(time.Duration(c.n) * time.Second)
	c.n++
	return t
}

func ptr(v float64) *float64 { return &v }

// asRunFailure returns the *runFailure in err, or fails the test.
func asRunFailure(t *testing.T, err error) *runFailure {
	t.Helper()
	var f *runFailure
	if !errors.As(err, &f) {
		t.Fatalf("error = %v, want a *runFailure", err)
	}
	return f
}

func TestSampleOfSubtractsOneToken(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		r    reading
		want apitypes.BenchSample
	}{
		{
			name: "usage block gives the counts",
			r: reading{status: http.StatusOK, first: t0.Add(time.Second), last: t0.Add(3 * time.Second), chunks: 4,
				usage: &usageBlock{PromptTokens: 1000, CompletionTokens: 11,
					PromptTokensDetails: &struct {
						CachedTokens int `json:"cached_tokens"`
					}{CachedTokens: 200}}},
			want: apitypes.BenchSample{PromptTokens: 1000, CachedTokens: 200, OutputTokens: 11, TTFTSeconds: 1,
				DecodeTokensPerSecond: ptr(5), PromptTokensPerSecond: ptr(800)},
		},
		{
			name: "one output token has no decode speed",
			r:    reading{status: http.StatusOK, first: t0.Add(time.Second), last: t0.Add(time.Second), chunks: 1},
			want: apitypes.BenchSample{OutputTokens: 1, TTFTSeconds: 1},
		},
		{
			name: "no usage block counts the chunks and has no prompt speed",
			r:    reading{status: http.StatusOK, first: t0.Add(time.Second), last: t0.Add(3 * time.Second), chunks: 3},
			want: apitypes.BenchSample{OutputTokens: 3, TTFTSeconds: 1, DecodeTokensPerSecond: ptr(1)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := sampleOf(t0, tt.r)
			if err != nil {
				t.Fatalf("sampleOf: %v", err)
			}
			if got.PromptTokens != tt.want.PromptTokens || got.CachedTokens != tt.want.CachedTokens ||
				got.OutputTokens != tt.want.OutputTokens || got.TTFTSeconds != tt.want.TTFTSeconds {
				t.Errorf("sample = %+v, want %+v", got, tt.want)
			}
			checkOptional(t, "decode", got.DecodeTokensPerSecond, tt.want.DecodeTokensPerSecond)
			checkOptional(t, "prompt", got.PromptTokensPerSecond, tt.want.PromptTokensPerSecond)
		})
	}
}

// checkOptional compares a nullable speed with its wanted value.
func checkOptional(t *testing.T, name string, got, want *float64) {
	t.Helper()
	switch {
	case want == nil && got != nil:
		t.Errorf("%s = %v, want nil", name, *got)
	case want != nil && got == nil:
		t.Errorf("%s = nil, want %v", name, *want)
	case want != nil && math.Abs(*got-*want) > 1e-9:
		t.Errorf("%s = %v, want %v", name, *got, *want)
	}
}

func TestSampleOfRefusesAnErrorAndAnEmptyReply(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		r    reading
		want []string
	}{
		{
			name: "an answer that is not 200 holds the message of the body",
			r: reading{status: http.StatusServiceUnavailable,
				errBody: []byte(`{"error":{"message":"No model is loaded."}}`)},
			want: []string{"503", "No model is loaded."},
		},
		{
			name: "a 200 without a text chunk",
			r:    reading{status: http.StatusOK},
			want: []string{"no token"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := sampleOf(t0, tt.r)
			f := asRunFailure(t, err)
			if f.code != apitypes.BenchFailureRequest {
				t.Errorf("code = %q, want %q", f.code, apitypes.BenchFailureRequest)
			}
			for _, w := range tt.want {
				if !strings.Contains(f.message, w) {
					t.Errorf("message %q does not hold %q", f.message, w)
				}
			}
		})
	}
}

func TestStreamReaderReadsChunksAcrossWrites(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	clock := &stepClock{t0: t0}
	rd := newStreamReader(clock)
	// Each write takes the time of the call: write k is at t0 plus k seconds.
	writes := []string{
		"data: {\"choices\":[{\"delta\":{\"role\":\"assistant\",\"content\":\"\"}}]}\n\n",    // write 0: no token
		"data: {\"choices\":[{\"delta\":{\"con",                                              // write 1: a chunk split
		"tent\":\"Hi\"}}]}\r\n\r\n",                                                          // write 2: the chunk ends here
		"data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"think\"}}]}\n\n",            // write 3
		"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":5,\"completion_tokens\":2}}\n\n", // write 4
		"data: [DONE]\n\n", // write 5
	}
	for _, w := range writes {
		if _, err := rd.Write([]byte(w)); err != nil {
			t.Fatalf("Write: %v", err)
		}
	}
	if rd.r.chunks != 2 {
		t.Errorf("chunks = %d, want 2", rd.r.chunks)
	}
	if want := t0.Add(2 * time.Second); !rd.r.first.Equal(want) {
		t.Errorf("first = %v, want %v", rd.r.first, want)
	}
	if want := t0.Add(3 * time.Second); !rd.r.last.Equal(want) {
		t.Errorf("last = %v, want %v", rd.r.last, want)
	}
	if rd.r.usage == nil || rd.r.usage.CompletionTokens != 2 {
		t.Errorf("usage = %+v, want completion tokens 2", rd.r.usage)
	}
}

func TestStreamReaderSkipsAnOverlongLine(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	rd := newStreamReader(&stepClock{t0: t0})
	long := "data: " + strings.Repeat("x", maxLine+10) + "\n"
	valid := "data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n"
	if _, err := rd.Write([]byte(long + valid)); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if rd.r.chunks != 1 {
		t.Errorf("chunks = %d, want 1: only the valid chunk counts", rd.r.chunks)
	}
}

func TestServeRecoversABrokenReply(t *testing.T) {
	broken := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	})
	_, err := measure(context.Background(), broken, &stepClock{t0: time.Unix(0, 0)}, []byte(`{}`))
	f := asRunFailure(t, err)
	if f.code != apitypes.BenchFailureRequest {
		t.Errorf("code = %q, want %q", f.code, apitypes.BenchFailureRequest)
	}
}

func TestMedian(t *testing.T) {
	tests := []struct {
		name   string
		values []*float64
		want   *float64
	}{
		{name: "none", values: nil, want: nil},
		{name: "odd count", values: []*float64{ptr(3), ptr(1), ptr(2)}, want: ptr(2)},
		{name: "even count", values: []*float64{ptr(4), ptr(1), ptr(3), ptr(2)}, want: ptr(2.5)},
		{name: "a nil value is left out", values: []*float64{nil, ptr(5)}, want: ptr(5)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checkOptional(t, "median", median(tt.values), tt.want)
		})
	}
}
