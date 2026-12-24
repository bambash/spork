package notify

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode/utf8"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/events"
)

// A key is the kind, a bar, and the names of the fact. A model ID can be
// long, so a key holds a hash of it.

// loadFailedPrefix returns the start of the keys of the load failures of a
// model. The key of one failure adds the instance ID.
func loadFailedPrefix(modelID string) string {
	sum := sha256.Sum256([]byte(modelID))
	return apitypes.NotifyKindLoadFailed + "|" + hex.EncodeToString(sum[:8]) + "|"
}

// engineFaultKey returns the key of the engine failure of one load of a
// model. A later failure of the same load has the same key.
func engineFaultKey(modelID, instanceID string) string {
	sum := sha256.Sum256([]byte(modelID))
	return apitypes.NotifyKindEngineFault + "|" + hex.EncodeToString(sum[:8]) + "|" + instanceID
}

// downloadKey returns the key of a notification of a download.
func downloadKey(kind, downloadID string) string {
	return kind + "|" + downloadID
}

// FollowTopics returns the topics that Follow reads.
func FollowTopics() []string {
	return []string{apitypes.TopicFleetInstance, apitypes.TopicHubDownload, apitypes.TopicHubDownloadFinished,
		apitypes.TopicPrepJobFinished}
}

// Follow notes each event of the subscription until the subscription ends.
// Subscribe it to FollowTopics. An event of another topic, or with data of
// another type, is passed over.
func (c *Center) Follow(ctx context.Context, sub *events.Subscription) {
	for ev := range sub.Events() {
		switch data := ev.Data.(type) {
		case apitypes.Instance:
			if ev.Topic == apitypes.TopicFleetInstance {
				c.NoteInstance(ctx, data)
			}
		case apitypes.HubDownload:
			switch ev.Topic {
			case apitypes.TopicHubDownload:
				c.NoteDownload(ctx, data)
			case apitypes.TopicHubDownloadFinished:
				c.NoteDownloadFinished(ctx, data)
			}
		case apitypes.PrepJob:
			if ev.Topic == apitypes.TopicPrepJobFinished {
				c.NotePrepFinished(ctx, data)
			}
		}
	}
}

// NoteInstance updates the notifications for an instance as the fleet
// reports it. A load that ended before the model was ready raises
// load_failed. A model that becomes ready resolves the load failures of
// that model. A ready instance whose engine failed inside a request raises
// engine_fault once for its load. Nothing withdraws that notice (D1516-3).
func (c *Center) NoteInstance(ctx context.Context, in apitypes.Instance) {
	switch {
	case in.State == apitypes.InstanceReady:
		c.ResolvePrefix(ctx, loadFailedPrefix(in.Model))
		if in.EngineFault != nil {
			c.raiseLogged(ctx, Notice{
				Kind: apitypes.NotifyKindEngineFault,
				Key:  engineFaultKey(in.Model, in.ID),
				Params: map[string]string{
					apitypes.NotifyParamModelName: Clip(in.ModelName),
				},
			})
		}
	case in.State == apitypes.InstanceFailed && in.ReadyAt == nil:
		class := ""
		if in.Failure != nil {
			class = in.Failure.Class
		}
		c.raiseLogged(ctx, Notice{
			Kind: apitypes.NotifyKindLoadFailed,
			Key:  loadFailedPrefix(in.Model) + in.ID,
			Params: map[string]string{
				apitypes.NotifyParamModelName: Clip(in.ModelName),
				apitypes.NotifyParamClass:     Clip(class),
			},
		})
	}
}

// NoteDownload updates the notifications for a change of a download. A
// download that failed raises download_failed. A download that runs again,
// waits again, ended or was cancelled resolves it.
func (c *Center) NoteDownload(ctx context.Context, d apitypes.HubDownload) {
	failedKey := downloadKey(apitypes.NotifyKindDownloadFailed, d.ID)
	switch d.State {
	case apitypes.HubDownloadFailed:
		code := ""
		if d.Failure != nil {
			code = d.Failure.Code
		}
		c.raiseLogged(ctx, Notice{
			Kind: apitypes.NotifyKindDownloadFailed,
			Key:  failedKey,
			Params: map[string]string{
				apitypes.NotifyParamRepo:  Clip(d.Repo),
				apitypes.NotifyParamLabel: Clip(d.Label),
				apitypes.NotifyParamCode:  Clip(code),
			},
		})
	case apitypes.HubDownloadQueued, apitypes.HubDownloadRunning, apitypes.HubDownloadDone, apitypes.HubDownloadCancelled:
		c.Resolve(ctx, failedKey)
	}
}

