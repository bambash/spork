package daemon

import (
	"context"
	"path/filepath"

	"github.com/bambash/spork/internal/api"
	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fleet"
)

// copyUsers names the engine copies that the instances run.
// *fleet.Manager has this method.
type copyUsers interface {
	InUse() []fleet.Use
}

// engineCopyService changes the copies of the engines that Spork knows: the
// default copy, a check on demand, and the removal from Spork. It satisfies
// api.EngineCopies.
type engineCopyService struct {
	installs *foundInstalls
	folders  *engineFolderSettings
	users    copyUsers
	// jobs lists the install jobs. buildInstaller sets it once the installer
	// exists; nil in demo mode, where no job runs.
	jobs installJobs
}

// installJobs lists the install jobs of an engine. *enginemgr.Installer has
// this method.
type installJobs interface {
	Installs(ctx context.Context, engineID string) (apitypes.EngineInstallList, error)
}

var _ api.EngineCopies = (*engineCopyService)(nil)

// newEngineCopyService returns the service over the install source, the
// engine folder settings that save engines.dirs, and the fleet that names
// the copies in use.
func newEngineCopyService(installs *foundInstalls, folders *engineFolderSettings, users copyUsers) *engineCopyService {
	return &engineCopyService{installs: installs, folders: folders, users: users}
}

// SetDefault makes the copy the default copy of the engine.
func (s *engineCopyService) SetDefault(_ context.Context, engineID, id string) error {
	return s.installs.setDefault(engine.ID(engineID), id)
}

// Check probes the copy again and returns its new record.
func (s *engineCopyService) Check(ctx context.Context, engineID, id string) (apitypes.EngineInstallation, error) {
	r, isDefault, err := s.installs.check(ctx, engine.ID(engineID), id)
	if err != nil {
		return apitypes.EngineInstallation{}, err
	}
	return installationEntry(r, isDefault), nil
}

// Remove takes the copy out of Spork. It deletes the folder of a copy that Spork
// installed only, and refuses a copy into whose folder an install still runs.
func (s *engineCopyService) Remove(ctx context.Context, engineID, id string) error {
	return s.folders.removeCopy(ctx, engine.ID(engineID), id, s.users.InUse, func(id engine.ID, dir string) bool {
		return s.installRunsInto(ctx, id, dir)
	})
}

// installRunsInto reports whether an install job of the engine that has not
// ended writes into dir. The job's version folder is the folder of the copy
// it installs, so the job names the folder by its version. A list that fails
// means the engine has no channel, so no job runs for it.
func (s *engineCopyService) installRunsInto(ctx context.Context, id engine.ID, dir string) bool {
	if s.jobs == nil {
		return false
	}
	list, err := s.jobs.Installs(ctx, string(id))
	if err != nil {
		return false
	}
	for _, j := range list.Installs {
		if j.State != apitypes.EngineInstallRunning || j.Version == "" {
			continue
		}
		if sameFolder(filepath.Join(s.folders.layout.EnginesDir(), string(id), j.Version), filepath.Clean(dir)) {
			return true
		}
	}
	return false
}
