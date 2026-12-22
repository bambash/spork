package enginemgr

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// makeScrubber builds a scrubber from two folders, as newScrubber does, but
// without the profile of the machine.
func makeScrubber(home, profile string) scrubber {
	return scrubber{home: home, profile: profile, homeRe: pathPattern(home), profileRe: profilePattern(profile)}
}

func TestScrub(t *testing.T) {
	s := makeScrubber("C:/Invented/spork-home", "C:/Invented")
	// On Windows the letter case does not count; elsewhere it does.
	upper := "c:\\invented\\SPORK-HOME\\cache"
	upperWant := "<spork home>\\cache"
	if runtime.GOOS != "windows" {
		upper, upperWant = "C:\\Invented\\spork-home\\cache", "<spork home>\\cache"
	}
	cases := []struct{ name, in, want string }{
		{"home with forward slashes", "reading C:/Invented/spork-home/cache", "reading <spork home>/cache"},
		{"home with back slashes", `reading C:\Invented\spork-home\cache`, `reading <spork home>\cache`},
		{"home with mixed slashes", `reading C:/Invented\spork-home/cache`, `reading <spork home>/cache`},
		{"home in another letter case", upper, upperWant},
		{"profile folder", `open C:\Invented\Docs\file.txt`, `open <home>\Docs\file.txt`},
		{"profile folder with forward slashes", "open C:/Invented/Docs", "open <home>/Docs"},
		{"address with a password", "fetch https://user:secret@proxy.example:8080/x", "fetch https://proxy.example:8080/x"},
		{"address with a user only", "fetch https://user@host.example/x", "fetch https://host.example/x"},
		{"no secret and no folder", "Installed 12 packages", "Installed 12 packages"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := s.scrub(tc.in); got != tc.want {
				t.Errorf("scrub(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestScrubSkipsAShortFolder(t *testing.T) {
	s := makeScrubber("C:", "C:")
	if got := s.scrub("reading C:\\cache"); got != "reading C:\\cache" {
		t.Errorf("scrub = %q, want the text unchanged: a folder of less than four characters is not replaced", got)
	}
}

func TestScrubOfAnEmptyScrubber(t *testing.T) {
	var s scrubber
	if got := s.scrub("https://user:pw@host.example"); got != "https://host.example" {
		t.Errorf("scrub = %q, want the address cut", got)
	}
}

// TestScrubPathShapes checks the shapes of a path that the doctor and uv can
// print. The names are invented. The messages name the case only, so a
// failure does not print a path.
func TestScrubPathShapes(t *testing.T) {
	s := makeScrubber("C:/Users/Ana Example/AppData/Local/Spork", "C:/Users/Ana Example")
	cases := []struct{ name, in, want string }{
		{"single backslashes, space in a folder", `open C:\Users\Ana Example\Docs\a.txt now`, `open <home>\Docs\a.txt now`},
		{"doubled backslashes in JSON", `"path": "C:\\Users\\Ana Example\\AppData\\Local\\Spork\\engines\\x",`, `"path": "<spork home>\\engines\\x",`},
		{"forward slashes", `open C:/Users/Ana Example/Docs/a.txt`, `open <home>/Docs/a.txt`},
		{"in quotes", `open "C:\Users\Ana Example\Docs" now`, `open "<home>\Docs" now`},
		{"ends a JSON string", `"dir": "C:\\Users\\Ana Example"`, `"dir": "<home>"`},
		{"extended prefix in JSON", `"\\\\?\\C:\\Users\\Ana Example\\x"`, `"\\\\?\\<home>\\x"`},
		{"WSL path of a Windows drive", `open /mnt/c/Users/Ben/tools/lib.so now`, `open /mnt/c/Users/<user>/tools/lib.so now`},
		{"WSL path, space in the name", `open /mnt/c/Users/Ben Other/x`, `open /mnt/c/Users/<user>/x`},
		{"WSL path, text after it", `cannot use /mnt/c/Users/Ben for /opt/x`, `cannot use /mnt/c/Users/<user> for /opt/x`},
		{"WSL path before a colon", `cannot open /mnt/c/Users/Ben: denied`, `cannot open /mnt/c/Users/<user>: denied`},
		{"short form in JSON", `"C:\\Users\\ANAEXA~1\\AppData\\Local\\Temp"`, `"C:\\Users\\<user>\\AppData\\Local\\Temp"`},
		{"other profile ends a JSON string", `"C:\\Users\\Ben Other"`, `"C:\\Users\\<user>"`},
		{"two paths", `C:\Users\Ben and C:\Users\Cleo\x`, `C:\Users\<user> and C:\Users\<user>\x`},
		{"a web address", `https://example.invalid/users/ben`, `https://example.invalid/users/ben`},
		{"a system path", `cuBLAS 13 (/usr/local/cuda/lib/libcublas.so.13)`, `cuBLAS 13 (/usr/local/cuda/lib/libcublas.so.13)`},
		{"WSL name with a JSON escape", `"cache": "/mnt/c/Users/Bj\u00f6rn/AppData",`, `"cache": "/mnt/c/Users/<user>/AppData",`},
		{"Windows name with a JSON escape", `C:\\Users\\Zo\u00eb\\x`, `C:\\Users\\<user>\\x`},
		{"drive letter after a JSON line break", `"message": "tried:\nC:\\Users\\Ben\\x"`, `"message": "tried:\nC:\\Users\\<user>\\x"`},
		{"drive letter at the start of the text", `C:\Users\Ben\x`, `C:\Users\<user>\x`},
		{"apostrophe inside a name, before a separator", `C:\Users\O'Brien\x`, `C:\Users\<user>\x`},
		{"apostrophe inside a name, before a colon", `C:\Users\O'Brien: denied`, `C:\Users\<user>: denied`},
		{"single quotes around a path", `'C:\Users\Ben'`, `'C:\Users\<user>'`},
		{"longer name than the profile", `C:\Users\Anabel Smith\x`, `C:\Users\<user>\x`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := s.scrub(tc.in); got != tc.want {
				t.Errorf("case %q: the scrubbed text is not the wanted one", tc.name)
			}
		})
	}
}

// TestScrubProfileBoundary checks that a profile name matches only as a whole
// name. The names are invented.
func TestScrubProfileBoundary(t *testing.T) {
	s := makeScrubber("C:/Invented/spork-home", "C:/Users/Ana")
	cases := []struct{ name, in, want string }{
		{"profile followed by a separator", `C:\Users\Ana\x`, `<home>\x`},
		{"profile in quotes", `"C:\\Users\\Ana"`, `"<home>"`},
		{"profile followed by a space", `C:\Users\Ana and more`, `<home> and more`},
		{"longer name, quoted", `"C:\\Users\\Anabel Smith\\x"`, `"C:\\Users\\<user>\\x"`},
		{"longer name, unquoted, with a space", `C:\Users\Anabel Smith\x`, `C:\Users\<user>\x`},
		{"longer name, with a letter after the profile", `C:\Users\Anabel\x`, `C:\Users\<user>\x`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := s.scrub(tc.in); got != tc.want {
				t.Errorf("case %q: the scrubbed text is not the wanted one", tc.name)
			}
		})
	}
}

func TestScrubUNCProfile(t *testing.T) {
	s := makeScrubber("C:/Invented/spork-home", `\\files.example\people\Ana`)
	if got := s.scrub(`\\files.example\people\Ana\x`); got != `<home>\x` {
		t.Errorf("case %q: the scrubbed text is not the wanted one", "UNC profile")
	}
	if got := s.scrub(`"\\\\files.example\\people\\Ana\\x"`); got != `"<home>\\x"` {
		t.Errorf("case %q: the scrubbed text is not the wanted one", "UNC profile in JSON")
	}
}

func TestScrubLinuxHome(t *testing.T) {
	s := makeScrubber("/home/ana/.local/share/spork", "/home/ana")
	in := "at /home/ana/.local/share/spork/engines and /home/ana/x"
	if got := s.scrub(in); got != "at <spork home>/engines and <home>/x" {
		t.Errorf("case %q: the scrubbed text is not the wanted one", "Linux home")
	}
}

// TestScrubEscapedLetter checks a profile name with a letter outside ASCII,
// in its plain form and in the escape that a JSON encoder may write.
func TestScrubEscapedLetter(t *testing.T) {
	s := makeScrubber("C:/Invented/spork-home", "C:/Users/Zoë")
	if got := s.scrub(`"C:\\Users\\Zo\u00eb\\x"`); got != `"<home>\\x"` {
		t.Errorf("case %q: the scrubbed text is not the wanted one", "escaped letter")
	}
	if got := s.scrub(`C:\Users\Zoë\x`); got != `<home>\x` {
		t.Errorf("case %q: the scrubbed text is not the wanted one", "plain letter")
	}
}

// TestJoinDetail checks the order and the bounds of the detail of a failure.
func TestJoinDetail(t *testing.T) {
	s := makeScrubber("C:/Invented/spork-home", "C:/Users/Ana Example")
	numbered := func(n int, size int) []string {
		var out []string
		for i := 1; i <= n; i++ {
			line := fmt.Sprintf("%02d ", i)
			out = append(out, line+strings.Repeat("x", size-len(line)))
		}
		return out
	}
	check := func(i int) string { return fmt.Sprintf("Failed check c%d: an invented problem", i) }

	t.Run("no checks give the last lines", func(t *testing.T) {
		lines := numbered(30, 20)
		want := strings.Join(lines[10:], "\n")
		if got := s.joinDetail(nil, lines); got != want {
			t.Errorf("case %q: the detail is not the wanted one", "no checks")
		}
	})
	t.Run("two checks come before the last lines", func(t *testing.T) {
		lines := numbered(30, 20)
		checks := []string{check(1), check(2)}
		want := strings.Join(slices.Concat(checks, lines[12:]), "\n")
		if got := s.joinDetail(checks, lines); got != want {
			t.Errorf("case %q: the detail is not the wanted one", "two checks")
		}
	})
	t.Run("ten checks leave the first eight", func(t *testing.T) {
		var checks []string
		for i := 1; i <= 10; i++ {
			checks = append(checks, check(i))
		}
		tail := numbered(2, 20)
		want := strings.Join(slices.Concat(checks[:8], tail), "\n")
		if got := s.joinDetail(checks, tail); got != want {
			t.Errorf("case %q: the detail is not the wanted one", "ten checks")
		}
	})
	t.Run("one check and long lines stay within the bounds", func(t *testing.T) {
		lines := numbered(20, 400)
		got := s.joinDetail([]string{check(1)}, lines)
		if len(got) > maxDetailBytes {
			t.Errorf("case %q: the detail is %d bytes, more than the bound", "long lines", len(got))
		}
		if !strings.HasPrefix(got, check(1)) {
			t.Errorf("case %q: the detail does not start with the check", "long lines")
		}
		if !strings.HasSuffix(got, cut(lines[19], maxTailLine)) {
			t.Errorf("case %q: the detail does not end with the newest line", "long lines")
		}
	})
	t.Run("a check with a doubled-backslash profile holds no name", func(t *testing.T) {
		got := s.joinDetail([]string{`Failed check driver: C:\\Users\\Ana Example\\x`}, []string{"last line"})
		if strings.Contains(got, "Ana") {
			t.Errorf("case %q: the detail holds the name of the profile", "profile in a check")
		}
	})
}
