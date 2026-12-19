package winsys

import (
	"strings"
	"testing"
)

// The drive letters, servers, shares and folders in this file are invented.

// pathOfLength returns a path that starts with prefix and has exactly length
// characters. The path is made of folders with the name "models".
func pathOfLength(t *testing.T, prefix string, length int) string {
	t.Helper()
	path := prefix
	for len(path) < length {
		path += `models\`
	}
	path = strings.TrimSuffix(path[:length], `\`)
	for len(path) < length {
		path += "x"
	}
	if len(path) != length {
		t.Fatalf("the test path has %d characters, want %d", len(path), length)
	}
	return path
}

func TestDiskSpacePathKeepsAShortPath(t *testing.T) {
	paths := []string{
		`K:\`,
		`K:\models`,
		`K:\models\`,
		`K:/models/llm`,
		`K:\models\.\llm\..`,
		`k:\models`,
		// Paths that are not full.
		`models\llm`,
		`K:models`,
		`\models`,
		`.`,
		``,
		// Paths that are not a server and a share.
		`\\`,
		`\\server`,
		`\\server\`,
		// Paths in a form that Windows does not interpret.
		`\\?\K:\models`,
		`\\?\UNC\server\share`,
		`\\.\K:`,
	}
	for _, path := range paths {
		if got := diskSpacePath(path); got != path {
			t.Errorf("diskSpacePath(%q) = %q, want the path as it is", path, got)
		}
	}
}

func TestDiskSpacePathOfAShare(t *testing.T) {
	tests := []struct {
		name string
		path string
		want string
	}{
		{"the root of a share without the backslash", `\\server\share`, `\\server\share\`},
		{"the root of a share with the backslash", `\\server\share\`, `\\server\share\`},
		{"a folder on a share without the backslash", `\\server\share\models`, `\\server\share\models\`},
		{"a folder on a share with the backslash", `\\server\share\models\`, `\\server\share\models\`},
		{"the root of a share with slashes", `//server/share`, `//server/share\`},
		{"the root of a share with a final slash", `//server/share/`, `//server/share/`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := diskSpacePath(tt.path); got != tt.want {
				t.Errorf("diskSpacePath(%q) = %q, want %q", tt.path, got, tt.want)
			}
		})
	}
}

func TestDiskSpacePathOfALongPath(t *testing.T) {
	// The longest path that stays in the classic form, and the shortest one
	// that goes in the long form.
	short := pathOfLength(t, `K:\`, longPathFrom-1)
	long := pathOfLength(t, `K:\`, longPathFrom)
	if got := diskSpacePath(short); got != short {
		t.Errorf("a path of %d characters = %q, want the path as it is", len(short), got)
	}
	if got, want := diskSpacePath(long), `\\?\`+long; got != want {
		t.Errorf("a path of %d characters = %q, want %q", len(long), got, want)
	}

	deep := pathOfLength(t, `K:\`, 400)
	share := pathOfLength(t, `\\server\share\`, 400)
	tests := []struct {
		name string
		path string
		want string
	}{
		{"a long path on a drive", deep, `\\?\` + deep},
		{"a long path with a final backslash", deep + `\`, `\\?\` + deep},
		{"a long path with slashes", strings.ReplaceAll(deep, `\`, `/`), `\\?\` + deep},
		{"a long path with doubled separators", strings.ReplaceAll(deep, `\`, `\\`), `\\?\` + deep},
		{"a long path with elements for the same folder", `K:\.\` + deep[3:] + `\.`, `\\?\` + deep},
		{"a long path with elements for the folder above", `K:\gone\..\` + deep[3:] + `\gone\..`, `\\?\` + deep},
		{"a long path that climbs above its root", `K:\..\..\` + deep[3:], `\\?\` + deep},
		{"a long path that is the root of the drive", `K:\` + strings.Repeat(`.\`, 200), `\\?\K:\`},
		{"a long path on a share", share, `\\?\UNC\` + share[2:] + `\`},
		{"a long path on a share with a final backslash", share + `\`, `\\?\UNC\` + share[2:] + `\`},
		{"a long path that is the root of the share", `\\server\share\` + strings.Repeat(`.\`, 200), `\\?\UNC\server\share\`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := diskSpacePath(tt.path); got != tt.want {
				t.Errorf("diskSpacePath(%q) = %q, want %q", tt.path, got, tt.want)
			}
		})
	}
}

// The long form has no relative paths, and a path that has the long form
// already must not get the prefix twice.
func TestDiskSpacePathKeepsALongPathThatIsNotFull(t *testing.T) {
	deep := pathOfLength(t, `K:\`, 400)
	paths := []string{
		deep[3:],              // relative to the current folder
		`K:` + deep[3:],       // relative to the current folder of the drive
		deep[2:],              // without a drive
		`\\?\` + deep,         // the long form of a drive path
		`\\?\UNC\` + deep[3:], // the long form of a share path
		`\\.\` + deep,         // a device path
	}
	for _, path := range paths {
		if got := diskSpacePath(path); got != path {
			t.Errorf("diskSpacePath(%q) = %q, want the path as it is", path, got)
		}
	}
}

// Windows counts a path in 16-bit characters. A Go text holds some
// characters in more than one byte, and those must not count twice.
func TestDiskSpacePathCountsCharactersOfWindows(t *testing.T) {
	// Each "é" takes two bytes in the Go text and one 16-bit character.
	const letter = "é"
	short := `K:\` + strings.Repeat(letter, longPathFrom-4)
	if utf16Length(short) != longPathFrom-1 || len(short) < longPathFrom {
		t.Fatalf("the test path has %d characters in %d bytes", utf16Length(short), len(short))
	}
	if got := diskSpacePath(short); got != short {
		t.Errorf("a path of %d characters in %d bytes = %q, want the path as it is", utf16Length(short), len(short), got)
	}
	long := short + letter
	if got, want := diskSpacePath(long), `\\?\`+long; got != want {
		t.Errorf("a path of %d characters = %q, want %q", utf16Length(long), got, want)
	}
}

func TestUTF16Length(t *testing.T) {
	tests := []struct {
		text string
		want int
	}{
		{"", 0},
		{`K:\models`, 9},
		{"é", 1},
		{"模型", 2},
		{"\U0001F600", 2}, // a character outside the first 65536
		{"a\U0001F600b", 4},
	}
	for _, tt := range tests {
		if got := utf16Length(tt.text); got != tt.want {
			t.Errorf("utf16Length(%q) = %d, want %d", tt.text, got, tt.want)
		}
	}
}
