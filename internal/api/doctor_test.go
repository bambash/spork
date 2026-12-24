package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/doctor"
)

// fakeDoctor is the Doctor service of the tests.
type fakeDoctor struct {
	report apitypes.DoctorReport
	err    error
	// fresh holds the fresh argument of each Report call.
	fresh []bool
	// fixID and token are the arguments of the last fix call.
	fixID, token string
	// called lists the fix calls in order.
	called []string
}

func (f *fakeDoctor) Report(_ context.Context, fresh bool) (apitypes.DoctorReport, error) {
	f.fresh = append(f.fresh, fresh)
	return f.report, f.err
}

func (f *fakeDoctor) Preview(_ context.Context, id string) (apitypes.DoctorFixPreview, error) {
	f.called = append(f.called, "preview")
	f.fixID = id
	return apitypes.DoctorFixPreview{Fix: apitypes.DoctorFix{ID: id}, Token: "example-token"}, f.err
}

func (f *fakeDoctor) Apply(_ context.Context, id, token string) (apitypes.DoctorFixResult, error) {
	f.called = append(f.called, "apply")
	f.fixID, f.token = id, token
	return apitypes.DoctorFixResult{Fix: apitypes.DoctorFix{ID: id, Applied: true}}, f.err
}

func (f *fakeDoctor) Undo(_ context.Context, id string) (apitypes.DoctorFixResult, error) {
	f.called = append(f.called, "undo")
	f.fixID = id
	return apitypes.DoctorFixResult{Fix: apitypes.DoctorFix{ID: id}}, f.err
}

func doctorHarness(t *testing.T, service Doctor) *harness {
	t.Helper()
	return newHarness(t, func(o *Options) { o.Services.Doctor = service })
}

