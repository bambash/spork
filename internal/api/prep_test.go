package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/prep"
	"github.com/bambash/spork/internal/proc"
	"github.com/bambash/spork/internal/store"
)

// stubPrep is the conversion service of a test. It records each call.
type stubPrep struct {
	calls    []string
	overview apitypes.PrepOverview
	plan     apitypes.PrepPlan
	job      apitypes.PrepJob
	list     apitypes.PrepJobList
	err      error
}

var _ Prep = (*stubPrep)(nil)

func (s *stubPrep) Overview(context.Context) (apitypes.PrepOverview, error) {
	s.calls = append(s.calls, "overview")
	return s.overview, s.err
}

func (s *stubPrep) Plan(_ context.Context, req apitypes.PrepRequest) (apitypes.PrepPlan, error) {
	s.calls = append(s.calls, "plan "+req.ModelID+" "+req.RecipeID)
	return s.plan, s.err
}

func (s *stubPrep) Start(_ context.Context, req apitypes.PrepRequest) (apitypes.PrepJob, error) {
	s.calls = append(s.calls, "start "+req.ModelID+" "+req.RecipeID)
	return s.job, s.err
}

func (s *stubPrep) Jobs(context.Context) (apitypes.PrepJobList, error) {
	s.calls = append(s.calls, "jobs")
	return s.list, s.err
}

func (s *stubPrep) Cancel(_ context.Context, id string) (apitypes.PrepJob, error) {
	s.calls = append(s.calls, "cancel "+id)
	return s.job, s.err
}

// testModelID and testRecipeID are invented names of the library and of the table.
const (
	testModelID  = "gguf-7f3a9c2e1b04"
	testRecipeID = "gguf-deepseek41"
)

// prepRequests are one request of each prep route, with the admin token.
func prepRequests(h *harness) []*http.Request {
	body := `{"model_id":"` + testModelID + `","recipe_id":"` + testRecipeID + `"}`
	return []*http.Request{
		request(http.MethodGet, "/api/v1/prep", withBearer(h.token), withHost(h.host)),
		request(http.MethodPost, "/api/v1/prep/plan", withBearer(h.token), withHost(h.host), withJSON(body)),
		request(http.MethodGet, "/api/v1/prep/jobs", withBearer(h.token), withHost(h.host)),
		request(http.MethodPost, "/api/v1/prep/jobs", withBearer(h.token), withHost(h.host), withJSON(body)),
		request(http.MethodPost, "/api/v1/prep/jobs/"+testJobID+"/cancel", withBearer(h.token), withHost(h.host)),
	}
}

func TestPrepRoutesNeedTheService(t *testing.T) {
	h := newHarness(t)
	for _, req := range prepRequests(h) {
		t.Run(req.Method+" "+req.URL.Path, func(t *testing.T) {
			info := wantError(t, h.serve(req), http.StatusServiceUnavailable, "not_available")
			if info.Detail["feature"] != "prep" {
				t.Errorf("detail = %v, want the feature prep", info.Detail)
			}
		})
	}
}

func TestPrepOverviewSendsLists(t *testing.T) {
	stub := &stubPrep{}
	h := newHarness(t, func(o *Options) { o.Services.Prep = stub })
	rec := h.serve(prepRequests(h)[0])
	wantStatus(t, rec, http.StatusOK)
	for _, want := range []string{`"recipes":[]`, `"sources":[]`, `"jobs":[]`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("overview body lacks %s: %s", want, rec.Body.String())
		}
	}
}

