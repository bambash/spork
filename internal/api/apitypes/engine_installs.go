package apitypes

import "time"

// The topics of the engine installs.
const (
	// TopicEngineInstall is the topic of the event that an install job sends
	// when it changes: a step starts or ends, the download moves (at most
	// twice a second), or the log tail changes. Its data is an EngineInstall.
	TopicEngineInstall = "engine.install"
	// TopicEngineInstallFinished is the topic of the last event of a job,
	// when it is done, failed or cancelled. Its data is the EngineInstall. It
	// holds what a follower needs without another call: the engine, the
	// version, the version of the default copy before the job, whether the
	// new copy became the default, whether an instance still runs on the
	// older copy, and on a failure the step and the code.
	TopicEngineInstallFinished = "engine.install.finished"
)

// EngineRelease is one release of the channel of an engine.
type EngineRelease struct {
	// Version is the tag without its leading "v", such as "0.10.0".
	Version string `json:"version"`
	// Tag is the tag of the release, such as "v0.10.0".
	Tag string `json:"tag"`
	// PublishedAt is when the release was published, or null when the feed
	// gave no time.
	PublishedAt *time.Time `json:"published_at" tstype:"string /* RFC 3339 */ | null,required"`
	// Prerelease is true when the publisher marked the release as one, or
	// when its version has a suffix such as "-rc.1".
	Prerelease bool `json:"prerelease"`
	// Notes are the release notes in Markdown as the publisher wrote them:
	// text from the internet. The workbench draws them without HTML and
	// without links that open.
	Notes string `json:"notes"`
	// NotesCut is true when Notes holds only the first 16 KiB of the notes.
	NotesCut bool `json:"notes_cut"`
	// Signed is true when the release has the signed manifest that an
	// install needs.
	Signed bool `json:"signed"`
	// ArchiveBytes is the size of the archive of this platform as the feed
	// states it, or 0 when the release has none.
	ArchiveBytes int64 `json:"archive_bytes"`
	// Checksum says how the SHA-256 of the archive of this release is checked:
	// one of the EngineChecksum values. signed_manifest: a file list that a key
	// which Spork pins has signed. publisher_manifest: a checksum file from the
	// publisher; an install must still find the archive in it, and it refuses
	// the install when it does not. forge_digest: the digest that the release
	// host reports for the file; the publisher signs nothing. Empty means that
	// Spork cannot install the release.
	Checksum string `json:"checksum"`
	// Installed is true when a copy that Spork knows has this version.
	Installed bool `json:"installed"`
	// Newer is true when the release is newer than the default copy by the
	// order of its repository. It is false when the engine has no default
	// copy, or when DefaultComparable of the answer is false.
	Newer bool `json:"newer"`
	// Verified is true when Spork checks the release with a key that it pins:
	// the release has its signed manifest and comes from the default
	// repository of the engine. An install from another repository can still
	// find a valid signature of that key; the job then counts it verified.
	Verified bool `json:"verified"`
	// Installable is true when Spork can install the release now.
	Installable bool `json:"installable"`
	// Blocked says why Installable is false: one of the EngineReleaseBlocked
	// values. It is empty when Installable is true.
	Blocked string `json:"blocked"`
}

// EngineReleases is the answer of GET /api/v1/engines/{engine}/releases.
// Without refresh=true the daemon answers from its cache of the release
// feed and sends no request. With refresh=true it asks the publisher.
type EngineReleases struct {
	// Engine is the ID of the engine.
	Engine string `json:"engine"`
	// Platform is the name of this system in the manifests of the engine,
	// such as "windows-arm64".
	Platform string `json:"platform"`
	// CheckedAt is when the publisher last gave or confirmed the list, or
	// null when Spork has not checked yet.
	CheckedAt *time.Time `json:"checked_at" tstype:"string /* RFC 3339 */ | null,required"`
	// CheckError says why the last check failed while the list of an earlier
	// check is shown. It is empty otherwise.
	CheckError string `json:"check_error"`
	// DefaultVersion is the version of the default copy, or empty.
	DefaultVersion string `json:"default_version"`
	// Repository is the repository that the list comes from, in its
	// canonical form, such as "jesdga95/basalt".
	Repository string `json:"repository"`
	// Trust is the trust state of Repository: one of the EngineRepo states.
	Trust string `json:"trust"`
	// DefaultComparable is true when the releases order against the default
	// copy: it came from Repository, or it is a copy that Spork did not
	// install and Repository is the default repository of the engine. When
	// it is false, no release is Newer and the daily check raises no notice.
	DefaultComparable bool `json:"default_comparable"`
	// Latest is the version of the newest release that is not a pre-release
	// and that Spork can install, now or once the repository is accepted. It
	// is empty when there is none.
	Latest string `json:"latest"`
	// CanInstall is false for a session that was made from another machine:
	// it cannot start or cancel an install.
	CanInstall bool `json:"can_install"`
	// LibrariesLicence is the address of the licence of the libraries that
	// an install of the engine can download on this system, such as NVIDIA's
	// cuBLAS for Basalt. The Engines tab of the Models page links it before an install starts.
	// It is absent when an install of the engine downloads no libraries.
	LibrariesLicence string `json:"libraries_licence,omitempty"`
	// Channel is the ID of the source that names Repository, such as "unsloth".
	// It is one of the ID values of EngineRepository.Channels. It is empty when
	// the engine lists no choices, or when Repository is not one of the listed
	// repositories. Empty is not an error: the page shows the repository and no
	// source name. For llama.cpp, an install from such a repository still uses
	// the source of its owner: unslothai is Unsloth, any other owner is upstream.
	Channel string `json:"channel"`
	// Install holds the facts that an install of the engine shows before it
	// starts. An engine with no facts has the zero value and an empty Hosts.
	Install EngineInstallFacts `json:"install"`
	// Releases are the releases, the latest publication first, at most 30.
	Releases []EngineRelease `json:"releases"`
}

