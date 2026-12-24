package notify

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/events"
)

func failedInstance(id, model, name, class string) apitypes.Instance {
	in := apitypes.Instance{ID: id, Model: model, ModelName: name, State: apitypes.InstanceFailed}
	if class != "" {
		in.Failure = &apitypes.InstanceFailure{Class: class}
	}
	return in
}

func TestALoadThatFailsBeforeReadyRaisesLoadFailed(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	c.NoteInstance(t.Context(), failedInstance("i-1", "gguf-tern-9b-0a1b2c3d", "Tern 9B", "out_of_memory"))
	list := c.List(t.Context()).Notifications
	if len(list) != 1 {
		t.Fatalf("list has %d entries, want 1", len(list))
	}
	e := list[0]
	if e.Kind != apitypes.NotifyKindLoadFailed || e.Target != apitypes.NotifyTargetServe {
		t.Errorf("entry kind and target = %s, %s", e.Kind, e.Target)
	}
	if e.Params[apitypes.NotifyParamModelName] != "Tern 9B" || e.Params[apitypes.NotifyParamClass] != "out_of_memory" {
		t.Errorf("params = %v", e.Params)
	}
}

func TestAnEngineThatEndsAfterReadyRaisesNothing(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	in := failedInstance("i-1", "gguf-tern-9b-0a1b2c3d", "Tern 9B", "crash")
	ready := f.clock.now
	in.ReadyAt = &ready
	c.NoteInstance(t.Context(), in)
	if n := len(c.List(t.Context()).Notifications); n != 0 {
		t.Errorf("list has %d entries, want 0", n)
	}
}

func TestAModelThatBecomesReadyResolvesItsFailures(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	c.NoteInstance(t.Context(), failedInstance("i-1", "gguf-tern-9b-0a1b2c3d", "Tern 9B", "out_of_memory"))
	c.NoteInstance(t.Context(), failedInstance("i-2", "gguf-tern-9b-0a1b2c3d", "Tern 9B", "out_of_memory"))
	c.NoteInstance(t.Context(), failedInstance("i-3", "gguf-heron-7b-4e5f6a7b", "Heron 7B", "crash"))
	if n := len(c.List(t.Context()).Notifications); n != 3 {
		t.Fatalf("list has %d entries before the ready, want 3", n)
	}
	c.NoteInstance(t.Context(), apitypes.Instance{
		ID: "i-4", Model: "gguf-tern-9b-0a1b2c3d", ModelName: "Tern 9B", State: apitypes.InstanceReady,
	})
	list := c.List(t.Context()).Notifications
	if len(list) != 1 || list[0].Params[apitypes.NotifyParamModelName] != "Heron 7B" {
		t.Errorf("list = %+v, want only the failure of the other model", list)
	}
}

func TestADownloadThatFailsRaisesAndARetryResolves(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	failedDownload := apitypes.HubDownload{
		ID: "d-1a2b3c4d", Repo: "example/tern-9b", Label: "Q4_K_M",
		State: apitypes.HubDownloadFailed, Failure: &apitypes.HubDownloadFailure{Code: "hub_failed"},
	}
	c.NoteDownload(t.Context(), failedDownload)
	list := c.List(t.Context()).Notifications
	if len(list) != 1 || list[0].Kind != apitypes.NotifyKindDownloadFailed {
		t.Fatalf("list = %+v, want one download_failed", list)
	}
	c.NoteDownload(t.Context(), failedDownload)
	if n := len(c.List(t.Context()).Notifications); n != 1 {
		t.Errorf("the same failure raised again: %d entries", n)
	}
	retry := failedDownload
	retry.State = apitypes.HubDownloadRunning
	retry.Failure = nil
	c.NoteDownload(t.Context(), retry)
	if n := len(c.List(t.Context()).Notifications); n != 0 {
		t.Errorf("list has %d entries after the retry, want 0", n)
	}
}