func TestPrepPlanDecodesTheRequest(t *testing.T) {
	stub := &stubPrep{}
	h := newHarness(t, func(o *Options) { o.Services.Prep = stub })
	reqs := prepRequests(h)

	bad := h.serve(request(http.MethodPost, "/api/v1/prep/plan", withBearer(h.token), withHost(h.host), withJSON(`{"model_id":`)))
	wantError(t, bad, http.StatusBadRequest, apitypes.CodeInvalidJSON)

	rec := h.serve(reqs[1])
	wantStatus(t, rec, http.StatusOK)
	for _, want := range []string{`"command":[]`, `"notices":[]`, `"blockers":[]`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("plan body lacks %s: %s", want, rec.Body.String())
		}
	}
	if strings.Join(stub.calls, "|") != "plan "+testModelID+" "+testRecipeID {
		t.Errorf("calls = %q, want only the plan with the two IDs", stub.calls)
	}
}

func TestPrepStartAnswers202(t *testing.T) {
	stub := &stubPrep{job: apitypes.PrepJob{ID: testJobID, State: apitypes.PrepJobRunning}}
	h := newHarness(t, func(o *Options) { o.Services.Prep = stub })
	rec := h.serve(prepRequests(h)[3])
	wantStatus(t, rec, http.StatusAccepted)
	for _, want := range []string{`"log_tail":[]`, `"warnings":[]`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("start body lacks %s: %s", want, rec.Body.String())
		}
	}
}

func TestPrepCancelAnswersTheJob(t *testing.T) {
	stub := &stubPrep{job: apitypes.PrepJob{ID: testJobID, State: apitypes.PrepJobCancelled, Code: apitypes.PrepFailureCancelled}}
	h := newHarness(t, func(o *Options) { o.Services.Prep = stub })
	rec := h.serve(prepRequests(h)[4])
	wantStatus(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `"state":"cancelled"`) {
		t.Errorf("cancel body lacks the state: %s", rec.Body.String())
	}
	if strings.Join(stub.calls, "|") != "cancel "+testJobID {
		t.Errorf("calls = %q, want the cancel of the job", stub.calls)
	}
}

// TestPrepSourceFileMissingAnswersItsDetail checks the answer of a checkpoint folder that
// lacks a file: the code, the status and the two details.
func TestPrepSourceFileMissingAnswersItsDetail(t *testing.T) {
	stub := &stubPrep{err: &prep.Error{
		Code:    apitypes.CodePrepSourceFileMissing,
		Message: "The checkpoint folder lacks a file that the converter needs.",
		Detail:  map[string]any{"file": apitypes.PrepFileShardPattern, "need": apitypes.PrepNeedNumberedShards},
	}}
	h := newHarness(t, func(o *Options) { o.Services.Prep = stub })
	rec := h.serve(prepRequests(h)[3])
	info := wantError(t, rec, http.StatusConflict, apitypes.CodePrepSourceFileMissing)
	if info.Detail["file"] != apitypes.PrepFileShardPattern || info.Detail["need"] != apitypes.PrepNeedNumberedShards {
		t.Errorf("detail = %v, want the shard pattern and numbered_shards", info.Detail)
	}
}

