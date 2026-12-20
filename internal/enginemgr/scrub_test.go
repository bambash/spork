package enginemgr

import (
	"runtime"
	"testing"
)

// makeScrubber builds a scrubber from two folders, as newScrubber does, but
// without the profile of the machine.
func makeScrubber(home, profile string) scrubber {
	return scrubber{home: home, profile: profile, homeRe: pathPattern(home), profileRe: pathPattern(profile)}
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
