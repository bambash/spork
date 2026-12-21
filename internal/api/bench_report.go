package api

import (
	"context"
	"fmt"
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/bench"
)

// handleBenchReport writes a device report of the saved runs that the request
// names, and of the machine. It changes nothing, and it sends nothing out of
// the machine: the answer is the text, and the address of the form.
func (s *Server) handleBenchReport(w http.ResponseWriter, r *http.Request) {
	service := s.services.Bench
	if service == nil {
		writeNotAvailable(w, benchFeature)
		return
	}
	var in apitypes.BenchReportRequest
	if !DecodeJSON(w, r, &in) {
		return
	}
	ids := uniqueIDs(in.Runs)
	if len(ids) > bench.MaxReportRuns {
		WriteError(w, http.StatusBadRequest, apitypes.CodeBenchReportTooMany,
			fmt.Sprintf("A device report holds at most %d benchmarks. Pick fewer.", bench.MaxReportRuns))
		return
	}

	ctx := r.Context()
	runs := make([]bench.ReportRun, 0, len(ids))
	for _, id := range ids {
		run, err := service.Get(ctx, id)
		if err != nil {
			writeBenchError(w, err, "Spork could not read the benchmark.")
			return
		}
		if run.State != apitypes.BenchDone {
			WriteError(w, http.StatusConflict, apitypes.CodeBenchNotDone,
				"The benchmark "+id+" did not finish, so a device report cannot hold it. Pick a finished benchmark.")
			return
		}
		runs = append(runs, bench.ReportRun{Run: run})
	}
	s.fillLoadSeconds(runs)

	input := bench.ReportInput{
		Now:     s.now(),
		Version: s.version,
		Runs:    runs,
		Private: s.privateWords(),
	}
	input.Profile = s.reportProfile(ctx)
	input.Engines = s.reportEngines(ctx)
	input.Doctor = s.reportDoctor(ctx)
	WriteJSON(w, http.StatusOK, bench.RenderReport(input))
}

// uniqueIDs returns the IDs in their order, each one once.
func uniqueIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// fillLoadSeconds sets the load time of each run from the instance that the
// fleet still lists. A run whose instance is no longer listed keeps nil. The
// report prefers the load time stored with the run.
func (s *Server) fillLoadSeconds(runs []bench.ReportRun) {
	if s.services.Fleet == nil {
		return
	}
	loads := make(map[string]*float64)
	for _, inst := range s.services.Fleet.List() {
		loads[inst.ID] = inst.LoadSeconds
	}
	for i := range runs {
		if load, ok := loads[runs[i].Run.Target.InstanceID]; ok {
			runs[i].LoadSeconds = load
		}
	}
}

// reportProfile reads the profile of the machine for a report. A failed read
// leaves the part out, and the report says so.
func (s *Server) reportProfile(ctx context.Context) *apitypes.MachineProfile {
	if s.services.Machine == nil {
		return nil
	}
	profile, err := s.services.Machine.Read(ctx)
	if err != nil {
		s.log.Debug("the device report left out a part", "part", "machine", "error", err)
		return nil
	}
	return &profile
}

// reportEngines reads the engines for a report. A failed read leaves the part
// out, and the report says so.
func (s *Server) reportEngines(ctx context.Context) *apitypes.EnginesResponse {
	if s.services.Engines == nil {
		return nil
	}
	engines, err := s.services.Engines.Engines(ctx)
	if err != nil {
		s.log.Debug("the device report left out a part", "part", "engines", "error", err)
		return nil
	}
	return &engines
}

// reportDoctor reads the last Doctor report for a report, and runs the checks
// when there is none. A failed run leaves the part out, and the report says so.
func (s *Server) reportDoctor(ctx context.Context) *apitypes.DoctorReport {
	if s.services.Doctor == nil {
		return nil
	}
	report, err := s.services.Doctor.Report(ctx, false)
	if err != nil {
		s.log.Debug("the device report left out a part", "part", "doctor", "error", err)
		return nil
	}
	return &report
}