// NoteDownloadFinished raises download_finished for a download that has
// every file, and resolves its failure.
func (c *Center) NoteDownloadFinished(ctx context.Context, d apitypes.HubDownload) {
	c.Resolve(ctx, downloadKey(apitypes.NotifyKindDownloadFailed, d.ID))
	c.raiseLogged(ctx, Notice{
		Kind: apitypes.NotifyKindDownloadFinished,
		Key:  downloadKey(apitypes.NotifyKindDownloadFinished, d.ID),
		Params: map[string]string{
			apitypes.NotifyParamRepo:  Clip(d.Repo),
			apitypes.NotifyParamLabel: Clip(d.Label),
		},
	})
}

// raiseLogged raises the notice and logs a failure. A source has no caller
// to give the error to.
func (c *Center) raiseLogged(ctx context.Context, n Notice) {
	if _, _, err := c.Raise(ctx, n); err != nil {
		c.log.WarnContext(ctx, "a notification was not raised", "kind", n.Kind, "error", err.Error())
	}
}

// prepKey returns the key of the notification of a conversion. Every kind has
// the same key, so a job raises one notification, also when a later start
// settles it again (D1645).
func prepKey(jobID string) string { return "prep_ended|" + jobID }

// NotePrepFinished raises the notification of a conversion that ended:
// prep_finished, prep_failed, or prep_interrupted for a job that Spork settles
// while it was still running. A job that was cancelled raises nothing. Nothing
// withdraws the notification.
func (c *Center) NotePrepFinished(ctx context.Context, job apitypes.PrepJob) {
	switch job.State {
	case apitypes.PrepJobInterrupted:
		c.raiseLogged(ctx, Notice{
			Kind:   apitypes.NotifyKindPrepInterrupted,
			Key:    prepKey(job.ID),
			Params: map[string]string{apitypes.NotifyParamSource: prepSource(job)},
		})
	case apitypes.PrepJobDone:
		c.raiseLogged(ctx, Notice{
			Kind:   apitypes.NotifyKindPrepFinished,
			Key:    prepKey(job.ID),
			Params: map[string]string{apitypes.NotifyParamOutput: Clip(job.OutputName)},
		})
	case apitypes.PrepJobFailed:
		c.raiseLogged(ctx, Notice{
			Kind: apitypes.NotifyKindPrepFailed,
			Key:  prepKey(job.ID),
			Params: map[string]string{
				apitypes.NotifyParamSource:  prepSource(job),
				apitypes.NotifyParamCode:    Clip(job.Code),
				apitypes.NotifyParamMessage: prepReason(job),
			},
		})
	}
}

// prepSource returns the name of the source of a job. The title of a GGUF
// model comes from the file and can hold a path. The name of the pack cannot.
func prepSource(job apitypes.PrepJob) string {
	name := job.SourceTitle
	if strings.TrimSpace(name) == "" || strings.ContainsAny(name, `/\`) {
		name = job.OutputName
	}
	return Clip(name)
}

// prepReason returns the reason of a failed job, at most MaxParamBytes bytes.
// The message of a failed check can quote a name from the pack, so that
// failure gives no text, and the workbench words it from the code.
func prepReason(job apitypes.PrepJob) string {
	if job.Code == apitypes.PrepFailureVerify {
		return ""
	}
	const more = "..."
	s := strings.TrimSpace(job.Message)
	if len(s) <= MaxParamBytes {
		return Clip(s)
	}
	// Cut back to the start of a character, so that no byte of a character
	// is left before the mark.
	cut := MaxParamBytes - len(more)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimRight(Clip(s[:cut]), " ") + more
}
