package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Layout gives the path of every file and folder that Spork keeps under its
// home directory. It is the only place that knows those names.
type Layout struct {
	// Home is the home directory, as ResolveHome returns it.
	Home string
}

// ConfigFile is the file that holds the user's settings.
func (l Layout) ConfigFile() string { return filepath.Join(l.Home, "config.toml") }

// RunDir holds the files of what runs now: the files that describe the
// running daemon, and the files of the engine starts. It is the place for a
// file that holds a secret.
func (l Layout) RunDir() string { return filepath.Join(l.Home, "run") }

// InstancesDir holds one folder for each engine start, named by the ID of
// the instance. The folder holds the files of that start, such as the key
// file of the engine and a rendered config.
func (l Layout) InstancesDir() string { return filepath.Join(l.RunDir(), "instances") }

// DaemonFile holds the process ID, the ports and the start time of the
// running daemon.
func (l Layout) DaemonFile() string { return filepath.Join(l.RunDir(), "daemon.json") }

// DaemonLock is the file that the one running daemon holds locked.
func (l Layout) DaemonLock() string { return filepath.Join(l.RunDir(), "daemon.lock") }

// AdminTokenFile holds the token of the admin API.
func (l Layout) AdminTokenFile() string { return filepath.Join(l.RunDir(), "admin.token") }

// SessionsFile holds the sessions of the workbench, as digests of their
// tokens.
func (l Layout) SessionsFile() string { return filepath.Join(l.RunDir(), "sessions.json") }

// WorkbenchPasswordFile holds the workbench password as a salted hash, when
// one is set. It has the access rules of the admin token file.
func (l Layout) WorkbenchPasswordFile() string { return filepath.Join(l.RunDir(), "password.json") }

// CAFile is the certificate of the certificate authority of Spork.
func (l Layout) CAFile() string { return filepath.Join(l.RunDir(), "ca.pem") }

// CAKeyFile is the key of the certificate authority. Only the owner reads it.
func (l Layout) CAKeyFile() string { return filepath.Join(l.RunDir(), "ca.key") }

// WorkbenchCertFile is the certificate that the workbench sends to other
// devices, followed by the certificate of the authority.
func (l Layout) WorkbenchCertFile() string { return filepath.Join(l.RunDir(), "workbench.pem") }

// WorkbenchKeyFile is the key of the workbench certificate. Only the owner
// reads it.
func (l Layout) WorkbenchKeyFile() string { return filepath.Join(l.RunDir(), "workbench.key") }

// StateDir holds the JSON state files: fleet, installations, jobs and the
// Doctor journal.
func (l Layout) StateDir() string { return filepath.Join(l.Home, "state") }

// RecipesDir holds the launch settings, one file for each model.
func (l Layout) RecipesDir() string { return filepath.Join(l.Home, "recipes") }

// EnginesDir holds the engine installs that Spork manages.
func (l Layout) EnginesDir() string { return filepath.Join(l.Home, "engines") }

// ToolsDir holds the tools that Spork manages for the engines.
func (l Layout) ToolsDir() string { return filepath.Join(l.Home, "tools") }

// LogsDir holds the daemon log, the engine logs and the job logs.
func (l Layout) LogsDir() string { return filepath.Join(l.Home, "logs") }

// CacheDir holds data that Spork can fetch again: release feeds, the catalog
// and model cards.
func (l Layout) CacheDir() string { return filepath.Join(l.Home, "cache") }

// HistoryDir holds the request log and the usage history.
func (l Layout) HistoryDir() string { return filepath.Join(l.Home, "history") }

// ChatsDir holds one file for each conversation of the workbench Chat.
func (l Layout) ChatsDir() string { return filepath.Join(l.HistoryDir(), "chats") }