// EngineInstallFacts are the facts of an install of an engine that the
// confirmation shows. They hold for every release of the engine.
type EngineInstallFacts struct {
	// Advanced marks an engine that the owner must choose on purpose.
	Advanced bool `json:"advanced"`
	// NeedsConfirm is true when an install needs the request to carry
	// confirm: true. The API refuses the install without it.
	NeedsConfirm bool `json:"needs_confirm"`
	// DownloadBytes is the download of the packages that an install takes
	// beyond the archive, as an estimate. It is 0 when the engine has none.
	DownloadBytes int64 `json:"download_bytes"`
	// DiskBytes is the space that the copy takes, as an estimate.
	DiskBytes int64 `json:"disk_bytes"`
	// Minutes is the time that the install takes, as an estimate.
	Minutes int `json:"minutes"`
	// Hosts are the host names that the install contacts, sorted. Spork sets
	// them: no text of the owner and no address with a path.
	Hosts []string `json:"hosts"`
	// UnpinnedPackages is true when the install gets packages that are
	// pinned by version and not by hash. The index of each package gives its
	// hash, and uv checks that hash.
	UnpinnedPackages bool `json:"unpinned_packages"`
}

// The values of EngineRelease.Blocked, checked in this order.
const (
	// EngineReleaseBlockedNoArchive: the release has no archive for this
	// platform.
	EngineReleaseBlockedNoArchive = "no_archive"
	// EngineReleaseBlockedNoChecksum: the release lacks a file that the
	// install checks the archive with, such as its manifest. Spork never
	// installs such a release.
	EngineReleaseBlockedNoChecksum = "no_checksum"
	// EngineReleaseBlockedNotAccepted: Spork cannot verify the release, and
	// the owner has not accepted its repository.
	EngineReleaseBlockedNotAccepted = "not_accepted"
)

// The sources of the checksum of a file of a release.
const (
	// EngineChecksumSigned: the checksum comes from a manifest that a key that
	// Spork pins signed.
	EngineChecksumSigned = "signed_manifest"
	// EngineChecksumPublisher: the checksum comes from a manifest of the
	// publisher. No key that Spork pins signed it.
	EngineChecksumPublisher = "publisher_manifest"
	// EngineChecksumForge: the checksum is the digest that the forge gives
	// for the file. It proves the download is complete, not who built it.
	EngineChecksumForge = "forge_digest"
)

// The trust states of the repository of an engine.
const (
	// EngineRepoVerified: Spork checks the releases of the repository with a
	// key that it pins. Today that is the default repository of Basalt.
	EngineRepoVerified = "verified"
	// EngineRepoAccepted: Spork cannot verify the releases, and the owner
	// accepted installs from this repository.
	EngineRepoAccepted = "accepted"
	// EngineRepoNotAccepted: Spork cannot verify the releases, and the owner
	// has not accepted the repository. Spork installs none of its releases
	// that are not verified.
	EngineRepoNotAccepted = "not_accepted"
)