// TestPrepErrorStatuses walks every code of the route table. A refusal goes
// to the caller with its status and its detail. A code that is not a refusal
// is a failure of the daemon, and the converter text does not reach the caller.
func TestPrepErrorStatuses(t *testing.T) {
	statuses := map[string]int{
		apitypes.CodePrepRecipeNotFound:            http.StatusNotFound,
		apitypes.CodePrepSourceNotFound:            http.StatusNotFound,
		apitypes.CodePrepJobNotFound:               http.StatusNotFound,
		apitypes.CodePrepRecipeNotForSource:        http.StatusConflict,
		apitypes.CodePrepJobRunning:                http.StatusConflict,
		apitypes.CodePrepJobEnded:                  http.StatusConflict,
		apitypes.CodePrepModelLoaded:               http.StatusConflict,
		apitypes.CodePrepRAMLow:                    http.StatusConflict,
		apitypes.CodePrepNoSpace:                   http.StatusConflict,
		apitypes.CodePrepNoModelsFolder:            http.StatusConflict,
		apitypes.CodePrepOutputExists:              http.StatusConflict,
		apitypes.CodePrepNoEngine:                  http.StatusConflict,
		apitypes.CodePrepConverterMissing:          http.StatusConflict,
		apitypes.CodePrepSourceUnreadable:          http.StatusConflict,
		apitypes.CodePrepNameReserved:              http.StatusConflict,
		apitypes.CodePrepNoHardLink:                http.StatusConflict,
		apitypes.CodePrepSourceNotNVFP4:            http.StatusConflict,
		apitypes.CodePrepSourceShapeUnsupported:    http.StatusConflict,
		apitypes.CodePrepSourceFileMissing:         http.StatusConflict,
		apitypes.CodePrepSourceDraftHeadUnused:     http.StatusConflict,
		apitypes.CodePrepSourceVisionMissing:       http.StatusConflict,
		apitypes.CodePrepSourceVisionUnsupported:   http.StatusConflict,
		apitypes.CodePrepSourcePreprocessorInvalid: http.StatusConflict,
		apitypes.CodePrepSourceVisionTensor:        http.StatusConflict,
	}
	stub := &stubPrep{}
	h := newHarness(t, func(o *Options) { o.Services.Prep = stub })
	for code, want := range statuses {
		// The job codes come only from the cancel of a job, so they are sent there.
		route := 3
		if code == apitypes.CodePrepJobNotFound || code == apitypes.CodePrepJobEnded {
			route = 4
		}
		t.Run(code, func(t *testing.T) {
			stub.err = &prep.Error{Code: code, Message: "A message for people.", Detail: map[string]any{"name": "x"}}
			rec := h.serve(prepRequests(h)[route])
			wantStatus(t, rec, want)
			if !strings.Contains(rec.Body.String(), `"code":"`+code+`"`) || !strings.Contains(rec.Body.String(), `"name":"x"`) {
				t.Errorf("body = %s, want the code and the detail", rec.Body.String())
			}
		})
	}

	t.Run("a failure of the daemon", func(t *testing.T) {
		stub.err = fmt.Errorf("read the source: %w", errors.New("the converter said the file secret.gguf is bad"))
		rec := h.serve(prepRequests(h)[3])
		info := wantError(t, rec, http.StatusInternalServerError, apitypes.CodeInternalError)
		if strings.Contains(rec.Body.String(), "secret") || info.Message == "" {
			t.Errorf("body = %s, want no text of the error", rec.Body.String())
		}
	})
	t.Run("a converter failure is not a refusal", func(t *testing.T) {
		stub.err = &prep.Error{Code: apitypes.PrepFailureConverter, Message: "convert: a line of the converter"}
		rec := h.serve(prepRequests(h)[3])
		wantError(t, rec, http.StatusInternalServerError, apitypes.CodeInternalError)
		if strings.Contains(rec.Body.String(), "a line of the converter") {
			t.Errorf("body = %s, want no line of the converter", rec.Body.String())
		}
	})
}

// TestAnyPrepSessionMayConvert: the request names a model and a recipe only,
// so a limited session may start, plan and cancel a conversion, as the
// route table says.
func TestAnyPrepSessionMayConvert(t *testing.T) {
	m := newNetworkMachine()
	stub := &stubPrep{job: apitypes.PrepJob{ID: testJobID, State: apitypes.PrepJobRunning}}
	h := newHarness(t, onEveryAddress(m), func(o *Options) { o.Services.Prep = stub })
	network := h.signInFrom(testRemote)
	body := `{"model_id":"` + testModelID + `","recipe_id":"` + testRecipeID + `"}`

	plan := h.serve(request(http.MethodPost, "/api/v1/prep/plan", withBearer(network), withRemote(testRemote), withTLS(), withJSON(body)))
	wantStatus(t, plan, http.StatusOK)
	start := h.serve(request(http.MethodPost, "/api/v1/prep/jobs", withBearer(network), withRemote(testRemote), withTLS(), withJSON(body)))
	wantStatus(t, start, http.StatusAccepted)
	cancel := h.serve(request(http.MethodPost, "/api/v1/prep/jobs/"+testJobID+"/cancel", withBearer(network), withRemote(testRemote), withTLS()))
	wantStatus(t, cancel, http.StatusOK)

	want := strings.Join([]string{"plan " + testModelID + " " + testRecipeID, "start " + testModelID + " " + testRecipeID, "cancel " + testJobID}, "|")
	if strings.Join(stub.calls, "|") != want {
		t.Errorf("calls = %q, want %q", stub.calls, want)
	}
}