func TestAFinishedDownloadRaisesDownloadFinished(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	c.NoteDownloadFinished(t.Context(), apitypes.HubDownload{
		ID: "d-2b3c4d5e", Repo: "example/heron-4b", Label: "Q4_K_M", State: apitypes.HubDownloadDone,
	})
	list := c.List(t.Context()).Notifications
	if len(list) != 1 {
		t.Fatalf("list has %d entries, want 1", len(list))
	}
	e := list[0]
	if e.Kind != apitypes.NotifyKindDownloadFinished || e.Severity != apitypes.NotifySeverityInfo || e.Target != apitypes.NotifyTargetModels {
		t.Errorf("entry = %+v, want download_finished, info, models", e)
	}
}

func TestFollowReadsTheHub(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	hub := events.NewHub()
	sub := hub.Subscribe(FollowTopics(), 8)
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Follow(t.Context(), sub)
	}()
	hub.Publish(apitypes.TopicFleetInstance, failedInstance("i-1", "gguf-tern-9b-0a1b2c3d", "Tern 9B", "out_of_memory"))
	deadline := time.Now().Add(5 * time.Second)
	for len(c.List(t.Context()).Notifications) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the hub event raised no notification")
		}
		time.Sleep(10 * time.Millisecond)
	}
	sub.Close()
	<-done
	if n := len(c.List(t.Context()).Notifications); n != 1 {
		t.Errorf("list has %d entries, want 1", n)
	}
}

func TestADismissedFailureShowsAgainAfterARetry(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	failedDownload := apitypes.HubDownload{
		ID: "d-1a2b3c4d", Repo: "example/tern-9b", Label: "Q4_K_M",
		State: apitypes.HubDownloadFailed, Failure: &apitypes.HubDownloadFailure{Code: "hub_failed"},
	}
	c.NoteDownload(t.Context(), failedDownload)
	first := c.List(t.Context()).Notifications
	if len(first) != 1 {
		t.Fatalf("list has %d entries after the failure, want 1", len(first))
	}
	if _, err := c.Dismiss(t.Context(), first[0].ID); err != nil {
		t.Fatal(err)
	}
	running := failedDownload
	running.State = apitypes.HubDownloadRunning
	running.Failure = nil
	c.NoteDownload(t.Context(), running)
	c.NoteDownload(t.Context(), failedDownload)
	list := c.List(t.Context()).Notifications
	if len(list) != 1 || list[0].Kind != apitypes.NotifyKindDownloadFailed || list[0].Read {
		t.Fatalf("list = %+v, want one unread download_failed after the retry", list)
	}
	if list[0].ID == first[0].ID {
		t.Error("the failure after the retry reused the dismissed notification")
	}
}

// readyWithFault is a ready instance whose engine failed inside a request.
func readyWithFault(id, model, name string, fault *apitypes.InstanceEngineFault) apitypes.Instance {
	return apitypes.Instance{ID: id, Model: model, ModelName: name, State: apitypes.InstanceReady, EngineFault: fault}
}

func TestAnEngineFaultRaisesOneNoticePerLoad(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	fault := &apitypes.InstanceEngineFault{Phase: apitypes.EngineFaultStopped, Count: 1}
	c.NoteInstance(t.Context(), readyWithFault("i-1", "gguf-tern-9b-0a1b2c3d", "Tern 9B", fault))
	later := *fault
	later.Count, later.Phase = 2, apitypes.EngineFaultStarting
	c.NoteInstance(t.Context(), readyWithFault("i-1", "gguf-tern-9b-0a1b2c3d", "Tern 9B", &later))
	list := c.List(t.Context()).Notifications
	if len(list) != 1 {
		t.Fatalf("list has %d entries, want 1", len(list))
	}
	e := list[0]
	if e.Kind != apitypes.NotifyKindEngineFault || e.Target != apitypes.NotifyTargetServe || e.Severity != apitypes.NotifySeverityProblem {
		t.Errorf("entry = kind %s, target %s, severity %s", e.Kind, e.Target, e.Severity)
	}
	c.NoteInstance(t.Context(), readyWithFault("i-2", "gguf-tern-9b-0a1b2c3d", "Tern 9B", fault))
	if n := len(c.List(t.Context()).Notifications); n != 2 {
		t.Errorf("a new load has %d entries, want 2", n)
	}
}