func TestDoctorAnswersTheLastReport(t *testing.T) {
	fake := &fakeDoctor{report: apitypes.DoctorReport{Grade: apitypes.DoctorGradeB, GradeReason: "1 check needs a look.",
		Deductions: []string{"example-warn"}, Groups: []apitypes.DoctorGroup{}}}
	h := doctorHarness(t, fake)
	rec := h.serve(request(http.MethodGet, "/api/v1/doctor", withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	got := decode[apitypes.DoctorReport](t, rec)
	if got.Grade != apitypes.DoctorGradeB || got.GradeReason != fake.report.GradeReason {
		t.Errorf("report = %+v, want the fake report", got)
	}
	rec = h.serve(request(http.MethodGet, "/api/v1/doctor?fresh=true", withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	if len(fake.fresh) != 2 || fake.fresh[0] || !fake.fresh[1] {
		t.Errorf("fresh arguments = %v, want [false true]", fake.fresh)
	}
}

func TestDoctorFreshMustBeABool(t *testing.T) {
	fake := &fakeDoctor{}
	h := doctorHarness(t, fake)
	rec := h.serve(request(http.MethodGet, "/api/v1/doctor?fresh=maybe", withBearer(h.token)))
	wantError(t, rec, http.StatusBadRequest, apitypes.CodeInvalidRequest)
	if len(fake.fresh) != 0 {
		t.Errorf("the doctor ran %d times, want none", len(fake.fresh))
	}
}

func TestDoctorWithoutTheServiceIsNotAvailable(t *testing.T) {
	h := newHarness(t)
	for _, build := range []func(...func(*http.Request)) *http.Request{
		func(c ...func(*http.Request)) *http.Request { return request(http.MethodGet, "/api/v1/doctor", c...) },
		func(c ...func(*http.Request)) *http.Request {
			return request(http.MethodPost, "/api/v1/doctor/fixes/example-fix/preview", c...)
		},
		func(c ...func(*http.Request)) *http.Request {
			return request(http.MethodPost, "/api/v1/doctor/fixes/example-fix/apply", append(c, withJSON(`{"token":"x"}`))...)
		},
		func(c ...func(*http.Request)) *http.Request {
			return request(http.MethodPost, "/api/v1/doctor/fixes/example-fix/undo", c...)
		},
	} {
		rec := h.serve(build(withBearer(h.token)))
		got := wantError(t, rec, http.StatusServiceUnavailable, apitypes.CodeNotAvailable)
		if got.Detail["feature"] != "doctor" {
			t.Errorf("detail = %v, want the feature doctor", got.Detail)
		}
	}
}

func TestDoctorApplyPassesTheToken(t *testing.T) {
	fake := &fakeDoctor{}
	h := doctorHarness(t, fake)
	rec := h.serve(request(http.MethodPost, "/api/v1/doctor/fixes/example-fix/apply",
		withBearer(h.token), withJSON(`{"token":"example-token"}`)))
	wantStatus(t, rec, http.StatusOK)
	if fake.fixID != "example-fix" || fake.token != "example-token" {
		t.Errorf("apply got fix %q, token %q, want example-fix and example-token", fake.fixID, fake.token)
	}
	if got := decode[apitypes.DoctorFixResult](t, rec); !got.Fix.Applied {
		t.Errorf("result = %+v, want the fix applied", got)
	}
}

func TestDoctorErrorsKeepTheirCodes(t *testing.T) {
	tests := []struct {
		code   string
		status int
		route  string
	}{
		{apitypes.CodeFixTokenInvalid, http.StatusBadRequest, "apply"},
		{apitypes.CodeFixNotFound, http.StatusNotFound, "apply"},
		{apitypes.CodeFixRefused, http.StatusConflict, "apply"},
		{apitypes.CodeFixNotApplied, http.StatusConflict, "undo"},
	}
	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			fake := &fakeDoctor{err: &doctor.Error{Code: tt.code, Message: "Example message."}}
			h := doctorHarness(t, fake)
			var rec *httptest.ResponseRecorder
			if tt.route == "undo" {
				rec = h.serve(request(http.MethodPost, "/api/v1/doctor/fixes/example-fix/undo", withBearer(h.token)))
			} else {
				rec = h.serve(request(http.MethodPost, "/api/v1/doctor/fixes/example-fix/apply",
					withBearer(h.token), withJSON(`{"token":"x"}`)))
			}
			wantError(t, rec, tt.status, tt.code)
		})
	}

	fake := &fakeDoctor{err: errors.New("Example failure")}
	h := doctorHarness(t, fake)
	rec := h.serve(request(http.MethodGet, "/api/v1/doctor", withBearer(h.token)))
	wantError(t, rec, http.StatusInternalServerError, apitypes.CodeInternalError)
	if body := rec.Body.String(); strings.Contains(body, "Example failure") {
		t.Errorf("the body %q holds the cause of the failure", body)
	}
}

// TestDoctorStatusAnswersAnUnknownCheckAsNotFound tests the check code on
// doctorStatus. No route of the doctor answers it: the report runs every check,
// so no check ID is passed.
func TestDoctorStatusAnswersAnUnknownCheckAsNotFound(t *testing.T) {
	status, ok := doctorStatus(apitypes.CodeCheckNotFound)
	if !ok || status != http.StatusNotFound {
		t.Errorf("doctorStatus(check_not_found) = %d, %t; want %d, true", status, ok, http.StatusNotFound)
	}
}

func TestDoctorNeedsASignIn(t *testing.T) {
	fake := &fakeDoctor{}
	h := doctorHarness(t, fake)
	wantError(t, h.serve(request(http.MethodGet, "/api/v1/doctor")), http.StatusUnauthorized, apitypes.CodeUnauthorized)
	if len(fake.fresh) != 0 {
		t.Errorf("the doctor ran without a sign-in")
	}
}

// TestANetworkSessionCannotPreviewApplyOrUndoAFix: a fix of Doctor changes a
// setting of Windows, so only this machine previews, applies or undoes one. A
// network session may read the report.
func TestANetworkSessionCannotPreviewApplyOrUndoAFix(t *testing.T) {
	m := newNetworkMachine()
	fake := &fakeDoctor{}
	h := newHarness(t, onEveryAddress(m), func(o *Options) { o.Services.Doctor = fake })
	network := h.signInFrom(testRemote)
	local := h.signInFrom("127.0.0.1:4000")

	routes := []struct{ method, path, body string }{
		{http.MethodPost, "/api/v1/doctor/fixes/example-fix/preview", ""},
		{http.MethodPost, "/api/v1/doctor/fixes/example-fix/apply", `{"token":"example-token"}`},
		{http.MethodPost, "/api/v1/doctor/fixes/example-fix/undo", ""},
	}
	for _, tt := range routes {
		rec := h.serveBelowTransport(requestWithBody(tt.method, tt.path, tt.body, withBearer(network), withRemote(testRemote)))
		wantError(t, rec, http.StatusForbidden, apitypes.CodeLocalSessionRequired)
	}
	if len(fake.called) != 0 {
		t.Errorf("the service got %v, want no call", fake.called)
	}
	get := h.serveBelowTransport(request(http.MethodGet, "/api/v1/doctor", withBearer(network), withRemote(testRemote)))
	wantStatus(t, get, http.StatusOK)

	for _, tt := range routes {
		wantSuccess(t, h.serveBelowTransport(requestWithBody(tt.method, tt.path, tt.body, withBearer(h.token), withHost(h.host))))
		wantSuccess(t, h.serveBelowTransport(requestWithBody(tt.method, tt.path, tt.body, withBearer(local), withRemote("127.0.0.1:4000"))))
	}
}
