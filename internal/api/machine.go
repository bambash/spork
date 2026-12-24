package api

import (
	"context"
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
)

// Machine is what the API asks of the machine reader.
type Machine interface {
	// Read reads the profile of the machine. It fails only when ctx ends: a
	// part that cannot be read is missing from the profile, with its reason.
	Read(ctx context.Context) (apitypes.MachineProfile, error)
}

// handleMachine answers with the profile of the machine. Each call reads it
// again: the service keeps only the list of devices, for a read that the
// NVIDIA tool does not answer in time, and the free space of the disks changes
// all the time.
//
// The answer is 200 also when parts of the profile are missing. Each missing
// part has its reason in the profile. The read fails only when the caller
// gives up, and then nobody is left to read the answer.
func (s *Server) handleMachine(w http.ResponseWriter, r *http.Request) {
	machine := s.services.Machine
	if machine == nil {
		writeNotAvailable(w, "machine")
		return
	}
	profile, err := machine.Read(r.Context())
	if err != nil {
		writeFailure(w, err, "Spork could not read the profile of this machine.")
		return
	}
	WriteJSON(w, http.StatusOK, profile)
}