func TestADismissedEngineFaultStaysAway(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	fault := &apitypes.InstanceEngineFault{Phase: apitypes.EngineFaultStopped, Count: 1}
	in := readyWithFault("i-1", "gguf-tern-9b-0a1b2c3d", "Tern 9B", fault)
	c.NoteInstance(t.Context(), in)
	if _, err := c.Dismiss(t.Context(), c.List(t.Context()).Notifications[0].ID); err != nil {
		t.Fatal(err)
	}
	fault.Count = 2
	c.NoteInstance(t.Context(), in)
	if n := len(c.List(t.Context()).Notifications); n != 0 {
		t.Errorf("the dismissed failure came back: %d entries", n)
	}
}

func TestAnEngineFaultHoldsOnlyTheModelName(t *testing.T) {
	const text = "prompt of Mirepoix at /data/x: an illegal memory access"
	f := newFixture(t)
	c := f.open()
	fault := &apitypes.InstanceEngineFault{Phase: apitypes.EngineFaultStopped, Count: 1, Message: text}
	c.NoteInstance(t.Context(), readyWithFault("i-1", "gguf-tern-9b-0a1b2c3d", "Tern 9B", fault))
	list := c.List(t.Context()).Notifications
	if len(list) != 1 {
		t.Fatalf("list has %d entries, want 1", len(list))
	}
	if len(list[0].Params) != 1 || list[0].Params[apitypes.NotifyParamModelName] != "Tern 9B" {
		t.Errorf("params = %v, want only model_name", list[0].Params)
	}
	if strings.Contains(f.logs.String(), "illegal memory") || strings.Contains(f.logs.String(), "/data/") {
		t.Errorf("the log holds the text of the engine: %q", f.logs.String())
	}
}

func TestAReadyInstanceWithoutAFaultRaisesNothing(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	c.NoteInstance(t.Context(), readyWithFault("i-1", "gguf-tern-9b-0a1b2c3d", "Tern 9B", nil))
	if n := len(c.List(t.Context()).Notifications); n != 0 {
		t.Errorf("list has %d entries, want 0", n)
	}
}

// endedPrep is a conversion job that has ended in the state of the argument.
func endedPrep(id, state string) apitypes.PrepJob {
	return apitypes.PrepJob{
		ID: id, State: state, SourceTitle: "Example-27B-NVFP4", OutputName: "Example-27B-NVFP4",
		OutputPath: "/data/models/Example-27B-NVFP4/model.bin",
	}
}

func TestAFinishedPrepNamesThePack(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	c.NotePrepFinished(t.Context(), endedPrep("p-0123456789ab", apitypes.PrepJobDone))
	list := c.List(t.Context()).Notifications
	if len(list) != 1 {
		t.Fatalf("list has %d entries, want 1", len(list))
	}
	e := list[0]
	if e.Kind != apitypes.NotifyKindPrepFinished || e.Severity != apitypes.NotifySeverityInfo || e.Target != apitypes.NotifyTargetModels {
		t.Errorf("entry = %+v, want prep_finished, info, models", e)
	}
	if len(e.Params) != 1 || e.Params[apitypes.NotifyParamOutput] != "Example-27B-NVFP4" {
		t.Errorf("params = %v, want only output", e.Params)
	}
}

