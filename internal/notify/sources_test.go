package notify

import (
	"testing"
	"time"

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
