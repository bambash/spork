package enginemgr

import (
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

// totalHits returns the number of requests that the release server got.
func (fx *fixture) totalHits() int {
	fx.mu.Lock()
	defer fx.mu.Unlock()
	n := 0
	for _, c := range fx.hits {
		n += c
	}
	return n
}

// TestInstallNamesTheRepositoryInEffect: an install that names another
// repository than the one in effect is refused with repository_changed before
// anything is fetched, and no job starts. The same name, or no name, starts the
// job.
func TestInstallNamesTheRepositoryInEffect(t *testing.T) {
	repoInEffect := func(t *testing.T, fx *fixture) string {
		t.Helper()
		out, err := fx.installer().Releases(t.Context(), "basalt", false)
		if err != nil {
			t.Fatal(err)
		}
		if out.Repository == "" {
			t.Fatal("the repository in effect is empty")
		}
		return out.Repository
	}

	t.Run("another repository is refused", func(t *testing.T) {
		fx := newFixture(t)
		in := fx.installer()
		repoInEffect(t, fx)
		before := fx.totalHits()
		_, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{
			Version: testVersion, Repository: "example-owner/example-fork",
		})
		refusedWith(t, err, apitypes.CodeEngineRepositoryChanged)
		if n := fx.totalHits(); n != before {
			t.Errorf("the release server got %d requests for the refusal, want none", n-before)
		}
		if list, _ := in.Installs(t.Context(), "basalt"); len(list.Installs) != 0 {
			t.Errorf("the installs hold %d jobs, want none", len(list.Installs))
		}
		fx.assertNothingLeft()
	})

	t.Run("the same repository starts the job", func(t *testing.T) {
		fx := newFixture(t)
		name := repoInEffect(t, fx)
		job, err := fx.installer().Install(t.Context(), "basalt", apitypes.EngineInstallRequest{
			Version: testVersion, Repository: name,
		})
		if err != nil {
			t.Fatal(err)
		}
		if job.State != apitypes.EngineInstallRunning {
			t.Errorf("state = %s, want running", job.State)
		}
		if end := fx.wait(); end.State != apitypes.EngineInstallDone {
			t.Errorf("state = %s, step %s, code %s: %s", end.State, end.FailedStep, end.Code, end.Message)
		}
	})

	t.Run("an absent repository starts the job", func(t *testing.T) {
		fx := newFixture(t)
		repoInEffect(t, fx)
		job, err := fx.installer().Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion})
		if err != nil {
			t.Fatal(err)
		}
		if job.State != apitypes.EngineInstallRunning {
			t.Errorf("state = %s, want running", job.State)
		}
		if end := fx.wait(); end.State != apitypes.EngineInstallDone {
			t.Errorf("state = %s, step %s, code %s: %s", end.State, end.FailedStep, end.Code, end.Message)
		}
	})
}