// EngineRepository is the answer of GET and PUT
// /api/v1/engines/{engine}/repository.
type EngineRepository struct {
	// Engine is the ID of the engine.
	Engine string `json:"engine"`
	// Saved is engines.repos.<engine>.repo as the config file holds it.
	// Empty means the default repository. It is empty too when Problem is
	// set: a text that Spork cannot follow can hold a user name or a
	// password, and every session may read this answer.
	Saved string `json:"saved"`
	// Default is the default repository of the engine.
	Default string `json:"default"`
	// Effective is the repository that Spork follows now, in its canonical
	// form. It is empty when Problem is set.
	Effective string `json:"effective"`
	// URL is the address of the page of Effective, or empty.
	URL string `json:"url"`
	// Trust is one of the EngineRepo trust states.
	Trust string `json:"trust"`
	// HasChannel is false while Spork cannot install the engine: it then
	// reads no release of the repository.
	HasChannel bool `json:"has_channel"`
	// Problem says why Spork cannot use the saved repository, or is empty.
	// Spork reads no release of the engine until the owner corrects it.
	Problem string `json:"problem"`
	// CanChange is false for a session that was made from another machine.
	CanChange bool `json:"can_change"`
	// Channels are the sources that the engine can follow, the default source
	// first. The values are fixed by Spork: a repository that the owner typed
	// never becomes an ID. It is empty for an engine that has one source.
	Channels []EngineChannelChoice `json:"channels"`
}

// EngineChannelChoice is one source of an engine, such as the upstream
// releases or the Unsloth releases of llama.cpp.
type EngineChannelChoice struct {
	// ID names the source, such as "upstream" or "unsloth". Spork sets it.
	ID string `json:"id"`
	// Repository is the repository that the source follows, in its canonical
	// form, such as "owner/name". Saving it as the repository selects the source.
	Repository string `json:"repository"`
}

// EngineRepositoryRequest is the body of PUT
// /api/v1/engines/{engine}/repository. It replaces both parts of the
// setting.
type EngineRepositoryRequest struct {
	// Repo is the repository to follow: owner/name for GitHub, or
	// https://host/owner/name. Empty, or the default repository, means the
	// default repository.
	Repo string `json:"repo" openapi:"optional"`
	// Accept accepts installs that Spork cannot verify from Repo. False
	// withdraws an earlier acceptance.
	Accept bool `json:"accept" openapi:"optional"`
}

// EngineRepositoryFieldRepo is the field of a refusal of the repository
// route, in the detail "field".
const EngineRepositoryFieldRepo = "repo"

// EngineInstallRequest is the body of POST /api/v1/engines/{engine}/installs.
type EngineInstallRequest struct {
	// Version is the version to install, such as "0.10.0". Empty means the
	// newest release that is not a pre-release.
	Version string `json:"version" openapi:"optional"`
	// MakeDefault makes the new copy the default copy of its engine as the
	// last step of a job that ends well. It stops nothing: an instance that
	// runs on the older copy keeps running, and the next start uses the new
	// default. When the switch fails, the install still counts as done.
	MakeDefault bool `json:"make_default" openapi:"optional"`
	// Confirm says that the owner read what the install does and confirms it.
	// An engine whose EngineInstallFacts need a confirmation is refused
	// without it. An engine that needs none ignores it. Absent means false.
	Confirm bool `json:"confirm,omitempty"`
	// Repository is the repository that the page showed: the same text as
	// EngineReleases.Repository. The install starts only when the repository
	// in effect for the engine is this one; otherwise it is refused with
	// repository_changed, and nothing is fetched. Empty means absent. An
	// absent field skips the check, so a client that sends none (an older
	// workbench, a script, the CLI) installs from the repository in effect.
	Repository string `json:"repository,omitempty"`
}

// The states of an install job.
const (
	// EngineInstallRunning: the job runs. At most one job of an engine runs.
	EngineInstallRunning = "running"
	// EngineInstallDone: the copy passed the doctor of its engine and is
	// recorded.
	EngineInstallDone = "done"
	// EngineInstallFailed: a step failed. FailedStep and Code say which and
	// why. Spork removed what the job wrote.
	EngineInstallFailed = "failed"
	// EngineInstallCancelled: somebody cancelled the job, or the daemon
	// stopped. Spork removed what the job wrote.
	EngineInstallCancelled = "cancelled"
)