// Ensure creates the home directory and every folder under it that does not
// exist yet, with mode 0700. It leaves a folder that exists as it is, with
// one exception on Windows, below.
//
// Windows has no folder modes: a new folder gets the access rules of its
// parent. Ensure therefore sets access lists there. After Ensure, the run
// folder, which holds the admin token, admits the owner only (the current
// user, the system account and the administrators group) and passes that on to
// what is inside it. Ensure refuses a run folder that is a link of any kind,
// that another account owns, or that holds an entry that another account can
// open. It never changes the list of a folder that it refuses. When the run
// folder exists and only its list is too wide, Ensure sets the list. The home
// folder gets the same access list when Ensure creates it and it is not under
// the user's profile, which admits the owner only already. A home folder that
// exists is never changed, whatever its rules are. On a volume that keeps no
// access lists Ensure refuses the home: nothing there can be private.
//
// Spork runs programs from the home, engines and tools folders as the user, so
// Ensure refuses any of them that another account can change, by the rule of
// CheckHomeAccess. It checks before it makes anything inside the home, and it
// never changes the list or the mode of a folder that it refuses. A folder that
// other accounts can only read passes, and so does a folder whose rules cannot
// be read. Such a refusal is a Problem with the code CodeHomeOpen.
//
// Ensure refuses a Home that is not a full path, because the folders would
// land in the working directory of the process. That error is a Problem with
// the code CodeHomeNotResolved. A folder that cannot be created is a Problem
// with the code CodeHomeUnwritable. A run folder that cannot be made owner
// only, or that sits on a volume with no access lists, is a Problem with the
// code CodeHomeUnprotected.
func (l Layout) Ensure() error { return l.ensure(systemFolderOps()) }

// EnsureState makes the home folder and its state folder, and nothing else.
// It does not refuse an open home. The undo journal of Doctor needs that: the
// fix that makes an open home private records the old rights before it
// changes them. Use Ensure for everything else.
func (l Layout) EnsureState() error { return l.ensureState(systemFolderOps()) }

// ensureState is EnsureState with the steps of the system given.
func (l Layout) ensureState(ops folderOps) error {
	if err := l.checkFullPath(); err != nil {
		return err
	}
	if err := l.makeHome(ops); err != nil {
		var p Problem
		if errors.As(err, &p) {
			return err
		}
		return uncreatable(l.Home, err)
	}
	if err := ops.mkdirAll(l.StateDir(), 0o700); err != nil {
		return uncreatable(l.StateDir(), err)
	}
	return nil
}

// checkFullPath returns the Problem of a home that is not a full path.
func (l Layout) checkFullPath() error {
	if filepath.IsAbs(l.Home) {
		return nil
	}
	return Problem{
		Code:    CodeHomeNotResolved,
		Message: fmt.Sprintf("The home directory %s is not a full path, so Spork cannot create its folders. Give the folder with its drive or its root.", quote(l.Home)),
	}
}

func (l Layout) ensure(ops folderOps) error {
	if err := l.checkFullPath(); err != nil {
		return err
	}
	if err := l.makeHome(ops); err != nil {
		var p Problem
		if errors.As(err, &p) {
			return err
		}
		return uncreatable(l.Home, err)
	}
	if err := l.refuseOpen(ops); err != nil {
		return err
	}
	if err := l.makeRun(ops); err != nil {
		var p Problem
		if errors.As(err, &p) {
			return err
		}
		return uncreatable(l.RunDir(), err)
	}
	dirs := []string{
		l.StateDir(),
		l.RecipesDir(),
		l.EnginesDir(),
		l.ToolsDir(),
		l.LogsDir(),
		l.CacheDir(),
		l.HistoryDir(),
	}
	for _, dir := range dirs {
		if err := ops.mkdirAll(dir, 0o700); err != nil {
			return uncreatable(dir, err)
		}
	}
	return nil
}

// uncreatable is the error of Ensure for a folder that cannot be created.
func uncreatable(dir string, cause error) error {
	reason := systemReason(cause) + "."
	// The system names the part of the path that failed.
	var pathErr *fs.PathError
	fileInTheWay := false
	if errors.As(cause, &pathErr) {
		info, err := os.Stat(pathErr.Path)
		fileInTheWay = err == nil && !info.IsDir()
	}
	switch {
	case fileInTheWay:
		// The words of the system do not say that a file has the name. On
		// Windows they say that the path cannot be found.
		what := "a file has that name"
		if pathErr.Path != dir {
			what = pathErr.Path + " is a file, not a folder"
		}
		reason = fmt.Sprintf("%s. Rename or move the file, or set %s to another folder.", what, EnvHome)
	case errors.Is(cause, fs.ErrPermission):
		reason += fmt.Sprintf(" Check that your account can create a folder there, or set %s to another folder.", EnvHome)
	}
	return Problem{
		Code:    CodeHomeUnwritable,
		Message: fmt.Sprintf("Spork cannot create the folder %s: %s", dir, reason),
	}.withCause(cause)
}
