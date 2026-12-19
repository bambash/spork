package gguf

import (
	"slices"
	"testing"
)

func TestQuantFromName(t *testing.T) {
	tests := []struct {
		name string
		want string
	}{
		{"Tern-9B-Q4_K_M.gguf", "Q4_K_M"},
		{"Tern-9B-Q8_0.gguf", "Q8_0"},
		{"Tern-9B-IQ1_M.gguf", "IQ1_M"},
		{"Tern-9B-IQ4_NL.gguf", "IQ4_NL"},
		{"Tern-9B-BF16.gguf", "BF16"},
		{"Tern-9B-F16.gguf", "F16"},
		{"Tern-9B-F32.gguf", "F32"},
		{"Tern-9B-TQ2_0.gguf", "TQ2_0"},
		{"Tern-9B-MXFP4_MOE.gguf", "MXFP4_MOE"},
		{"Tern-9B-mxfp4.gguf", "MXFP4"},
		// Names of quantisations that the header has no number for.
		{"Tern-9B-Q4_K_L.gguf", "Q4_K_L"},
		{"Tern-9B-Q4_K_XL.gguf", "Q4_K_XL"},
		{"Osprey-70B-UD-Q4_K_XL.gguf", "UD-Q4_K_XL"},
		{"Osprey-70B-UD-IQ1_M.gguf", "UD-IQ1_M"},
		{"osprey-70b-ud-iq1_m.gguf", "UD-IQ1_M"},
		// Lower case, other separators, other positions.
		{"tern-9b-q4_k_m.gguf", "Q4_K_M"},
		{"tern-9b.Q5_K_S.gguf", "Q5_K_S"},
		{"tern-9b.i1-Q4_K_M.gguf", "Q4_K_M"},
		{"ggml-model-q4_0.gguf", "Q4_0"},
		{"tern_9b_q6_k.gguf", "Q6_K"},
		{"Tern 9B Q4_K_M.gguf", "Q4_K_M"},
		{"Tern-9B-Q4_K_M-imatrix.gguf", "Q4_K_M"},
		{"Tern-9B-v1.5-Q3_K_S.GGUF", "Q3_K_S"},
		{"mmproj-Tern-9B-f16.gguf", "F16"},
		{"Q4_K_M.gguf", "Q4_K_M"},
		{"Tern-9B-Q4_K_M", "Q4_K_M"},
		// The numbers of a split set are not part of the name.
		{"Osprey-70B-Q4_K_M-00001-of-00003.gguf", "Q4_K_M"},
		{"Osprey-70B-UD-IQ1_M-00002-of-00007.gguf", "UD-IQ1_M"},
		// The last quantisation in the name wins.
		{"Tern-F16-to-Q4_K_M.gguf", "Q4_K_M"},
		// UD marks a scheme only right before a whole quantisation word.
		{"Tern-UD-9B-Q4_K_M.gguf", "Q4_K_M"},
		{"Tern-UD-x_Q4_K_M.gguf", "Q4_K_M"},
		{"UD.gguf", ""},
		// No quantisation.
		{"Tern-9B.gguf", ""},
		{"Tern-9B-Instruct.gguf", ""},
		{"Tern-9B-Q4.gguf", ""},
		{"Tern-9B-Q4_K_MODEL.gguf", ""},
		{"Tern-9B-Q9_K_M.gguf", ""},
		{"Tern-9B-IQ5_M.gguf", ""},
		{"Tern-9B-Q4_0_4_4.gguf", ""},
		{"Tern-9B-XF16.gguf", ""},
		{"Tern-9B-F16B.gguf", ""},
		{"tern-q4_k_m-9b-Instruct-seq4_k_m.gguf", "Q4_K_M"},
		{"", ""},
		{".gguf", ""},
		{"---", ""},
	}
	for _, tt := range tests {
		if got := quantFromName(tt.name); got != tt.want {
			t.Errorf("quantFromName(%q) = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestNameSaysProjector(t *testing.T) {
	tests := map[string]bool{
		"mmproj-Tern-9B-f16.gguf":  true,
		"Tern-9B.mmproj-Q8_0.gguf": true,
		"Tern-9B-MMPROJ.gguf":      true,
		"Tern-9B-Q4_K_M.gguf":      false,
		"tern-projector.gguf":      false,
		"":                         false,
	}
	for name, want := range tests {
		if got := nameSaysProjector(name); got != want {
			t.Errorf("nameSaysProjector(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestSplitNames(t *testing.T) {
	tests := []struct {
		name  string
		no    int
		count int
		want  []string
	}{
		{"Osprey-00001-of-00002.gguf", 0, 2, []string{"Osprey-00001-of-00002.gguf", "Osprey-00002-of-00002.gguf"}},
		{"Osprey-00002-of-00002.gguf", 1, 2, []string{"Osprey-00001-of-00002.gguf", "Osprey-00002-of-00002.gguf"}},
		{"Osprey-00002-of-00002.GGUF", 1, 2, []string{"Osprey-00001-of-00002.GGUF", "Osprey-00002-of-00002.GGUF"}},
		{"-00001-of-00002.gguf", 0, 2, []string{"-00001-of-00002.gguf", "-00002-of-00002.gguf"}},
		{"Osprey-00012-of-01024.gguf", 11, 1024, nil},
		{"Osprey-00001-of-00002.gguf", 1, 2, nil},
		{"Osprey-00001-of-00002.gguf", 0, 3, nil},
		{"Osprey-00001-of-00002.gguf", 0, 1, nil},
		{"Osprey-00001-of-00002.gguf", 0, 0, nil},
		{"Osprey-0001-of-0002.gguf", 0, 2, nil},
		{"Osprey-00001-OF-00002.gguf", 0, 2, nil},
		{"Osprey_00001-of-00002.gguf", 0, 2, nil},
		{"Osprey-00001-of-00002", 0, 2, nil},
		{"Osprey.gguf", 0, 2, nil},
		{"", 0, 2, nil},
	}
	for _, tt := range tests {
		got, ok := splitNames(tt.name, tt.no, tt.count)
		if tt.name == "Osprey-00012-of-01024.gguf" {
			// The whole list is long. Check its ends.
			if !ok || len(got) != 1024 || got[0] != "Osprey-00001-of-01024.gguf" || got[1023] != "Osprey-01024-of-01024.gguf" || got[11] != tt.name {
				t.Errorf("splitNames(%q, %d, %d): ok = %v, %d names", tt.name, tt.no, tt.count, ok, len(got))
			}
			continue
		}
		if ok != (tt.want != nil) || !slices.Equal(got, tt.want) {
			t.Errorf("splitNames(%q, %d, %d) = %v, %v, want %v", tt.name, tt.no, tt.count, got, ok, tt.want)
		}
	}
}