// fakeConversionParts are the dependencies of a real prep service in a test.
// Each one reports a library and a machine that let a start reach the fleet check.
type fakeConversionParts struct{}

func (fakeConversionParts) List(context.Context) ([]prep.Source, error) { return nil, nil }

func (fakeConversionParts) Get(context.Context, string) (prep.Source, error) {
	return prep.Source{}, prep.ErrSourceNotFound
}

func (fakeConversionParts) Basalt(context.Context) (prep.Engine, error) {
	return prep.Engine{Version: "0.10.0", Root: "x", Python: "x", Healthy: true, Default: true}, nil
}

func (fakeConversionParts) State(string, prep.Engine) string { return apitypes.PrepConverterReady }

func (fakeConversionParts) Ensure(context.Context, string, prep.Engine, func(done, total int64)) (prep.Converter, error) {
	return prep.Converter{}, errors.New("not used")
}

func (fakeConversionParts) Start(context.Context, proc.Spec) (proc.Identity, error) {
	return proc.Identity{}, errors.New("not used")
}

func (fakeConversionParts) Wait(context.Context, proc.Identity) (int, bool, error) {
	return 0, false, errors.New("not used")
}

func (fakeConversionParts) Stop(context.Context, proc.Identity, proc.StopOptions) error { return nil }

func (fakeConversionParts) Alive(proc.Identity) bool { return false }

// busyFleet reports one instance that may run.
type busyFleet struct{}

func (busyFleet) Busy() int { return 1 }

// freeMemory reports no free RAM figure, so the RAM check gives a notice only.
type freeMemory struct{}

func (freeMemory) AvailableRAM() (int64, bool) { return 0, false }

// TestPrepStartRefusesWhileAModelIsLoaded runs the real service with a fleet
// that holds an instance. A start is refused with prep_model_loaded and the
// count of instances, and nothing starts.
func TestPrepStartRefusesWhileAModelIsLoaded(t *testing.T) {
	parts := fakeConversionParts{}
	// The start checks that the model file can be read. The file is empty and
	// is never converted.
	file := filepath.Join(t.TempDir(), "example.gguf")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	svc, err := prep.New(prep.Options{
		Layout:     config.Layout{Home: t.TempDir()},
		ModelsDir:  func() string { return t.TempDir() },
		Sources:    modelSources{parts, testSource(file)},
		Engines:    parts,
		Converters: parts,
		Procs:      parts,
		Fleet:      busyFleet{},
		Memory:     freeMemory{},
		FreeSpace:  func(string) (uint64, error) { return 1 << 40, nil },
	})
	if err != nil {
		t.Fatalf("prep.New: %v", err)
	}
	h := newHarness(t, func(o *Options) { o.Services.Prep = svc })
	rec := h.serve(prepRequests(h)[3])
	info := wantError(t, rec, http.StatusConflict, apitypes.CodePrepModelLoaded)
	if fmt.Sprint(info.Detail["instances"]) != "1" {
		t.Errorf("detail = %v, want the instance count 1", info.Detail)
	}
}

// modelSources lists one GGUF model of the library, with the architecture of
// its recipe.
type modelSources struct {
	fakeConversionParts
	src prep.Source
}

func (m modelSources) List(context.Context) ([]prep.Source, error) {
	return []prep.Source{m.src}, nil
}

func (m modelSources) Get(_ context.Context, id string) (prep.Source, error) {
	if id != testModelID {
		return prep.Source{}, prep.ErrSourceNotFound
	}
	return m.src, nil
}

