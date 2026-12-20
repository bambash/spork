package vllm

import (
	"strings"
	"testing"

	"github.com/bambash/spork/internal/engine"
)

func TestClassifyExit(t *testing.T) {
	tests := []struct {
		name string
		code int
		tail string
		want engine.ExitClass
	}{
		{"clean", 0, "", engine.ExitClean},
		{"clean with an error in the log", 0, "ValueError: nothing", engine.ExitClean},
		{"argparse: unknown option", 2, "usage: vllm serve [model_tag] [options]\nvllm serve: error: unrecognized arguments: --nope", engine.ExitRefusedSetting},
		{"argparse: bad choice", 2, "vllm serve: error: argument --kv-cache-dtype: invalid choice: 'x' (choose from 'auto')", engine.ExitRefusedSetting},
		{"argparse: missing value", 2, "vllm serve: error: argument --max-model-len: expected one argument", engine.ExitRefusedSetting},
		{"argparse: no text, usage only", 2, "usage: vllm serve [model_tag] [options]\n", engine.ExitRefusedSetting},
		{"a config that fails validation", 1, "pydantic_core._pydantic_core.ValidationError: 1 validation error for ModelConfig", engine.ExitRefusedSetting},
		{"a value error of the config", 1, "Value error, max_model_len is larger than the context of the model", engine.ExitRefusedSetting},
		{"code 2 without a cause", 2, "something else", engine.ExitUnknown},
		{"out of GPU memory", 1, "torch.OutOfMemoryError: CUDA out of memory. Tried to allocate 20.00 MiB", engine.ExitOutOfMemory},
		{"no memory for the cache", 1, "ValueError: No available memory for the cache blocks. Try increasing gpu_memory_utilization", engine.ExitOutOfMemory},
		{"free memory below the setting", 1, "ValueError: Free memory on device (10/96 GiB) is less than desired GPU memory utilization (0.9)", engine.ExitOutOfMemory},
		{"page lock failed (FN-63)", 1, "RuntimeError: CUDA out of memory from cuMemHostAlloc", engine.ExitOutOfMemory},
		{"page lock, other words", 1, "cuMemHostAlloc failed with error 2", engine.ExitOutOfMemory},
		{"module missing (FN-62)", 1, "ModuleNotFoundError: No module named 'cutlass'", engine.ExitMissingLibrary},
		{"module missing, old style", 1, "ImportError: No module named foo", engine.ExitMissingLibrary},
		{"dll missing", 1, "ImportError: DLL load failed while importing _C: The specified module could not be found.", engine.ExitMissingLibrary},
		{"port taken", 1, "[Errno 10048] error while attempting to bind on address ('127.0.0.1', 49200)", engine.ExitPortInUse},
		{"port taken, plain", 1, "OSError: [Errno 98] Address already in use", engine.ExitPortInUse},
		{"load timeout (FN-65)", 1, "TimeoutError: Timed out waiting for engine core processes to start. Waited 3600s (configured by VLLM_ENGINE_READY_TIMEOUT_S).", engine.ExitCrash},
		{"the last cause wins", 1, "CUDA out of memory\nlater: ModuleNotFoundError: No module named 'x'", engine.ExitMissingLibrary},
		{"the last cause wins, reversed", 1, "ModuleNotFoundError: No module named 'x'\nlater: CUDA out of memory", engine.ExitOutOfMemory},
		{"a generic engine core line is no cause", 1, "CUDA out of memory\nRuntimeError: Engine core initialization failed. See root cause above.", engine.ExitOutOfMemory},
		{"windows crash code", 0xC0000005, "", engine.ExitCrash},
		{"windows dll code", 0xC0000135, "", engine.ExitMissingLibrary},
		{"ctrl+c exit", 0xC000013A, "", engine.ExitClean},
		{"unknown", 1, "something nobody has seen", engine.ExitUnknown},
		{"unknown with no log", 1, "", engine.ExitUnknown},
		{"the word error is no refused setting", 1, "error: argument parser is fine\nthen it crashed", engine.ExitUnknown},
	}
	a := New(Options{})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := a.ClassifyExit(tt.code, tt.tail); got != tt.want {
				t.Fatalf("ClassifyExit(%d) = %q, want %q", tt.code, got, tt.want)
			}
		})
	}
}

// TestClassificationHoldsNoPathOrName: a class is a fixed name, whatever the
// log says.
func TestClassificationHoldsNoPathOrName(t *testing.T) {
	a := New(Options{})
	tail := `ModuleNotFoundError: No module named 'secret_model_name' at \folder\demo`
	got := string(a.ClassifyExit(1, tail))
	if strings.Contains(got, "folder") || strings.Contains(got, "secret") {
		t.Fatalf("got %q", got)
	}
}
