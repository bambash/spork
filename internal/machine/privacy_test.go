package machine

import (
	"os"
	"os/user"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// forbiddenWords are the words that no field of the profile may carry in its
// name: they name a thing that identifies one machine or one person.
var forbiddenWords = []string{"serial", "host", "user", "mac", "uuid", "guid", "account", "email"}

// The profile holds nothing that identifies one machine or one person.
func TestNoFieldIdentifiesAMachineOrAPerson(t *testing.T) {
	seen := map[reflect.Type]bool{}
	var walk func(path string, typ reflect.Type)
	walk = func(path string, typ reflect.Type) {
		for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice {
			typ = typ.Elem()
		}
		if typ.Kind() != reflect.Struct || seen[typ] {
			return
		}
		seen[typ] = true
		for i := range typ.NumField() {
			field := typ.Field(i)
			name := strings.ToLower(field.Name + " " + field.Tag.Get("json"))
			// The words must start a word of the name: "machine" has "mac"
			// inside, and "Disks" has no word.
			for _, word := range forbiddenWords {
				for _, part := range splitWords(field.Name) {
					if strings.EqualFold(part, word) {
						t.Errorf("%s.%s has the word %q in its name (%s)", path, field.Name, word, name)
					}
				}
			}
			walk(path+"."+field.Name, field.Type)
		}
	}
	walk("Profile", reflect.TypeFor[Profile]())
	if len(seen) < 10 {
		t.Errorf("the walk found %d types, want the whole profile", len(seen))
	}
}

// splitWords cuts a Go field name at its capital letters: "FirmwareVersion"
// gives "Firmware" and "Version".
func splitWords(name string) []string {
	var words []string
	start := 0
	for i := 1; i < len(name); i++ {
		if name[i] >= 'A' && name[i] <= 'Z' && (name[i-1] < 'A' || name[i-1] > 'Z') {
			words = append(words, name[start:i])
			start = i
		}
	}
	return append(words, name[start:])
}

func TestSplitWords(t *testing.T) {
	got := splitWords("FirmwareVersion")
	if !reflect.DeepEqual(got, []string{"Firmware", "Version"}) {
		t.Errorf("splitWords = %v", got)
	}
	if got := splitWords("MAC"); !reflect.DeepEqual(got, []string{"MAC"}) {
		t.Errorf("splitWords(MAC) = %v", got)
	}
}

// genericAccounts are the names of accounts and machines that a build server
// or a fresh system has.
var genericAccounts = []string{"administrator", "admin", "root", "user", "runner", "jenkins", "ubuntu", "docker", "builder", "build", "agent", "nobody", "system", "default", "localhost"}

var macAddress = regexp.MustCompile(`(?i)\b[0-9a-f]{2}(:[0-9a-f]{2}){5}\b|\b[0-9a-f]{2}(-[0-9a-f]{2}){5}\b`)

// The packages that the change of this package touches. A fixture in one of
// them can hold a name too. The paths are relative to this folder.
var touchedPackages = []string{".", "../winsys", "../api", "../api/apitypes"}

// userFolders match a path into the folder of a user profile. They are built
// from pieces, so this file does not match itself.
var userFolders = []*regexp.Regexp{
	regexp.MustCompile(`(?i)[\\/]` + "Users" + `[\\/]\w`),
	regexp.MustCompile(`(?i)[\\/]` + "AppData" + `\b`),
	regexp.MustCompile(`(?i)%` + "USERPROFILE" + `%`),
}

// unixHomePath matches a quoted path into /home. Package apitypes holds one
// invented path of that kind in its own tests, so only this package and
// the recorded profiles are checked for it.
var unixHomePath = regexp.MustCompile("[\"`]/" + "home" + `/\w`)

// No profile of the tests, and no Go file of the packages that the change
// touches, holds the host name or the user name of the machine that runs the
// tests, or a hardware address.
func TestFixturesHoldNothingPersonal(t *testing.T) {
	var personal []string
	if host, err := os.Hostname(); err == nil {
		personal = append(personal, host)
	}
	if current, err := user.Current(); err == nil {
		personal = append(personal, current.Username, current.Name)
		if _, name, found := strings.Cut(current.Username, `\`); found {
			personal = append(personal, name)
		}
	}
	// A name is a whole word. The accounts of a build server and of a fresh
	// system are words that the sources hold for other reasons.
	personal = slicesKeep(personal, func(text string) bool {
		return strings.TrimSpace(text) != "" && !slices.Contains(genericAccounts, strings.ToLower(text))
	})
	words := make([]*regexp.Regexp, len(personal))
	for i, name := range personal {
		words[i] = regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(name) + `\b`)
	}

	texts := map[string]string{}
	for name, profile := range profileScenarios(t) {
		texts["the profile of "+name] = toJSON(t, profile)
	}
	checked := 0
	for _, folder := range touchedPackages {
		files, err := filepath.Glob(filepath.Join(folder, "*.go"))
		if err != nil || len(files) == 0 {
			t.Fatalf("list the files of %s: %v, %d files", folder, err, len(files))
		}
		for _, file := range files {
			if filepath.Base(file) == "privacy_test.go" {
				continue
			}
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			texts[file] = string(data)
			checked++
		}
	}
	if checked < 20 {
		t.Errorf("the test read %d files, want the files of every touched package", checked)
	}
	for where, text := range texts {
		for _, word := range words {
			if word.MatchString(text) {
				t.Errorf("%s holds the host name or the user name of this machine", where)
			}
		}
		if macAddress.MatchString(text) {
			t.Errorf("%s holds a hardware address", where)
		}
		for _, folder := range userFolders {
			if folder.MatchString(text) {
				t.Errorf("%s holds a path into a user profile (%s)", where, folder)
			}
		}
		ownFile := !strings.ContainsAny(where, `/\`)
		if (ownFile || strings.HasPrefix(where, "the profile")) && unixHomePath.MatchString(text) {
			t.Errorf("%s holds a path into /home", where)
		}
	}
	// The recorded profile has no key of a forbidden kind either.
	for where, text := range texts {
		if strings.HasPrefix(where, "the profile") {
			for _, word := range forbiddenWords {
				if strings.Contains(strings.ToLower(text), `"`+word) {
					t.Errorf("%s has a key that starts with %q", where, word)
				}
			}
		}
	}
}

// The check of the paths finds what it is for.
func TestUserFolderPatterns(t *testing.T) {
	bad := []string{`C:\` + `Users\someone\x`, `/Users/someone`, `x\` + `AppData\Local`, `%` + `USERPROFILE` + `%\x`}
	if !unixHomePath.MatchString(`"/` + `home/someone/x"`) {
		t.Error("the /home pattern does not match a quoted path")
	}
	good := []string{`K:\spork-home`, `M:\models`, `\\example-server\models`, "/home", "/home/of/spork"[:5]}
	for _, text := range bad {
		matched := false
		for _, folder := range userFolders {
			matched = matched || folder.MatchString(text)
		}
		if !matched {
			t.Errorf("no pattern matches %q", text)
		}
	}
	for _, text := range good {
		for _, folder := range userFolders {
			if folder.MatchString(text) {
				t.Errorf("the pattern %s matches %q", folder, text)
			}
		}
	}
}

// slicesKeep returns the texts for which keep is true.
func slicesKeep(texts []string, keep func(string) bool) []string {
	var kept []string
	for _, text := range texts {
		if keep(text) {
			kept = append(kept, text)
		}
	}
	return kept
}
