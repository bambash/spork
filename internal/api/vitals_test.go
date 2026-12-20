package api

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

// fakeVitals is the Vitals service of the tests.
type fakeVitals struct {
	latest  *apitypes.Vitals
	history []apitypes.Vitals
}

func (v *fakeVitals) Latest() (apitypes.Vitals, bool) {
	if v.latest == nil {
		return apitypes.Vitals{}, false
	}
	return *v.latest, true
}

func (v *fakeVitals) History() []apitypes.Vitals { return v.history }

// vitalsSample returns a sample with invented values.
func vitalsSample(second int) apitypes.Vitals {
	used, total := int64(1<<30), int64(96<<30)
	return apitypes.Vitals{
		At:    time.Date(2031, 3, 4, 5, 6, second, 0, time.UTC),
		GPU:   apitypes.VitalsGPU{Name: "Example GPU", MemoryUsedBytes: &used, MemoryTotalBytes: &total},
		Disks: []apitypes.VitalsDisk{},
		Power: apitypes.VitalsPower{Source: apitypes.VitalsPowerUnknown},
	}
}

func vitalsHarness(t *testing.T, service Vitals) *harness {
	t.Helper()
	return newHarness(t, func(o *Options) { o.Services.Vitals = service })
}

func TestVitalsAnswersWithTheLastSample(t *testing.T) {
	sample := vitalsSample(7)
	h := vitalsHarness(t, &fakeVitals{latest: &sample})
	rec := h.serve(request(http.MethodGet, "/api/v1/vitals", withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	var got apitypes.VitalsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("read the answer: %v", err)
	}
	if got.Sample == nil || !reflect.DeepEqual(*got.Sample, sample) {
		t.Errorf("sample = %+v, want %+v", got.Sample, sample)
	}
	for _, want := range []string{`"at":"2031-03-04T05:06:07Z"`, `"memory_total_bytes":103079215104`, `"cpu_use_percent":null`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("body = %s, want %s", rec.Body.String(), want)
		}
	}
}

func TestVitalsBeforeTheFirstSampleIsNull(t *testing.T) {
	h := vitalsHarness(t, &fakeVitals{})
	rec := h.serve(request(http.MethodGet, "/api/v1/vitals", withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	if body := strings.TrimSpace(rec.Body.String()); body != `{"sample":null}` {
		t.Errorf("body = %s, want {\"sample\":null}", body)
	}
}

func TestVitalsHistoryAnswersOldestFirst(t *testing.T) {
	history := []apitypes.Vitals{vitalsSample(1), vitalsSample(3)}
	h := vitalsHarness(t, &fakeVitals{history: history})
	rec := h.serve(request(http.MethodGet, "/api/v1/vitals/history", withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	var got apitypes.VitalsHistoryResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("read the answer: %v", err)
	}
	if !reflect.DeepEqual(got.Samples, history) {
		t.Errorf("samples = %+v, want %+v", got.Samples, history)
	}
}

func TestVitalsHistoryIsAListWhenEmpty(t *testing.T) {
	h := vitalsHarness(t, &fakeVitals{})
	rec := h.serve(request(http.MethodGet, "/api/v1/vitals/history", withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	if body := strings.TrimSpace(rec.Body.String()); body != `{"samples":[]}` {
		t.Errorf("body = %s, want {\"samples\":[]}", body)
	}
}

func TestVitalsWithoutTheServiceIsNotAvailable(t *testing.T) {
	h := newHarness(t)
	for _, path := range []string{"/api/v1/vitals", "/api/v1/vitals/history"} {
		rec := h.serve(request(http.MethodGet, path, withBearer(h.token)))
		info := wantError(t, rec, http.StatusServiceUnavailable, apitypes.CodeNotAvailable)
		if info.Detail["feature"] != "vitals" {
			t.Errorf("%s: detail = %v, want the feature vitals", path, info.Detail)
		}
	}
}

func TestVitalsNeedsASignIn(t *testing.T) {
	h := vitalsHarness(t, &fakeVitals{})
	for _, path := range []string{"/api/v1/vitals", "/api/v1/vitals/history"} {
		rec := h.serve(request(http.MethodGet, path))
		wantError(t, rec, http.StatusUnauthorized, apitypes.CodeUnauthorized)
	}
}

func TestVitalsIsAFeature(t *testing.T) {
	h := vitalsHarness(t, &fakeVitals{})
	rec := h.serve(request(http.MethodGet, "/api/v1/meta", withBearer(h.token)))
	var meta apitypes.Meta
	if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(meta.Features, []string{"daemon", "vitals", "events"}) {
		t.Errorf("Features = %v, want daemon, vitals and events", meta.Features)
	}
}
