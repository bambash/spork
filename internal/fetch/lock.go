package fetch

import (
	"errors"
	"fmt"

	"github.com/bambash/spork/internal/winsys"
)

// lockAcross takes the lock of the file at path across processes. running
// is the error when another holder has it. The returned function releases
// the lock and removes the file. A file that stays behind blocks nothing,
// so its error is logged only.
func (c *Client) lockAcross(path string, running error) (unlock func(), err error) {
	release, err := winsys.LockTransientFile(path)
	if errors.Is(err, winsys.ErrLockHeld) {
		return nil, running
	}
	if err != nil {
		return nil, fmt.Errorf("lock the destination: %w", err)
	}
	return func() {
		if err := release(); err != nil {
			c.log.Warn("fetch: a lock file stays behind", "error", err)
		}
	}, nil
}
