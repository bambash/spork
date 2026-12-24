package client_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
)

// TestMachineCalls checks the method, the path, the decoded answer, a null
// sample, and a coded error of the vitals and the profile of the machine.
func TestMachineCalls(t *testing.T) {
	tests := []struct {
		name       string
		path       string
		status     int
		answer     string
		call       func(ctx context.Context, c *client.Client) error
		wantStatus int
		wantCode   string
	}{
		{
			name: "vitals with a sample", path: "/api/v1/vitals", status: http.StatusOK,
			answer: `{"sample":{"at":"2026-12-24T10:00:00Z","gpu":{"name":"Example GPU","memory_used_bytes":1024,"memory_total_bytes":4096},"memory":{"available_bytes":2048,"total_bytes":8192,"system":"linux"}}}`,
			call: func(ctx context.Context, c *client.Client) error {
				v, err := c.Vitals(ctx)
				if err == nil && (v.Sample == nil || v.Sample.GPU.MemoryUsedBytes == nil || *v.Sample.GPU.MemoryUsedBytes != 1024 ||
					v.Sample.Memory.System != apitypes.MemorySystemLinux) {
					t.Errorf("vitals = %+v", v)
				}
				return err
			},
		},
		{
			name: "vitals with a null sample", path: "/api/v1/vitals", status: http.StatusOK,
			answer: `{"sample":null}`,
			call: func(ctx context.Context, c *client.Client) error {
				v, err := c.Vitals(ctx)
				if err == nil && v.Sample != nil {
					t.Errorf("sample = %+v, want nil", v.Sample)
				}
				return err
			},
		},
		{
			name: "machine profile", path: "/api/v1/machine", status: http.StatusOK,
			answer: `{"os":"windows","architecture":"arm64","memory_kind":"unified"}`,
			call: func(ctx context.Context, c *client.Client) error {
				p, err := c.Machine(ctx)
				if err == nil && (p.OS != "windows" || p.MemoryKind != apitypes.MachineMemoryUnified) {
					t.Errorf("profile = %+v", p)
				}
				return err
			},
		},
		{
			name: "machine that is busy", path: "/api/v1/machine", status: http.StatusServiceUnavailable,
			answer: `{"error":{"code":"machine_busy","message":"The machine is busy."}}`,
			call: func(ctx context.Context, c *client.Client) error {
				_, err := c.Machine(ctx)
				return err
			},
			wantStatus: http.StatusServiceUnavailable, wantCode: "machine_busy",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotPath, gotMethod string
			s := startStub(t, func(w http.ResponseWriter, r *http.Request) {
				if answerPing(w, r) {
					return
				}
				gotPath, gotMethod = r.URL.EscapedPath(), r.Method
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.answer)
			})
			c := newClient(t, stubLayout(t, s.addr))
			err := tt.call(testContext(t), c)
			if gotMethod != http.MethodGet || gotPath != tt.path {
				t.Errorf("request = %s %s, want GET %s", gotMethod, gotPath, tt.path)
			}
			if tt.wantCode == "" {
				if err != nil {
					t.Fatalf("error = %v", err)
				}
				return
			}
			var ce *client.Error
			if !errors.As(err, &ce) || ce.Status != tt.wantStatus || ce.Code != tt.wantCode {
				t.Errorf("error = %v, want status %d and code %s", err, tt.wantStatus, tt.wantCode)
			}
		})
	}
}