func TestAFailedPrepCarriesItsReason(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	job := endedPrep("p-0123456789ab", apitypes.PrepJobFailed)
	job.Code = apitypes.PrepFailureConverter
	job.Message = "The converter stopped with an error."
	c.NotePrepFinished(t.Context(), job)
	list := c.List(t.Context()).Notifications
	if len(list) != 1 {
		t.Fatalf("list has %d entries, want 1", len(list))
	}
	e := list[0]
	if e.Kind != apitypes.NotifyKindPrepFailed || e.Severity != apitypes.NotifySeverityProblem || e.Target != apitypes.NotifyTargetModels {
		t.Errorf("entry = %+v, want prep_failed, problem, models", e)
	}
	want := map[string]string{
		apitypes.NotifyParamSource:  "Example-27B-NVFP4",
		apitypes.NotifyParamCode:    apitypes.PrepFailureConverter,
		apitypes.NotifyParamMessage: "The converter stopped with an error.",
	}
	for name, value := range want {
		if e.Params[name] != value {
			t.Errorf("param %s = %q, want %q", name, e.Params[name], value)
		}
	}
}

func TestAFailedPrepHoldsNoPath(t *testing.T) {
	const pack = "Example-27B-NVFP4"
	tests := []struct {
		name       string
		mutate     func(*apitypes.PrepJob)
		wantSource string
		wantBanned string
	}{
		{name: "a title with a slash uses the pack name", wantSource: pack,
			mutate: func(j *apitypes.PrepJob) { j.SourceTitle = "/data/x/" + pack }},
		{name: "a title with a backslash uses the pack name", wantSource: pack,
			mutate: func(j *apitypes.PrepJob) { j.SourceTitle = `D:\x\` + pack }},
		{name: "a title with a repo name uses the pack name", wantSource: pack,
			mutate: func(j *apitypes.PrepJob) { j.SourceTitle = "example-org/" + pack }},
		{name: "a title that is blank uses the pack name", wantSource: pack,
			mutate: func(j *apitypes.PrepJob) { j.SourceTitle = "  " }},
		{name: "the detail and the log hold no path", wantSource: "Example-27B-NVFP4", wantBanned: "/data/x",
			mutate: func(j *apitypes.PrepJob) {
				j.Detail = "wrote /data/x/secret.bin"
				j.LogTail = []string{"read /data/x/secret.bin"}
				j.Code = apitypes.PrepFailureConverter
				j.Message = "The converter stopped with an error."
			}},
		{name: "a failed check gives no message", wantSource: "Example-27B-NVFP4", wantBanned: "section",
			mutate: func(j *apitypes.PrepJob) {
				j.Code = apitypes.PrepFailureVerify
				j.Message = "The section tensor.embed of the pack is wrong."
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			c := f.open()
			job := endedPrep("p-0123456789ab", apitypes.PrepJobFailed)
			job.Code = apitypes.PrepFailureConverter
			job.Message = "The converter stopped with an error."
			job.Detail = "wrote /data/x/secret.bin"
			job.LogTail = []string{"read /data/x/secret.bin"}
			tt.mutate(&job)
			job.OutputPath = "/data/x/" + pack + "/model.bin"
			c.NotePrepFinished(t.Context(), job)
			list := c.List(t.Context()).Notifications
			if len(list) != 1 {
				t.Fatalf("list has %d entries, want 1", len(list))
			}
			params := list[0].Params
			if params[apitypes.NotifyParamSource] != tt.wantSource {
				t.Errorf("source = %q, want %q", params[apitypes.NotifyParamSource], tt.wantSource)
			}
			for name, value := range params {
				if strings.Contains(value, "/data") || strings.Contains(value, `D:\`) || strings.Contains(value, "example-org") {
					t.Errorf("param %s = %q holds a path", name, value)
				}
				if tt.wantBanned != "" && strings.Contains(value, tt.wantBanned) {
					t.Errorf("param %s = %q holds %q", name, value, tt.wantBanned)
				}
			}
			if params[apitypes.NotifyParamCode] == apitypes.PrepFailureVerify && params[apitypes.NotifyParamMessage] != "" {
				t.Errorf("a failed check kept the message %q", params[apitypes.NotifyParamMessage])
			}
		})
	}
}

func TestALongPrepReasonIsCut(t *testing.T) {
	tests := []struct {
		name    string
		message string
	}{
		{name: "ascii", message: strings.Repeat("converter line ", 25)},
		{name: "two byte characters", message: strings.Repeat("é", 300)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			c := f.open()
			job := endedPrep("p-0123456789ab", apitypes.PrepJobFailed)
			job.Code = apitypes.PrepFailureConverter
			job.Message = tt.message
			c.NotePrepFinished(t.Context(), job)
			list := c.List(t.Context()).Notifications
			if len(list) != 1 {
				t.Fatalf("list has %d entries, want 1", len(list))
			}
			got := list[0].Params[apitypes.NotifyParamMessage]
			if len(got) > MaxParamBytes {
				t.Errorf("message has %d bytes, want at most %d", len(got), MaxParamBytes)
			}
			if !strings.HasSuffix(got, "...") {
				t.Errorf("message = %q, want it to end in ...", got)
			}
			if !utf8.ValidString(got) {
				t.Errorf("message %q is not valid UTF-8", got)
			}
			if strings.Contains(got, " ...") && tt.name == "two byte characters" {
				t.Errorf("message %q has a blank before the mark", got)
			}
		})
	}
}

func TestACancelledPrepRaisesNothing(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	for _, state := range []string{apitypes.PrepJobCancelled, apitypes.PrepJobRunning} {
		c.NotePrepFinished(t.Context(), endedPrep("p-0123456789ab", state))
	}
	if n := len(c.List(t.Context()).Notifications); n != 0 {
		t.Errorf("list has %d entries, want 0", n)
	}
}

// TestAnInterruptedPrepWarnsWithItsSource: a job that Spork settles while it
// was still running raises a warning with the name of the source and no other parameter.
func TestAnInterruptedPrepWarnsWithItsSource(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	job := endedPrep("p-0123456789ab", apitypes.PrepJobInterrupted)
	job.SourceTitle = "Example-27B-NVFP4"
	c.NotePrepFinished(t.Context(), job)
	list := c.List(t.Context()).Notifications
	if len(list) != 1 {
		t.Fatalf("list has %d entries, want 1", len(list))
	}
	e := list[0]
	if e.Kind != apitypes.NotifyKindPrepInterrupted || e.Severity != apitypes.NotifySeverityWarning || e.Target != apitypes.NotifyTargetModels {
		t.Errorf("entry = %+v, want prep_interrupted, warning, models", e)
	}
	if len(e.Params) != 1 || e.Params[apitypes.NotifyParamSource] != "Example-27B-NVFP4" {
		t.Errorf("params = %v, want only source", e.Params)
	}
}

// TestAnInterruptedPrepKeepsOneEntry: a job that failed and is then settled as
// interrupted has one entry, as the key of the job says.
func TestAnInterruptedPrepKeepsOneEntry(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	failed := endedPrep("p-0123456789ab", apitypes.PrepJobFailed)
	failed.Code = apitypes.PrepFailureConverter
	failed.Message = "The converter stopped with an error."
	c.NotePrepFinished(t.Context(), failed)
	c.NotePrepFinished(t.Context(), endedPrep("p-0123456789ab", apitypes.PrepJobInterrupted))
	if n := len(c.List(t.Context()).Notifications); n != 1 {
		t.Errorf("list has %d entries, want 1", n)
	}
}

// TestAnInterruptedPrepHoldsNoPath: the source of an interrupted job is its name,
// never a title that holds a folder.
func TestAnInterruptedPrepHoldsNoPath(t *testing.T) {
	const pack = "Example-27B-NVFP4"
	tests := []struct {
		name  string
		title string
	}{
		{name: "a title with a slash", title: "/data/x/" + pack},
		{name: "a title with a backslash", title: `D:\x\` + pack},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			c := f.open()
			job := endedPrep("p-0123456789ab", apitypes.PrepJobInterrupted)
			job.SourceTitle = tt.title
			c.NotePrepFinished(t.Context(), job)
			list := c.List(t.Context()).Notifications
			if len(list) != 1 {
				t.Fatalf("list has %d entries, want 1", len(list))
			}
			if got := list[0].Params[apitypes.NotifyParamSource]; got != pack {
				t.Errorf("source = %q, want %q", got, pack)
			}
		})
	}
}

func TestAPrepRaisesOneNotification(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	done := endedPrep("p-0123456789ab", apitypes.PrepJobDone)
	c.NotePrepFinished(t.Context(), done)
	c.NotePrepFinished(t.Context(), done)
	failed := done
	failed.State = apitypes.PrepJobFailed
	failed.Code = apitypes.PrepFailureConverter
	failed.Message = "The converter stopped with an error."
	c.NotePrepFinished(t.Context(), failed)
	list := c.List(t.Context()).Notifications
	if len(list) != 1 {
		t.Fatalf("list has %d entries after three notes of one job, want 1", len(list))
	}
	if _, err := c.Dismiss(t.Context(), list[0].ID); err != nil {
		t.Fatal(err)
	}
	c.NotePrepFinished(t.Context(), done)
	if n := len(c.List(t.Context()).Notifications); n != 0 {
		t.Errorf("list has %d entries after a dismissal, want 0", n)
	}
	reopened := f.open()
	reopened.NotePrepFinished(t.Context(), done)
	if n := len(reopened.List(t.Context()).Notifications); n != 0 {
		t.Errorf("list has %d entries after a restart, want 0", n)
	}
}

// TestFollowReadsOnlyTheEndOfAPrep: the progress topic of a job carries the
// same data, so Follow must pass it over. The end of another job then shows
// that the follower read the events in order.
func TestFollowReadsOnlyTheEndOfAPrep(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	hub := events.NewHub()
	sub := hub.Subscribe(nil, 8)
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Follow(t.Context(), sub)
	}()
	failed := endedPrep("p-0123456789ab", apitypes.PrepJobFailed)
	failed.Code = apitypes.PrepFailureConverter
	failed.Message = "The converter stopped with an error."
	hub.Publish(apitypes.TopicPrepJob, failed)
	hub.Publish(apitypes.TopicPrepJobFinished, endedPrep("p-ba9876543210", apitypes.PrepJobDone))
	deadline := time.Now().Add(5 * time.Second)
	for len(c.List(t.Context()).Notifications) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the end of the second job raised no notification")
		}
		time.Sleep(10 * time.Millisecond)
	}
	sub.Close()
	<-done
	list := c.List(t.Context()).Notifications
	if len(list) != 1 || list[0].Kind != apitypes.NotifyKindPrepFinished {
		t.Errorf("list = %+v, want one prep_finished, and no entry for the progress event", list)
	}
}

func TestFollowReadsAPrepThatEnded(t *testing.T) {
	f := newFixture(t)
	c := f.open()
	hub := events.NewHub()
	sub := hub.Subscribe(FollowTopics(), 8)
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Follow(t.Context(), sub)
	}()
	hub.Publish(apitypes.TopicPrepJobFinished, endedPrep("p-0123456789ab", apitypes.PrepJobDone))
	deadline := time.Now().Add(5 * time.Second)
	for len(c.List(t.Context()).Notifications) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the hub event of a conversion raised no notification")
		}
		time.Sleep(10 * time.Millisecond)
	}
	sub.Close()
	<-done
	list := c.List(t.Context()).Notifications
	if len(list) != 1 || list[0].Kind != apitypes.NotifyKindPrepFinished {
		t.Errorf("list = %+v, want one prep_finished", list)
	}
}