// testSource is an invented model of the library that lives at path.
func testSource(path string) prep.Source {
	return prep.Source{
		ModelID:      testModelID,
		Title:        "Example model",
		Kind:         prep.SourceGGUF,
		Path:         path,
		Files:        []string{path},
		Bytes:        1 << 30,
		Architecture: "deepseek41",
		Stamp:        "1:1:0",
	}
}

// zeroFleet reports no instance that may run.
type zeroFleet struct{}

func (zeroFleet) Busy() int { return 0 }

// blockingParts reports a ready converter whose download waits until the job
// ends, so a job runs while the test makes a second start.
type blockingParts struct{ fakeConversionParts }

func (blockingParts) Ensure(ctx context.Context, _ string, _ prep.Engine, _ func(done, total int64)) (prep.Converter, error) {
	<-ctx.Done()
	return prep.Converter{}, ctx.Err()
}

// TestTwoPrepStartsAtOnce: two starts of a conversion that arrive together
// give one 202 and one 409 with prep_job_running. The job that started runs
// until the service closes.
func TestTwoPrepStartsAtOnce(t *testing.T) {
	parts := fakeConversionParts{}
	file := filepath.Join(t.TempDir(), "example.gguf")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	svc, err := prep.New(prep.Options{
		Layout:     config.Layout{Home: t.TempDir()},
		ModelsDir:  func() string { return t.TempDir() },
		Sources:    modelSources{parts, testSource(file)},
		Engines:    parts,
		Converters: blockingParts{parts},
		Procs:      parts,
		Fleet:      zeroFleet{},
		Memory:     freeMemory{},
		FreeSpace:  func(string) (uint64, error) { return 1 << 40, nil },
	})
	if err != nil {
		t.Fatalf("prep.New: %v", err)
	}
	h := newHarness(t, func(o *Options) { o.Services.Prep = svc })

	first, second := prepRequests(h)[3], prepRequests(h)[3]
	start := make(chan struct{})
	answers := make(chan *httptest.ResponseRecorder, 2)
	for _, req := range []*http.Request{first, second} {
		go func() {
			<-start
			answers <- h.serve(req)
		}()
	}
	close(start)
	var got []int
	refused := 0
	for range 2 {
		rec := <-answers
		got = append(got, rec.Code)
		if rec.Code == http.StatusConflict && strings.Contains(rec.Body.String(), apitypes.CodePrepJobRunning) {
			refused++
		}
	}
	slices.Sort(got)
	if len(got) != 2 || got[0] != http.StatusAccepted || got[1] != http.StatusConflict || refused != 1 {
		t.Errorf("answers = %v with %d refusals of prep_job_running, want one 202 and one 409 with prep_job_running", got, refused)
	}

	stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := svc.Close(stopCtx); err != nil {
		t.Errorf("Close: %v", err)
	}
}

// TestPrepRoutesNameTheUnreadFile: while the prep state cannot be read, each of
// the four prep reads answers 503 state_unreadable with the name of the file.
// A start is not among them: its own answer is tested with the start routes.
func TestPrepRoutesNameTheUnreadFile(t *testing.T) {
	stub := &stubPrep{err: &store.NotReadError{File: `state\prep.json`, Err: errors.New("held by another program")}}
	h := newHarness(t, func(o *Options) { o.Services.Prep = stub })
	requests := prepRequests(h)
	for _, i := range []int{0, 1, 2, 4} {
		rec := h.serve(requests[i])
		info := wantError(t, rec, http.StatusServiceUnavailable, apitypes.CodeStateUnreadable)
		if info.Message == "" || !strings.Contains(rec.Body.String(), `"file":"state\\prep.json"`) {
			t.Errorf("route %d: body = %s, want the file in the detail", i, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "held by another program") {
			t.Errorf("route %d: body = %s, want no cause of the file", i, rec.Body.String())
		}
	}
}
