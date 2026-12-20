package hub

import (
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

// weightFile returns a file of weights with a size in bytes, and sizes it
// only when size is not negative.
func weightFile(path string, size int64) apitypes.HubFile {
	f := apitypes.HubFile{Path: path, Role: apitypes.HubFileWeights}
	if size >= 0 {
		f.SizeBytes = &size
	}
	return f
}

func TestGroupFiles(t *testing.T) {
	tests := []struct {
		name  string
		files []apitypes.HubFile
		check func(t *testing.T, choices []apitypes.HubChoice)
	}{
		{
			"a split set with a part missing is not complete",
			[]apitypes.HubFile{weightFile("m-00001-of-00003.gguf", 10), weightFile("m-00003-of-00003.gguf", 10)},
			func(t *testing.T, choices []apitypes.HubChoice) {
				if len(choices) != 1 || choices[0].Complete {
					t.Errorf("choices = %+v, want one choice that is not complete", choices)
				}
			},
		},
		{
			"a projector in the folder of the model wins over one at the top",
			[]apitypes.HubFile{
				weightFile("Q4/model-Q4_K_M.gguf", 10), weightFile("Q4/mmproj-F16.gguf", 2), weightFile("mmproj-F16.gguf", 3),
			},
			func(t *testing.T, choices []apitypes.HubChoice) {
				if len(choices) != 1 || len(choices[0].Files) != 2 {
					t.Fatalf("choices = %+v, want one choice with the model and one projector", choices)
				}
				if p := choices[0].Files[1]; p.Path != "Q4/mmproj-F16.gguf" || p.Role != apitypes.HubFileProjector {
					t.Errorf("projector = %+v, want Q4/mmproj-F16.gguf", p)
				}
			},
		},
		{
			"without a projector there is no projector file",
			[]apitypes.HubFile{weightFile("model-Q4_K_M.gguf", 10)},
			func(t *testing.T, choices []apitypes.HubChoice) {
				if len(choices) != 1 || len(choices[0].Files) != 1 {
					t.Errorf("choices = %+v, want one choice with one file", choices)
				}
			},
		},
		{
			"a file without a size gives a null choice size",
			[]apitypes.HubFile{weightFile("model-Q4_K_M.gguf", -1)},
			func(t *testing.T, choices []apitypes.HubChoice) {
				if len(choices) != 1 || choices[0].SizeBytes != nil {
					t.Errorf("choices = %+v, want one choice with a null size", choices)
				}
			},
		},
		{
			"safetensors without config.json give no checkpoint",
			[]apitypes.HubFile{weightFile("model.safetensors", 10)},
			func(t *testing.T, choices []apitypes.HubChoice) {
				if len(choices) != 0 {
					t.Errorf("choices = %+v, want none", choices)
				}
			},
		},
		{
			"a pack in parts -01 and -03 is not complete",
			[]apitypes.HubFile{weightFile("heron-70b-NVFP4-01.basalt", 10), weightFile("heron-70b-NVFP4-03.basalt", 10)},
			func(t *testing.T, choices []apitypes.HubChoice) {
				if len(choices) != 1 || choices[0].Complete {
					t.Errorf("choices = %+v, want one pack that is not complete", choices)
				}
			},
		},
		{
			"an empty list gives an empty, non-nil list",
			nil,
			func(t *testing.T, choices []apitypes.HubChoice) {
				if choices == nil || len(choices) != 0 {
					t.Errorf("choices = %#v, want an empty, non-nil list", choices)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.check(t, groupFiles(tt.files))
		})
	}
}

func TestGGUFQuant(t *testing.T) {
	tests := map[string]string{
		"heron-7b-Q4_K_M":     "Q4_K_M",
		"heron-7b-UD-Q2_K_XL": "UD-Q2_K_XL",
		"heron-7b-IQ1_M":      "IQ1_M",
		"heron-7b-bf16":       "BF16",
		"mmproj-F16":          "F16",
		"heron-7b":            "",
		"heron-q4-chat":       "",
	}
	for stem, want := range tests {
		if got := ggufQuant(stem); got != want {
			t.Errorf("ggufQuant(%q) = %q, want %q", stem, got, want)
		}
	}
}
