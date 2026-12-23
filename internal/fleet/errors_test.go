package fleet

import (
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

// TestWontFitReason checks the words for each limit and each reason. A shorter
// context is advice only when the verdict holds one that is not will_not_fit.
func TestWontFitReason(t *testing.T) {
	launch := int64(32768)
	context := func(tokens int64) []apitypes.FitContext {
		return []apitypes.FitContext{{KType: "a", VType: "a"}, {KType: "b", VType: "b", Tokens: &tokens}}
	}
	cases := []struct {
		name     string
		limit    apitypes.FitLimitCode
		reasons  []apitypes.FitReason
		contexts []apitypes.FitContext
		step     apitypes.FitNextStep
		want     string
	}{
		{name: "the weights alone", limit: apitypes.FitLimitGPUMemory,
			reasons: []apitypes.FitReason{apitypes.FitReasonSplitUntested, apitypes.FitReasonWeightsGPUOnly},
			want: "The weights that the engine must keep in the GPU memory are larger than the GPU memory. " +
				"A shorter context does not help. Choose another model."},
		{name: "GPU memory, a shorter context fits", limit: apitypes.FitLimitGPUMemory, contexts: context(8192),
			want: "The GPU memory is too small for this load. Lower the context length, or choose a smaller model."},
		{name: "GPU memory, no context fits", limit: apitypes.FitLimitGPUMemory, contexts: context(8192)[:1],
			want: "The GPU memory is too small for this load. Choose a smaller model."},
		{name: "GPU memory, only another cache type fits the same context", limit: apitypes.FitLimitGPUMemory, contexts: context(launch),
			want: "The GPU memory is too small for this load. Choose a smaller model."},
		{name: "a cache that is too small", limit: apitypes.FitLimitGPUMemory, contexts: context(8192),
			reasons: []apitypes.FitReason{apitypes.FitReasonKVCacheTooSmall},
			want:    "The room for the cache is smaller than the context needs. Lower the context length, or choose a smaller model."},
		{name: "free RAM", limit: apitypes.FitLimitWindowsRAM,
			want: "The machine does not have enough free RAM for this load. " +
				"Close programs that use a lot of memory, then unload the loaded model and load this model."},
		{name: "free RAM, a shorter context fits", limit: apitypes.FitLimitWindowsRAM, contexts: context(8192),
			want: "The machine does not have enough free RAM for this load. Lower the context length, or choose a smaller model."},
		{name: "locked RAM", limit: apitypes.FitLimitLockedRAM,
			want: "The driver cannot lock as much RAM as this load needs. " +
				"Set a smaller resident budget in the launch settings, or choose a smaller model."},
		{name: "commit limit of Windows", limit: apitypes.FitLimitCommit, step: apitypes.FitNextStepLargerPageFile,
			want: "The system cannot commit as much memory as this load needs. " +
				"Make the Windows page file larger, then unload the loaded model and load this model."},
		{name: "commit limit of Linux", limit: apitypes.FitLimitCommit, step: apitypes.FitNextStepFreeRAM,
			want: "The system cannot commit as much memory as this load needs. " +
				"Close programs that use a lot of memory, then unload the loaded model and load this model."},
		{name: "disk", limit: apitypes.FitLimitDisk,
			want: "The disk does not have enough free space for this load. " +
				"Free space on the disk that holds your models, then unload the loaded model and load this model."},
		{name: "no limit", want: "Choose a smaller model."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := apitypes.FitVerdict{Label: apitypes.FitLabelWillNotFit, Reasons: tc.reasons, LargestContext: tc.contexts}
			if tc.limit != "" {
				v.Binding = &tc.limit
			}
			shown := &apitypes.FitShown{ContextTokens: &launch}
			if tc.step != "" {
				shown.NextStep = &tc.step
			}
			if got := wontFitReason(v, shown); got != tc.want {
				t.Errorf("reason = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestAReplacementRefusalFollowsTheReason: the refusal of a replacement names
// the weights and gives no advice about the context when the weights alone are
// larger than the GPU memory.
func TestAReplacementRefusalFollowsTheReason(t *testing.T) {
	h, _ := wontFitHarness(t)
	old := h.readyDemo()
	_, err := h.m.Start(t.Context(), StartRequest{Model: fitModelName, Replace: old.ID})
	refused := wantCode(t, err, apitypes.CodeModelWontFit)
	want := "This model does not fit on this machine with these launch settings, so Spork did not unload the loaded model. " +
		"The weights that the engine must keep in the GPU memory are larger than the GPU memory. " +
		"A shorter context does not help. Choose another model."
	if refused.Message != want {
		t.Errorf("message = %q, want %q", refused.Message, want)
	}
	if strings.Contains(refused.Message, "Lower the context length") {
		t.Errorf("message = %q, want no advice to lower the context length", refused.Message)
	}
	if refused.Detail["model"] != fitModelName || refused.Detail["limit"] != string(apitypes.FitLimitGPUMemory) {
		t.Errorf("detail = %v, want the model %s and the limit gpu_memory", refused.Detail, fitModelName)
	}
}