// The steps of an install job, in their order. The last one is there only
// when the request asked for it.
const (
	// EngineInstallStepRelease reads the manifest and its signature and
	// checks them.
	EngineInstallStepRelease = "release"
	// EngineInstallStepPreflight checks the free space and the driver.
	EngineInstallStepPreflight = "preflight"
	// EngineInstallStepDownload downloads the archive and checks its size
	// and SHA-256.
	EngineInstallStepDownload = "download"
	// EngineInstallStepUnpack unpacks the archive and checks its layout.
	EngineInstallStepUnpack = "unpack"
	// EngineInstallStepLibraries puts the libraries that the archive lacks
	// beside the program. A healthy copy lends them, or, when no copy has
	// them, Spork downloads the archive that it pins for the platform.
	EngineInstallStepLibraries = "libraries"
	// EngineInstallStepUV gets the pinned uv once.
	EngineInstallStepUV = "uv"
	// EngineInstallStepPlace moves the copy to its version folder.
	EngineInstallStepPlace = "place"
	// EngineInstallStepEnvironment makes the Python environment with
	// "uv sync --locked".
	EngineInstallStepEnvironment = "environment"
	// EngineInstallStepDoctor runs the doctor of the engine on the copy.
	EngineInstallStepDoctor = "doctor"
	// EngineInstallStepRegister records the copy and adds its folder to the
	// engine folders.
	EngineInstallStepRegister = "register"
	// EngineInstallStepMakeDefault makes the copy the default.
	EngineInstallStepMakeDefault = "make_default"
)

// The states of a step.
const (
	// EngineStepWaiting: the step has not started.
	EngineStepWaiting = "waiting"
	// EngineStepRunning: the step runs.
	EngineStepRunning = "running"
	// EngineStepDone: the step ended well.
	EngineStepDone = "done"
	// EngineStepFailed: the step failed or was cancelled.
	EngineStepFailed = "failed"
	// EngineStepSkipped: the engine does not need the step.
	EngineStepSkipped = "skipped"
)

// The codes of a failed or cancelled install job, in EngineInstall.Code.
const (
	InstallFailureCancelled          = "cancelled"
	InstallFailureReleaseNotFound    = "release_not_found"
	InstallFailureManifestUnreadable = "manifest_unreadable"
	InstallFailureSignatureBad       = "signature_bad"
	InstallFailureManifestMismatch   = "manifest_mismatch"
	InstallFailureManifestSchema     = "manifest_schema"
	InstallFailureNoAsset            = "no_asset_for_platform"
	InstallFailurePreflight          = "preflight_failed"
	InstallFailureNoSpace            = "no_space"
	InstallFailureDriverTooOld       = "driver_too_old"
	InstallFailureDownload           = "download_failed"
	InstallFailureSizeMismatch       = "size_mismatch"
	InstallFailureHashMismatch       = "hash_mismatch"
	InstallFailureUnpack             = "unpack_failed"
	InstallFailureArchiveRefused     = "archive_refused"
	InstallFailureLayoutWrong        = "layout_wrong"
	InstallFailureCublasNotFound     = "cublas_not_found"
	InstallFailureLibraryCopy        = "library_copy_failed"
	InstallFailureLibraryDownload    = "library_download_failed"
	InstallFailureUVNotPinned        = "uv_not_pinned"
	InstallFailureUVDownload         = "uv_download_failed"
	InstallFailureUVVerify           = "uv_verify_failed"
	InstallFailurePlace              = "place_failed"
	InstallFailureVersionExists      = "version_exists"
	InstallFailureEnvFailed          = "env_failed"
	InstallFailureEnvTimedOut        = "env_timed_out"
	InstallFailureDoctorFailed       = "doctor_failed"
	InstallFailureDoctorTimedOut     = "doctor_timed_out"
	InstallFailureCopyBroken         = "copy_broken"
	InstallFailureRegister           = "register_failed"
	InstallFailureInternal           = "internal_error"
	InstallFailurePathOutsideHome    = "path_outside_home"
	InstallFailureChecksumMissing    = "checksum_missing"
	InstallFailureRepoNotAccepted    = "repository_not_accepted"
	InstallFailureRuntimeMissing     = "runtime_library_missing"
	// InstallFailureRequirementsRefused: a requirement file of the release
	// holds a line that Spork does not accept, so no tool of the install ran.
	InstallFailureRequirementsRefused = "requirements_refused"
)

// EngineInstallStep is one step of an install job.
type EngineInstallStep struct {
	// Name is one of the EngineInstallStep names.
	Name string `json:"name"`
	// State is one of the EngineStep states.
	State string `json:"state"`
	// DoneBytes and TotalBytes are the progress of a download, or 0.
	DoneBytes  int64 `json:"done_bytes"`
	TotalBytes int64 `json:"total_bytes"`
	// Note is a short fact of the step for people, or empty.
	Note string `json:"note"`
}

