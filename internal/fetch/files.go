package fetch

import (
	"errors"
	"io/fs"
	"os"
	"time"
)

// heldWait is how long a rename or a delete is tried again while another
// program holds the file. The last wait can pass it by a little.
const heldWait = time.Second

// retryHeld runs op until it succeeds, fails for another reason than a held
// file, or the waits add up to heldWait. On Windows a virus scanner or an
// indexer holds a new file for a moment, and a download is a new file.
//
// The rule is the one that internal/store applies to its own rename. That
// package does not export it.
func retryHeld(op func() error) error {
	return retryHeldWith(heldByAnotherProgram, time.Sleep, op)
}

func retryHeldWith(held func(error) bool, sleep func(time.Duration), op func() error) error {
	const firstWait, longestWait = 10 * time.Millisecond, 160 * time.Millisecond
	wait := firstWait
	var waited time.Duration
	for {
		err := op()
		if err == nil || !held(err) || waited >= heldWait {
			return err
		}
		sleep(wait)
		waited += wait
		if wait < longestWait {
			wait *= 2
		}
	}
}

// renameOver renames oldpath to newpath and replaces a file that is there.
func renameOver(oldpath, newpath string) error {
	return retryHeld(func() error { return os.Rename(oldpath, newpath) })
}

// removeFile deletes a file. A file that does not exist is not an error.
func removeFile(path string) error {
	err := retryHeld(func() error { return os.Remove(path) })
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// removeTree deletes a folder and everything in it.
func removeTree(path string) error {
	return retryHeld(func() error { return os.RemoveAll(path) })
}
