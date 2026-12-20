package llamacpp

import (
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/engine"
)

func TestClassifyExit(t *testing.T) {
	const crash = -1073741819 // 0xC0000005
	tests := []struct {
		name string
		code int
		log  string
		want engine.ExitClass
	}{
		{"clean", 0, "", engine.ExitClean},
		{"clean after a log full of errors", 0, "error: invalid argument: --x", engine.ExitClean},
		{"ended by a console break", 0xC000013A, "", engine.ExitClean},

		{"out of memory on the GPU", 1, "ggml_backend_cuda_buffer_type_alloc_buffer: allocating 51200.00 MiB on device 0: cudaMalloc failed: out of memory", engine.ExitOutOfMemory},
		{"cannot allocate a buffer", 1, "llama_model_load: error loading model: unable to allocate CUDA0 buffer\nmain: exiting due to model loading error", engine.ExitOutOfMemory},
		{"failed to allocate", 1, "alloc_tensor_range: failed to allocate CUDA0 buffer of size 1234", engine.ExitOutOfMemory},
		{"bad alloc", 1, "terminate called after throwing an instance of 'std::bad_alloc'", engine.ExitOutOfMemory},
		{"out of memory in a crash", crash, "CUDA error: out of memory", engine.ExitOutOfMemory},
		{"the generic line after it does not hide it", 1, "unable to allocate CUDA0 buffer\nllama_init_from_model: failed to load model", engine.ExitOutOfMemory},

		{"port taken", 1, "main: couldn't bind HTTP server socket, hostname: 127.0.0.1, port: 8081", engine.ExitPortInUse},
		{"port taken, the system's words", 1, "listen: Address already in use", engine.ExitPortInUse},

		{"a refused option", 1, "error: invalid argument: --no-such-option", engine.ExitRefusedSetting},
		{"a value that the option refuses", 1, "error while handling argument \"--ctx-size\": stoi\n\nusage:\n...", engine.ExitRefusedSetting},
		{"not a GGUF file", 1, "gguf_init_from_file_impl: invalid magic characters: 'abcd', expected 'GGUF'", engine.ExitRefusedSetting},
		{"cannot read the magic", 1, "gguf_init_from_file_impl: failed to read magic", engine.ExitRefusedSetting},
		{"a split set that is not whole", 1, "llama_model_load: error loading model: illegal split file idx: 2", engine.ExitRefusedSetting},
		{"a split file that is missing", 1, "llama_model_loader: invalid split file name: x", engine.ExitRefusedSetting},
		{"a file that is cut", 1, "tensor 'blk.0.ffn_up.weight' data is not within the file bounds, model is corrupted or incomplete", engine.ExitRefusedSetting},

		{"the last cause counts", 1, "cudaMalloc failed: out of memory\ncouldn't bind HTTP server socket, hostname: 127.0.0.1, port: 1", engine.ExitPortInUse},
		{"a library that is not found, by the code", 0xC0000135, "", engine.ExitMissingLibrary},
		{"a library that is not found, in the log", 1, "the specified module could not be found", engine.ExitMissingLibrary},
		{"a crash by the code", crash, "", engine.ExitCrash},
		{"a failure with a line that means nothing", 1, "something happened", engine.ExitUnknown},
		{"a failure with no log", 1, "", engine.ExitUnknown},
		{"upper case", 1, "COULDN'T BIND HTTP SERVER SOCKET", engine.ExitPortInUse},
	}
	a := New(Deps{})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := a.ClassifyExit(tt.code, tt.log); got != tt.want {
				t.Errorf("ClassifyExit(%d, %q) = %q, want %q", tt.code, tt.log, got, tt.want)
			}
		})
	}
}

// The usage text of a refused option holds the whole help. A pattern that the
// help holds would classify every refused start by the text that follows the
// error, and not by the error.
func TestNoExitPatternIsInTheHelpText(t *testing.T) {
	for _, dir := range recordedBuilds() {
		help := strings.ToLower(recordedHelp(t, dir))
		for _, pattern := range exitPatterns() {
			if strings.Contains(help, pattern) {
				t.Errorf("%s: the help text holds the pattern %q", dir, pattern)
			}
		}
	}
}

func TestClassificationHoldsNoLogText(t *testing.T) {
	a := New(Deps{})
	got := a.ClassifyExit(1, `error loading model from C:\Users\someone\models\secret-name.gguf: unable to allocate`)
	if got != engine.ExitOutOfMemory {
		t.Fatalf("class = %q", got)
	}
	// An ExitClass is a short name of the contract and nothing else.
	if strings.ContainsAny(string(got), `\/.:`) {
		t.Errorf("class holds a path: %q", got)
	}
}

func TestExpectedNoise(t *testing.T) {
	noise := ExpectedNoise()
	if len(noise) == 0 {
		t.Fatal("no expected noise")
	}
	var patterns []string
	for _, n := range noise {
		if strings.TrimSpace(n.Pattern) == "" || len(n.Pattern) < 8 {
			t.Errorf("pattern %q is empty or too short: a short pattern hides real failures", n.Pattern)
		}
		if strings.TrimSpace(n.Why) == "" || strings.Count(n.Why, ". ") > 0 || !strings.HasSuffix(n.Why, ".") {
			t.Errorf("the reason of %q is not one sentence: %q", n.Pattern, n.Why)
		}
		if slices.Contains(patterns, n.Pattern) {
			t.Errorf("pattern %q is listed twice", n.Pattern)
		}
		patterns = append(patterns, n.Pattern)
		// A pattern of noise must never match a line that names a failure.
		for _, p := range exitPatterns() {
			if strings.Contains(strings.ToLower(n.Pattern), p) {
				t.Errorf("the noise pattern %q holds the failure pattern %q", n.Pattern, p)
			}
		}
	}
}
