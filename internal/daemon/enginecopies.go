package daemon

import (
	"context"

	"spork/internal/api"
	"spork/internal/api/apitypes"
	"spork/internal/engine"
	"spork/internal/fleet"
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

// Remove takes the copy out of Spork. It deletes no file.
func (s *engineCopyService) Remove(ctx context.Context, engineID, id string) error {
	return s.folders.removeCopy(ctx, engine.ID(engineID), id, s.users.InUse)
}