// EngineInstall is one install job: one version of one engine.
type EngineInstall struct {
	// ID names the job, such as "j-0a1b2c3d4e5f".
	ID string `json:"id"`
	// Engine is the ID of the engine.
	Engine string `json:"engine"`
	// Version is the version that the job installs.
	Version string `json:"version"`
	// MakeDefault says that the request asked for the switch of the default.
	MakeDefault bool `json:"make_default"`
	// State is one of the EngineInstall states.
	State string `json:"state"`
	// Steps are the steps in their order.
	Steps []EngineInstallStep `json:"steps"`
	// LogTail holds the last lines of the output of uv or of the doctor of
	// the engine, at most 20.
	LogTail []string `json:"log_tail"`
	// Warnings are facts that did not stop the job, such as a driver
	// version that Spork could not read.
	Warnings []string `json:"warnings"`
	// FailedStep is the step that failed or was cancelled, or empty.
	FailedStep string `json:"failed_step"`
	// Code is one of the InstallFailure codes, or empty.
	Code string `json:"code"`
	// Message says what went wrong and what to do, or is empty.
	Message string `json:"message"`
	// Detail holds the last lines of the program that failed, at most 4 KiB,
	// or is empty.
	Detail string `json:"detail"`
	// CopyID and Folder name the new copy once it is recorded.
	CopyID string `json:"copy_id"`
	Folder string `json:"folder"`
	// PreviousDefaultVersion is the version of the default copy when the job
	// started, or empty.
	PreviousDefaultVersion string `json:"previous_default_version"`
	// MadeDefault is true when the job made the new copy the default.
	MadeDefault bool `json:"made_default"`
	// DefaultError says why the switch of the default did not happen, or is
	// empty.
	DefaultError string `json:"default_error"`
	// RunningOnPrevious is true when an instance ran on the previous default
	// copy when the job ended. It keeps that copy until it is loaded again.
	RunningOnPrevious bool `json:"running_on_previous"`
	// StartedAt is when the job started.
	StartedAt time.Time `json:"started_at"`
	// EndedAt is when the job ended, or null while it runs.
	EndedAt *time.Time `json:"ended_at" tstype:"string /* RFC 3339 */ | null,required"`
}

// EngineInstallList is the answer of GET /api/v1/engines/{engine}/installs:
// the jobs of the engine since the daemon started, oldest first, at most
// 20. A job does not survive a restart of the daemon: a stop cancels a
// running job, and the next start removes what it left.
type EngineInstallList struct {
	Installs []EngineInstall `json:"installs"`
}

// The codes of the install routes.
const (
	// CodeEngineChannelNotFound: Spork has no release channel for the
	// engine. The status is 404.
	CodeEngineChannelNotFound = "engine_channel_not_found"
	// CodeEngineReleaseNotFound: the channel has no release to install. The
	// status is 404.
	CodeEngineReleaseNotFound = "engine_release_not_found"
	// CodeEngineVersionInvalid: the version is not a version such as 1.2.3.
	// The status is 400.
	CodeEngineVersionInvalid = "engine_version_invalid"
	// CodeEngineVersionInstalled: the version folder of the version exists.
	// The status is 409.
	CodeEngineVersionInstalled = "engine_version_installed"
	// CodeEngineInstallRunning: an install of the engine runs. The refusal of
	// a second install holds "job" in the detail, the ID of the job that runs.
	// The removal of a copy into whose folder an install runs gets this code
	// with no detail. The status is 409.
	CodeEngineInstallRunning = "engine_install_running"
	// CodeEngineInstallNotFound: this daemon has no such job. The status is
	// 404.
	CodeEngineInstallNotFound = "engine_install_not_found"
	// CodeEngineInstallEnded: the job has ended, so it cannot be cancelled.
	// The status is 409.
	CodeEngineInstallEnded = "engine_install_ended"
	// CodeEngineFeedFailed: Spork could not read the release feed and has
	// no earlier answer. The status is 502.
	CodeEngineFeedFailed = "engine_feed_failed"
	// CodeEngineCopyDefault: the copy is a copy that Spork installed, and it is
	// the default copy and can run, so its removal, which deletes its folder,
	// is refused. The status is 409.
	CodeEngineCopyDefault = "engine_copy_default"
	// CodeEngineInstallUnconfirmed: the engine needs a confirmation of its
	// install, and the request did not carry confirm: true. Nothing started.
	// The status is 409.
	CodeEngineInstallUnconfirmed = "engine_install_unconfirmed"
	// CodeEngineRepoInvalid: the config file names a repository for the
	// engine that Spork cannot follow. The status is 409.
	CodeEngineRepoInvalid = "engine_repo_invalid"
	// CodeEngineRepositoryChanged: the repository in effect for the engine is
	// not the repository that the request names. Nothing started and nothing
	// was fetched. The status is 409.
	CodeEngineRepositoryChanged = "repository_changed"
)
