package basaltpack

import "testing"

func TestQuantFromName(t *testing.T) {
	tests := []struct {
		name  string
		parts int
		want  string
	}{
		{"Tern-9B-NVFP4.basalt", 1, "NVFP4"},
		{"Tern-9B-MXFP8.basalt", 1, "MXFP8"},
		{"Tern-9B-MXFP4.basalt", 1, "MXFP4"},
		{"Tern-9B-FP8.basalt", 1, "FP8"},
		{"Tern-9B-BF16.basalt", 1, "BF16"},
		{"Tern-9B-F16.basalt", 1, "F16"},
		{"Osprey-70B-UD-IQ1_M.basalt", 1, "UD-IQ1_M"},
		{"Osprey-70B-IQ1_M.basalt", 1, "IQ1_M"},
		{"Osprey-70B-UD-Q4_K_XL.basalt", 1, "UD-Q4_K_XL"},
		{"Osprey-70B-Q4_K_M.basalt", 1, "Q4_K_M"},
		{"Osprey-70B-Q8_0.basalt", 1, "Q8_0"},
		{"Osprey-70B-IQ4_NL.basalt", 1, "IQ4_NL"},
		{"Heron-12B-STQ-3.000bpw.basalt", 1, "STQ-3.000bpw"},
		{"Heron-12B-EXL3-4.25bpw.basalt", 1, "EXL3-4.25bpw"},
		{"Heron-12B-4bpw.basalt", 1, "4bpw"},
		// The word before a size in bits per weight is part of the
		// quantisation only when it names a scheme.
		{"Heron-3.000bpw.basalt", 1, "3.000bpw"},
		{"Heron-UD-3.000bpw.basalt", 1, "3.000bpw"},
		{"Heron-STQ-NVFP4.basalt", 1, "NVFP4"},
		// The name is kept as it is written.
		{"tern-9b-nvfp4.basalt", 1, "nvfp4"},
		{"osprey-ud-iq1_m.BASALT", 1, "ud-iq1_m"},
		// A pack in parts ends in the part number.
		{"Osprey-70B-UD-IQ1_M-01.basalt", 3, "UD-IQ1_M"},
		{"Tern-9B-NVFP4-12.basalt", 12, "NVFP4"},
		{"Tern-9B-NVFP4-01.basalt", 1, ""},
		{"Tern-9B-NVFP4.basalt", 2, "NVFP4"},
		// No quantisation at the end of the name.
		{"Tern-9B.basalt", 1, ""},
		{"Tern-9B-Instruct.basalt", 1, ""},
		{"Tern-NVFP4-Instruct.basalt", 1, ""},
		{"Tern-9B-Q4.basalt", 1, ""},
		{"Tern-9B-Q4_K_MODEL.basalt", 1, ""},
		{"Tern-9B-FP7.basalt", 1, ""},
		{"Tern-9B-bpw.basalt", 1, ""},
		{"Tern-9B-3.bpw.basalt", 1, ""},
		{"Tern-9B-NVFP4.gguf", 1, ""},
		{"", 1, ""},
		{".basalt", 1, ""},
		{"-", 1, ""},
		// A name that is only the quantisation.
		{"NVFP4.basalt", 1, "NVFP4"},
		{"NVFP4", 1, "NVFP4"},
	}
	for _, tt := range tests {
		if got := quantFromName(tt.name, tt.parts); got != tt.want {
			t.Errorf("quantFromName(%q, %d) = %q, want %q", tt.name, tt.parts, got, tt.want)
		}
	}
}

func TestSplitFirstPartName(t *testing.T) {
	tests := []struct {
		base   string
		prefix string
		ext    string
		ok     bool
	}{
		{"Osprey-70B-01.basalt", "Osprey-70B-", ".basalt", true},
		{"Osprey-70B-UD-IQ1_M-01.BASALT", "Osprey-70B-UD-IQ1_M-", ".BASALT", true},
		{"Heron-STQ-3.000bpw-01.basalt", "Heron-STQ-3.000bpw-", ".basalt", true},
		{"Osprey-01", "Osprey-", "", true},
		{"Osprey-3.000bpw-01", "Osprey-3.000bpw-", "", true},
		{"-01.basalt", "-", ".basalt", true},
		{"Osprey-70B.basalt", "", "", false},
		{"Osprey-70B-02.basalt", "", "", false},
		{"Osprey-70B-1.basalt", "", "", false},
		{"Osprey-70B-001.basalt", "", "", false},
		{"Osprey-70B_01.basalt", "", "", false},
		{"01.basalt", "", "", false},
		{"", "", "", false},
	}
	for _, tt := range tests {
		prefix, ext, ok := splitFirstPartName(tt.base)
		if prefix != tt.prefix || ext != tt.ext || ok != tt.ok {
			t.Errorf("splitFirstPartName(%q) = %q, %q, %v, want %q, %q, %v", tt.base, prefix, ext, ok, tt.prefix, tt.ext, tt.ok)
		}
	}
}

func TestPartName(t *testing.T) {
	tests := []struct {
		index int
		want  string
	}{
		{0, "Osprey-70B-01.basalt"},
		{1, "Osprey-70B-02.basalt"},
		{9, "Osprey-70B-10.basalt"},
		{98, "Osprey-70B-99.basalt"},
	}
	for _, tt := range tests {
		if got := partName("Osprey-70B-", tt.index, ".basalt"); got != tt.want {
			t.Errorf("partName(%d) = %q, want %q", tt.index, got, tt.want)
		}
	}
}
