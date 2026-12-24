package bench

import (
	"fmt"
	"math"
	"net/netip"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/units"
	"github.com/bambash/spork/internal/version"
)

// MaxReportRuns is the most saved runs that one device report holds.
const MaxReportRuns = 10

// MaxFormURLBytes is the longest form address that a report gives. GitHub
// and browsers take longer addresses; this limit leaves a wide margin.
const MaxFormURLBytes = 6000

// DeviceFormURL is the address of a new issue of the public Spork
// repository. The report adds the form and its fields to it.
const DeviceFormURL = "https://github.com/bambash/spork/issues/new"

// DeviceFormTemplate is the file name of the device report form in
// .github/ISSUE_TEMPLATE.
const DeviceFormTemplate = "device.yml"

// The texts of a fact or a cell that has no value.
const (
	notRead       = "Not read"
	notRecorded   = "Not recorded"
	notMeasured   = "Not measured"
	noneFound     = "None found"
	noResults     = "No benchmark results."
	doctorNotRun  = "Doctor did not run."
	allChecksPass = "Every check passed."
	// caseConversation and casePrompt name the cases of the suite that the
	// report reads.
	caseConversation = "conversation"
	casePromptLong   = "prompt-2000"
	casePromptShort  = "prompt-500"
	// engineDefaults is the launch settings text of an instance without
	// settings of its own.
	engineDefaults = "engine defaults"
	// thisMachine is the cell of a result that was measured on this machine.
	thisMachine = "This machine"
	// firstResultsKind is the cell of the first result when Spork could not
	// read this machine, so the first result stands in for it.
	firstResultsKind = "Same as the first result"
	// differentMachine and differentSetup start the cell of a result that
	// differs. They are the words of the Bench page, in the singular.
	differentMachine = "Different machine"
	differentSetup   = "Different system or memory"
	// otherRunsNote stands above a table that has the column Machine.
	otherRunsNote = "Some results are from another machine, or from another system or memory. " +
		"The column **Machine** compares each result with the machine of this report."
	// otherRunsUnread stands there when Spork could not read this machine.
	otherRunsUnread = "Some results are from different machines, or from a different system or memory. " +
		"Spork could not read this machine, so the column **Machine** compares each result with the first one."
)

// withheld replaces a value that the cleaner does not pass.
const withheld = "(withheld)"

// unreadNames is the line at the top of a report that has no private word to
// hold back: no source of the names of this machine gave one.
const unreadNames = "Spork could not read the names of this machine. Read the report before you post it."

// withheldNote explains the mark in a report that holds it.
const withheldNote = withheld + " stands for a value that Spork left out, because it can hold a name of this machine or its user, a path, an address, or a key."

// ReportRun is one saved run of a report, with the load time of its
// instance as the fleet lists it now.
type ReportRun struct {
	// Run is the saved run. Its state is done.
	Run apitypes.BenchRun
	// LoadSeconds is the load time of the instance that the run measured,
	// as the fleet still lists it. It is nil when the fleet no longer lists
	// the instance. The report uses it only when the run has no stored load
	// time in Run.Target.LoadSeconds.
	LoadSeconds *float64
}

// ReportInput is everything that a report holds. A part that the daemon
// could not read is nil.
type ReportInput struct {
	// Now is the time of the report. Only its UTC date is written.
	Now time.Time
	// Profile is the machine profile, or nil.
	Profile *apitypes.MachineProfile
	// Version is the build of the daemon.
	Version version.Info
	// Engines are the engines of the daemon, or nil.
	Engines *apitypes.EnginesResponse
	// Runs are the runs of the report, in the order of the request.
	Runs []ReportRun
	// Doctor is the last report of Doctor, or nil.
	Doctor *apitypes.DoctorReport
	// Private are the words that the report must not hold: the user name,
	// the full name, the host name and its short form, and the name of the
	// home folder.
	Private []string
}

// RenderReport writes the device report. It copies only the facts that
// the allow-list of this file names, and it withholds every value that
// looks private (see cleaner).
func RenderReport(in ReportInput) apitypes.BenchReport {
	c := newCleaner(in.Private)

	device := deviceText(in, c)
	gpu := gpuText(in.Profile, c)
	// The system row names the system that the report was made on. The
	// form keeps the field ID "windows" for the issue form, and gets the same
	// value.
	systemLabel, system := systemRow(in.Profile, in.Version, c)
	osName := "Windows"
	if systemOS(in.Profile, in.Version) == apitypes.MachineOSLinux {
		osName = "Linux"
	}
	memory := memoryText(in.Profile, osName)
	driver := driverText(in.Profile, c)
	spork := sporkText(in.Version, c)
	engines := enginesText(in.Engines, c)
	facts := [][2]string{
		{"Device", device},
		{"GPU", gpu},
		{"Memory", memory},
		{"NVIDIA driver", driver},
		{systemLabel, system},
		{"Spork", spork},
		{"Engines", engines},
	}

	benchBody := benchmarkBody(in, c)
	doctorBody := doctorBody(in.Doctor, c)

	var table strings.Builder
	table.WriteString("| Fact | Value |\n|---|---|\n")
	for i, f := range facts {
		if i > 0 {
			table.WriteString("\n")
		}
		fmt.Fprintf(&table, "| %s | %s |", f[0], cell(orText(f[1], notRead)))
	}

	intro := "Spork wrote this report on " + in.Now.UTC().Format("2006-01-02") +
		" from what it knows of this machine. Spork sends it nowhere. " +
		"It holds no user name, host name, serial number, or path."
	head := c.guard("## Spork device report\n\n" + intro)
	body := c.guard(strings.Join([]string{
		table.String(),
		"### Benchmark results\n\n" + benchBody,
		"### Doctor\n\n" + doctorBody,
	}, "\n\n"))
	parts := []string{head}
	if strings.Contains(head+body, withheld) {
		parts = append(parts, withheldNote)
	}
	parts = append(parts, body)
	// Without a word of this machine, the cleaner can miss a name: the owner
	// is told to read the text, at its top.
	if len(c.words) == 0 {
		parts = append([]string{unreadNames}, parts...)
	}
	markdown := strings.Join(parts, "\n\n") + "\n"

	fields := url.Values{}
	fields.Set("template", DeviceFormTemplate)
	fields.Set("title", c.guard("Device report: "+orText(device, notRead)))
	fields.Set("device", c.guard(orText(device, notRead)))
	fields.Set("memory", c.guard(orText(memory, notRead)))
	fields.Set("driver", c.guard(orText(driver, notRead)))
	fields.Set("windows", c.guard(orText(system, notRead)))
	fields.Set("version", c.guard(orText(spork, notRead)))
	fields.Set("speeds", c.guard(benchBody))
	fields.Set("doctor", c.guard(doctorBody))
	explainMark(fields)

	complete := true
	link := formURL(fields)
	if len(link) > MaxFormURLBytes {
		complete = false
		fields.Del("speeds")
		fields.Del("doctor")
		explainMark(fields)
		link = formURL(fields)
		if len(link) > MaxFormURLBytes {
			link = DeviceFormURL + "?template=" + DeviceFormTemplate
		}
	}
	return apitypes.BenchReport{Markdown: markdown, FormURL: link, FormComplete: complete}
}

// formURL returns the device report form with the fields in its query.
func formURL(fields url.Values) string {
	return DeviceFormURL + "?" + fields.Encode()
}

// explainMark adds the explanation of the mark to the fields of the form when
// one of them holds the mark. The text stands once: after the benchmark
// results, or after the Doctor findings when only they hold the mark.
func explainMark(fields url.Values) {
	held := false
	for key := range fields {
		held = held || strings.Contains(fields.Get(key), withheld)
	}
	if !held {
		return
	}
	key := "speeds"
	if !strings.Contains(fields.Get("speeds"), withheld) && strings.Contains(fields.Get("doctor"), withheld) {
		key = "doctor"
	}
	text := withheldNote
	if before := fields.Get(key); before != "" {
		text = before + "\n\n" + withheldNote
	}
	fields.Set(key, text)
}

// Sources are the functions that read the names of this machine and this
// user. A test passes its own, so that no test reads the real names.
type Sources struct {
	// Hostname returns the host name of the machine.
	Hostname func() (string, error)
	// CurrentUser returns the user that runs the daemon.
	CurrentUser func() (*user.User, error)
	// HomeDir returns the home folder of the user.
	HomeDir func() (string, error)
}

// DefaultSources returns the sources of this machine and this user.
func DefaultSources() Sources {
	return Sources{Hostname: os.Hostname, CurrentUser: user.Current, HomeDir: os.UserHomeDir}
}

// SystemPrivateWords returns the words of this machine and this user that
// a report must not hold, read from DefaultSources. See PrivateWordsFrom.
func SystemPrivateWords() []string {
	return PrivateWordsFrom(DefaultSources())
}

// PrivateWordsFrom returns the words that a report must not hold: the host
// name and its short form, the user name (with and without its domain), the
// full name and each of its words of three letters or more, and the last
// element of the home folder. It leaves out empty words, words without a
// letter or digit, and duplicates. A source that fails or gives nothing is
// left out, so the result is empty when no source gives a word.
func PrivateWordsFrom(src Sources) []string {
	var out []string
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || !strings.ContainsFunc(s, isWordRune) || slices.Contains(out, s) {
			return
		}
		out = append(out, s)
	}
	if src.Hostname != nil {
		if host, err := src.Hostname(); err == nil {
			host = strings.TrimSuffix(strings.TrimSpace(host), ".")
			add(host)
			// The full name stays first: guard replaces the words in order, and a
			// short form replaced first leaves the rest of the name in the text.
			if _, err := netip.ParseAddr(host); err != nil {
				if short, rest, dotted := strings.Cut(host, "."); dotted {
					// Digits alone name no machine, and they would withhold numbers.
					if strings.ContainsFunc(short, unicode.IsLetter) {
						add(short)
					}
					if strings.Contains(rest, ".") {
						add(rest)
					}
				}
			}
		}
	}
	if src.CurrentUser != nil {
		if u, err := src.CurrentUser(); err == nil && u != nil {
			add(u.Username)
			// The part before the separator is the domain, or the machine name
			// of a local account.
			if i := strings.LastIndex(u.Username, `\`); i >= 0 {
				add(u.Username[:i])
				add(u.Username[i+1:])
			}
			add(u.Name)
			for _, w := range strings.Fields(u.Name) {
				if utf8.RuneCountInString(w) >= 3 {
					add(w)
				}
			}
		}
	}
	if src.HomeDir != nil {
		if home, err := src.HomeDir(); err == nil {
			add(filepath.Base(home))
		}
	}
	return out
}

// isWordRune reports whether r is a letter or a digit. A private word must
// hold one, so that a separator alone never matches.
func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

// maxGuardPasses bounds the passes that guard makes over one private word.
const maxGuardPasses = 10

// The patterns that mark a value as a path, a MAC address or an environment
// variable.
var (
	drivePattern  = regexp.MustCompile(`(?i)^[a-z]:`)
	rootedPattern = regexp.MustCompile(`(^|\s)~?/\S`)
	macPattern    = regexp.MustCompile(`(?i)\b[0-9a-f]{2}([:-][0-9a-f]{2}){5}\b`)
	cellReplacer  = strings.NewReplacer("\r", " ", "\n", " ", "|", `\|`)

	// envVarPattern matches a variable of the Windows command line, such as
	// %USERPROFILE% or %ProgramFiles(x86)%. The name starts with a letter or "_"
	// and holds no space, so "50% to 60%" does not match.
	envVarPattern = regexp.MustCompile(`%[A-Za-z_][^%\s]*%`)
	// delayedVarPattern matches the other form of such a variable: !NAME!.
	delayedVarPattern = regexp.MustCompile(`![A-Za-z_][^!\s]*!`)
	// userHomePattern matches the home folder of a named user, such as
	// "~name/models". The name starts with a letter or "_", so "~110/s" does not
	// match.
	userHomePattern = regexp.MustCompile(`~[\p{L}_][\p{L}\p{N}._-]*/`)

	// driveInPattern matches a drive letter and a separator anywhere in a value,
	// such as "x:/" or "C:\".
	driveInPattern = regexp.MustCompile(`(?i)[a-z]:[/\\]`)
	// doubleSlashPattern matches a token that starts with "//", such as a network
	// path.
	doubleSlashPattern = regexp.MustCompile(`(^|\s)//`)
	// rootedInPattern matches "/" or "~/" anywhere in a value, when it starts the
	// value or follows a character that is not a letter or a digit, and a letter,
	// a digit, "." or "_" follows it. "tokens/s" and "n/a" do not match.
	rootedInPattern = regexp.MustCompile(`(^|[^\p{L}\p{N}])~?/[\p{L}\p{N}._]`)
	// emailPattern matches a mail address.
	emailPattern = regexp.MustCompile(`[^\s@]+@[^\s@]+\.[A-Za-z]{2,}`)
	// dottedQuadPattern matches four numbers with dots between them, anywhere in
	// a value. The numbers are not part of a longer number or version.
	dottedQuadPattern = regexp.MustCompile(`(^|[^0-9.])([0-9]{1,3}\.){3}[0-9]{1,3}($|[^0-9.]|\.($|[^0-9]))`)
)

// The patterns that mark a value as a key. A key prefix counts only when at
// least 16 letters and digits follow it without a separator, so a model name
// that starts with the same letters passes.
var (
	// shellVarPattern matches a variable of a shell, such as $HOME, ${HOME},
	// $env:HOME or $(pwd). A path often follows it.
	shellVarPattern  = regexp.MustCompile(`\$[({]?[A-Za-z_]`)
	keyPrefixPattern = regexp.MustCompile(`(^|[^A-Za-z0-9])` +
		`(hf_|sk-|gh[oprsu]_|github_pat_|glpat-|nvapi-|spork_|xox[abprs]-|AKIA|AIza|eyJ)` +
		`[A-Za-z0-9_-]*[A-Za-z0-9]{16}`)
	// keyPrefixInPattern matches the prefixes that count after a letter or a
	// digit too. The others can end a word: "disk-" ends with "sk-".
	keyPrefixInPattern = regexp.MustCompile(
		`(hf_|gh[oprsu]_|github_pat_|glpat-|nvapi-|xox[abprs]-|AIza)` +
			`[A-Za-z0-9_-]*[A-Za-z0-9]{16}`)
	alnumRunPattern = regexp.MustCompile(`[A-Za-z0-9]+`)
	digitRunPattern = regexp.MustCompile(`[0-9]+`)
	// nameWordPattern matches a word of a name. Random text can hold one too, so
	// changesOften judges a run as well (D1535).
	nameWordPattern = regexp.MustCompile(`[a-z]{6}`)
	// base64RunPattern matches a run of the characters of standard base64. A
	// model ID with one "/" is such a run too.
	base64RunPattern = regexp.MustCompile(`[A-Za-z0-9+/]+`)
	// sporkKeyPattern matches a gateway key of Spork: its prefix and 43
	// characters of unpadded base64url, the encoding of 32 random bytes (see
	// KeyPrefix and Create in internal/gateway/keys.go). Its "-" and "_" can
	// split the body into runs too short for keyPrefixPattern, so this exact
	// form is matched too. The package does not import internal/gateway.
	sporkKeyPattern = regexp.MustCompile(`spork_[A-Za-z0-9_-]{43}`)
)

const (
	digits       = "0123456789"
	smallLetters = "abcdefghijklmnopqrstuvwxyz"
	bigLetters   = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	// keyRunLength is the shortest run of letters and digits that counts as a
	// key without a known prefix.
	keyRunLength = 24
	// base64RunLength is the shortest run with "+" and "/" that counts as a key:
	// the length of 24 bytes in base64.
	base64RunLength = 32
	// A run changes often from 13 groups of one kind of character for each 25
	// characters. Random text has about 16. The long model names of the tests
	// have at most 13 (D1535).
	oftenGroups     = 13
	oftenCharacters = 25
	// settingKeyRunLength is that length for the value of a launch setting. No
	// launch setting needs a checksum or a long name.
	settingKeyRunLength = 16
)

// looksLikeKey reports whether a value holds a text that looks like a key: a
// known key prefix, the exact form of a gateway key of Spork, or a long run of
// characters that looks random. A checksum and a commit ID have letters of one
// case, so they pass. So does a key of that form. D1535 names each form of a key
// that passes.
func looksLikeKey(s string) bool {
	if keyPrefixPattern.MatchString(s) || keyPrefixInPattern.MatchString(s) || sporkKeyPattern.MatchString(s) {
		return true
	}
	for _, run := range alnumRunPattern.FindAllString(s, -1) {
		if len(run) >= keyRunLength && (hasDigitGroups(run) || changesOften(run)) {
			return true
		}
	}
	for _, run := range base64RunPattern.FindAllString(s, -1) {
		if len(run) >= base64RunLength && changesOften(run) {
			return true
		}
	}
	return false
}

// hasEachKind reports whether a run holds small letters, big letters and digits.
func hasEachKind(run string) bool {
	return strings.ContainsAny(run, smallLetters) && strings.ContainsAny(run, bigLetters) && strings.ContainsAny(run, digits)
}

// hasDigitGroups reports whether a run holds letters of both cases, at least
// three groups of digits, and no word of a name.
func hasDigitGroups(run string) bool {
	return hasEachKind(run) && len(digitRunPattern.FindAllString(run, -1)) >= 3 && !nameWordPattern.MatchString(run)
}

// changesOften reports whether a run holds letters of both cases and digits,
// and goes from one kind of character to another as often as random text does.
func changesOften(run string) bool {
	if !hasEachKind(run) {
		return false
	}
	groups := 1
	for i := 1; i < len(run); i++ {
		if kindOf(run[i]) != kindOf(run[i-1]) {
			groups++
		}
	}
	return groups*oftenCharacters >= len(run)*oftenGroups
}

// kindOf returns a small letter, a big letter, a digit or "+" for the kind of
// character that b is. "+" stands for every other character.
func kindOf(b byte) byte {
	switch {
	case b >= 'a' && b <= 'z':
		return 'a'
	case b >= 'A' && b <= 'Z':
		return 'A'
	case b >= '0' && b <= '9':
		return '0'
	default:
		return '+'
	}
}

// settingLooksLikeKey reports whether the value of a launch setting looks like
// a key: a run of 16 or more letters and digits that holds both. The rule is
// stricter than looksLikeKey. A shorter key passes, which is a known limit.
func settingLooksLikeKey(s string) bool {
	for _, run := range alnumRunPattern.FindAllString(s, -1) {
		if len(run) >= settingKeyRunLength && strings.ContainsAny(run, digits) && strings.Trim(run, digits) != "" {
			return true
		}
	}
	return false
}

// The strict forms of the fields that Spork reads from the system. A value
// that has one of these forms, and holds no private word, is written as it is.
// Any other value goes through text. A kernel release with four parts has a
// suffix; a bare four-part number is an address, and stays withheld.
var (
	kernelForms = []*regexp.Regexp{
		regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`),
		regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(\.[0-9]+)?-[A-Za-z0-9._+]+(-[A-Za-z0-9._+]+)*$`),
	}
	driverForms = []*regexp.Regexp{
		regexp.MustCompile(`^[0-9]+\.[0-9]+(\.[0-9]+)?$`),
	}
	engineVersionForms = []*regexp.Regexp{
		regexp.MustCompile(`^[A-Za-z][0-9]+(\.[0-9]+)*$`),
		regexp.MustCompile(`^[0-9]+\.[0-9]+(\.[0-9]+)?$`),
	}
)

// strictText cleans a value of a field that Spork reads from the system. A
// value that matches one of the forms is written as it is, unless a private
// word is in it. Any other value goes through text.
func (c cleaner) strictText(s string, forms []*regexp.Regexp) string {
	s = strings.Join(strings.Fields(s), " ")
	for _, form := range forms {
		if form.MatchString(s) && !c.holdsWord(s) {
			return s
		}
	}
	return c.text(s)
}

// holdsWord reports whether a value holds one of the private words.
func (c cleaner) holdsWord(s string) bool {
	for _, w := range c.words {
		if w.MatchString(s) {
			return true
		}
	}
	return false
}

// The parts of a whole-word pattern. Only a letter or a digit is a word
// character, so "_", "-" and "." separate words: a private word joined to
// "_finetune" is found. A private word inside a longer run of letters is not
// found, which is a known limit.
const (
	privateWordStart = `(^|[^\p{L}\p{N}])`
	privateWordEnd   = `($|[^\p{L}\p{N}])`
)

// plainTokenPattern matches a launch-setting value that is a plain token: 1 to
// 32 characters, each a letter, a digit, ".", "+", "-", "_" or ":". It holds no
// separator of a path, so it cannot be a path.
var plainTokenPattern = regexp.MustCompile(`^[A-Za-z0-9.+_:-]{1,32}$`)

// cleaner withholds private values.
type cleaner struct{ words []*regexp.Regexp }

// newCleaner returns a cleaner for the private words. A blank word is
// skipped.
func newCleaner(private []string) cleaner {
	var c cleaner
	for _, w := range private {
		if strings.TrimSpace(w) == "" {
			continue
		}
		c.words = append(c.words, wordPattern(w))
	}
	return c
}

// wordPattern matches a private word as a whole word, without regard to case.
func wordPattern(word string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)` + privateWordStart + regexp.QuoteMeta(word) + privateWordEnd)
}

// text cleans one value. It returns the value as one line of single spaces,
// "" for an empty value, and withheld for a value that looks private.
func (c cleaner) text(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return ""
	}
	if c.withholds(s) {
		return withheld
	}
	return s
}

// withholds reports whether a cleaned value looks private: a path, a home
// folder, a MAC address, an environment variable, a network address, a mail
// address, a key, or a private word.
func (c cleaner) withholds(s string) bool {
	if strings.Contains(s, `\`) || drivePattern.MatchString(s) || rootedPattern.MatchString(s) ||
		driveInPattern.MatchString(s) || doubleSlashPattern.MatchString(s) || rootedInPattern.MatchString(s) ||
		envVarPattern.MatchString(s) || delayedVarPattern.MatchString(s) || userHomePattern.MatchString(s) ||
		shellVarPattern.MatchString(s) || macPattern.MatchString(s) ||
		emailPattern.MatchString(s) || holdsNetworkAddress(s) || looksLikeKey(s) {
		return true
	}
	for _, w := range c.words {
		if w.MatchString(s) {
			return true
		}
	}
	return false
}

// holdsNetworkAddress reports whether a value holds an IP address anywhere in
// it, with or without a port. The rule fails closed: a dotted quad of four
// numbers is an address even when it sits in a longer text, such as
// "vm_192.0.2.7". So is a version of four numbers, such as "1.2.3.4", because
// it has the form of an address. The fields that Spork reads from the system
// have their own strict forms (see strictText), so a kernel release of four
// parts with a suffix still shows.
func holdsNetworkAddress(s string) bool {
	if dottedQuadPattern.MatchString(s) {
		return true
	}
	tokens := strings.FieldsFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune("()[]{}<>,;=|/\"'`@", r)
	})
	for _, token := range tokens {
		token = strings.TrimRight(token, ".!?")
		// An address followed by a colon, such as "192.0.2.7:", ends a sentence
		// or a label. A double colon ends an IPv6 address and stays.
		if strings.HasSuffix(token, ":") && !strings.HasSuffix(token, "::") {
			token = strings.TrimSuffix(token, ":")
		}
		if _, err := netip.ParseAddr(token); err == nil {
			return true
		}
		if _, err := netip.ParseAddrPort(token); err == nil {
			return true
		}
	}
	return false
}

// guard replaces every private word in a text with withheld. It repeats the
// pass, because two matches that share a separator are found one at a time.
func (c cleaner) guard(s string) string {
	for _, w := range c.words {
		for range maxGuardPasses {
			next := w.ReplaceAllString(s, "${1}"+withheld+"${2}")
			if next == s {
				break
			}
			s = next
		}
	}
	return s
}

// cell makes a value fit a table cell: a line break becomes a space, and a
// bar is escaped.
func cell(s string) string {
	return cellReplacer.Replace(s)
}

// orText returns s, or fallback when s is empty.
func orText(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

// deviceText names the device of the report. It is the first of these that is
// not empty: the maker and model of the profile, the GPU of the profile, the
// maker and product of the first run, and the GPU of the first run.
func deviceText(in ReportInput, c cleaner) string {
	if in.Profile != nil && in.Profile.Device != nil {
		if text := deviceName(in.Profile.Device.Maker, in.Profile.Device.Model, c); text != "" {
			return text
		}
	}
	if text := gpuText(in.Profile, c); text != "" {
		return text
	}
	if len(in.Runs) > 0 {
		m := in.Runs[0].Run.Machine
		if text := deviceName(m.Maker, m.Product, c); text != "" {
			return text
		}
		return c.text(m.GPU)
	}
	return ""
}

// systemOS returns the system of the report: the profile's, else the build's.
func systemOS(p *apitypes.MachineProfile, v version.Info) string {
	if p != nil && p.OS != "" {
		return p.OS
	}
	return v.OS
}

// systemRow returns the label and the text of the row of the system. Linux
// has its own row text. Any other system keeps the Windows row.
func systemRow(p *apitypes.MachineProfile, v version.Info, c cleaner) (label, text string) {
	if systemOS(p, v) == apitypes.MachineOSLinux {
		return "System", linuxText(p, v, c)
	}
	return "Windows", windowsText(p, c)
}

// profileWSL2 says whether the profile names Linux under WSL2.
func profileWSL2(p *apitypes.MachineProfile) bool {
	return p != nil && p.Linux != nil && p.Linux.WSL2
}

// sporkText names the build of Spork. On Linux it writes the system and the
// processor in the words of the System row.
func sporkText(v version.Info, c cleaner) string {
	text := v.String()
	if v.OS == apitypes.MachineOSLinux {
		text = strings.TrimSuffix(text, v.OS+"/"+v.Arch+")") +
			joinWith(", ", systemName(v.OS, false, c), archName(v.Arch, c)) + ")"
	}
	return c.text(text)
}

// linuxText writes the system of a machine on Linux: the system, the
// distribution and its version, the kernel release numbers, and the
// architecture. An empty fact is left out. The facts are those of D1450-2.
func linuxText(p *apitypes.MachineProfile, v version.Info, c cleaner) string {
	var distribution, distVersion, kernel string
	if p != nil && p.Linux != nil {
		distribution = c.text(p.Linux.Distribution)
		distVersion = c.text(p.Linux.Version)
		kernel = c.strictText(p.Linux.Kernel, kernelForms)
	}
	if kernel != "" {
		kernel = "kernel " + kernel
	}
	arch := v.Arch
	if p != nil && p.Architecture != "" {
		arch = p.Architecture
	}
	return joinWith(", ",
		systemName(apitypes.MachineOSLinux, profileWSL2(p), c),
		joinWith(" ", distribution, distVersion),
		kernel,
		archName(arch, c),
	)
}

// gpuText names the GPU that Spork uses.
func gpuText(p *apitypes.MachineProfile, c cleaner) string {
	if p == nil || p.GPU == nil {
		return ""
	}
	return c.text(p.GPU.Name)
}

// sizeText writes a count of bytes as the workbench writes it. It is false
// for a count that is not above zero.
func sizeText(n int64) (string, bool) {
	if n <= 0 {
		return "", false
	}
	size, ok := units.Bytes(n)
	if !ok {
		return "", false
	}
	return size.String(), true
}

// memoryText writes the memory of the machine. Unified memory is written as the
// memory that the system sees and the share of the GPU. Any other kind, and an
// unknown one, is written as the RAM and the memory of the GPU, because the
// GPU has memory of its own. osName is the name of the system, "Windows" or
// "Linux".
func memoryText(p *apitypes.MachineProfile, osName string) string {
	if p == nil {
		return ""
	}
	var parts []string
	if p.MemoryKind == apitypes.MachineMemoryUnified {
		if p.Memory != nil {
			if s, ok := sizeText(p.Memory.VisibleBytes); ok {
				parts = append(parts, s+" visible to "+osName)
			}
		}
		if p.GPU != nil {
			if s, ok := sizeText(p.GPU.MemoryShareBytes); ok {
				parts = append(parts, s+" given to the GPU")
			}
		}
		return strings.Join(parts, ", ")
	}
	if p.Memory != nil {
		if s, ok := sizeText(p.Memory.VisibleBytes); ok {
			if profileWSL2(p) {
				parts = append(parts, s+" RAM in WSL2")
			} else {
				parts = append(parts, s+" RAM")
			}
		}
	}
	if p.GPU != nil {
		if s, ok := sizeText(p.GPU.MemoryShareBytes); ok {
			parts = append(parts, s+" GPU memory")
		}
	}
	return strings.Join(parts, ", ")
}

// driverText names the version of the NVIDIA driver. It is empty when the
// profile holds the version of an earlier read (D1699).
func driverText(p *apitypes.MachineProfile, c cleaner) string {
	if p == nil {
		return ""
	}
	return c.strictText(driverVersionOf(*p), driverForms)
}

// windowsText names the Windows of the machine: the name, the edition, the
// build and the architecture.
func windowsText(p *apitypes.MachineProfile, c cleaner) string {
	if p == nil || p.Windows == nil {
		return ""
	}
	w := p.Windows
	ver := c.text(w.Version)
	name := strings.TrimSpace("Windows " + ver)
	if w.Version == "10.0" {
		if w.Build >= 22000 {
			name = "Windows 11"
		} else {
			name = "Windows 10"
		}
	}
	text := name
	if ed := c.text(w.Edition); ed != "" {
		text += " " + ed
	}
	if w.Build > 0 {
		text += ", build " + strconv.Itoa(w.Build)
	}
	if arch := c.text(w.Architecture); arch != "" {
		text += ", " + arch
	}
	return text
}

// enginesText names the engines that work, with their versions.
func enginesText(e *apitypes.EnginesResponse, c cleaner) string {
	if e == nil {
		return notRead
	}
	var parts []string
	for _, eng := range e.Engines {
		if eng.State != apitypes.EngineStateWorking {
			continue
		}
		name := c.text(eng.Name)
		if name == "" {
			name = c.text(eng.ID)
		}
		if ver := c.strictText(eng.Version, engineVersionForms); ver != "" {
			parts = append(parts, name+" "+ver)
		} else {
			parts = append(parts, name+" (version not read)")
		}
	}
	if len(parts) == 0 {
		return noneFound
	}
	return strings.Join(parts, ", ")
}

// benchmarkBody writes the part under "Benchmark results": the suite line
// and the table of the runs.
func benchmarkBody(in ReportInput, c cleaner) string {
	if len(in.Runs) == 0 {
		return noResults
	}
	var suites []string
	for _, r := range in.Runs {
		s := c.text(r.Run.Suite)
		if s != "" && !slices.Contains(suites, s) {
			suites = append(suites, s)
		}
	}

	// A table with a run of another machine gets the column Machine. A table
	// where every run matches has no such column and no note.
	ref, read := reportMachine(in)
	cmps := make([]machineComparison, len(in.Runs))
	marked := false
	for i, r := range in.Runs {
		cmps[i] = compareMachines(ref, r.Run.Machine)
		marked = marked || cmps[i].kind != sameMachine
	}

	var b strings.Builder
	if len(suites) > 0 {
		quoted := make([]string, len(suites))
		for i, s := range suites {
			quoted[i] = "`" + s + "`"
		}
		suiteLine := "Suite " + quoted[0] + "."
		if len(quoted) > 1 {
			suiteLine = "Suites " + strings.Join(quoted, ", ") + "."
		}
		b.WriteString(suiteLine + " ")
	}
	b.WriteString("Each speed is the median of the measured runs.")
	if marked {
		note := otherRunsNote
		if !read {
			note = otherRunsUnread
		}
		b.WriteString(" " + note)
	}
	b.WriteString("\n\n")

	head := []string{"Date"}
	if marked {
		head = append(head, "Machine")
	}
	head = append(head, "Engine", "Model", "Launch settings", "Context", "Conversation", "First token", "Prompt", "Load", "Driver")
	b.WriteString("| " + strings.Join(head, " | ") + " |\n")
	b.WriteString("|" + strings.Repeat("---|", len(head)) + "\n")
	for i, r := range in.Runs {
		if i > 0 {
			b.WriteString("\n")
		}
		machine := ""
		if marked {
			machine = machineCell(cmps[i], r.Run.Machine, read, c)
		}
		b.WriteString(runRow(r, machine, c))
	}
	return b.String()
}

// reportMachine returns the machine that the runs are compared with: the
// machine of the profile. read is false when the profile names neither a
// product nor a GPU, and then the first run stands in.
func reportMachine(in ReportInput) (apitypes.BenchMachine, bool) {
	if in.Profile != nil {
		if m := machineOf(*in.Profile); m.Product != "" || m.GPU != "" {
			return m, true
		}
	}
	if len(in.Runs) > 0 {
		return in.Runs[0].Run.Machine, false
	}
	return apitypes.BenchMachine{}, false
}

// machineCell writes the cell of the column Machine for a run. m is the
// machine of the run, and cmp compares it with the machine of the report.
func machineCell(cmp machineComparison, m apitypes.BenchMachine, read bool, c cleaner) string {
	if cmp.kind == sameMachine {
		if m.Product == "" && m.GPU == "" {
			return notRecorded
		}
		if !read {
			return firstResultsKind
		}
		return thisMachine
	}
	kind := differentSetup
	if cmp.kind == otherMachine {
		kind = differentMachine
	}
	facts := make([]string, 0, len(cmp.differs))
	for _, f := range cmp.differs {
		facts = append(facts, f.label()+": "+f.value(m, c))
	}
	return kind + ". " + strings.Join(facts, "; ")
}

// runRow writes one row of the table of the runs. machine is the cell of the
// column Machine, or "" when the table has no such column.
func runRow(r ReportRun, machine string, c cleaner) string {
	run := r.Run
	t := run.Target
	cells := []string{
		run.StartedAt.UTC().Format("2006-01-02"),
	}
	if machine != "" {
		cells = append(cells, machine)
	}
	cells = append(cells,
		engineCell(t, c),
		orText(c.text(t.ModelName), notRecorded),
		launchCell(t, c),
		contextCell(t),
		speedCell(run, caseConversation, "%.1f tok/s", func(m apitypes.BenchMedians) *float64 { return m.DecodeTokensPerSecond }),
		speedCell(run, caseConversation, "%.2f s", func(m apitypes.BenchMedians) *float64 { return m.TTFTSeconds }),
		promptCell(run),
		loadCell(loadSecondsOf(r)),
		orText(c.strictText(run.Machine.DriverVersion, driverForms), notRecorded),
	)
	for i := range cells {
		cells[i] = cell(cells[i])
	}
	return "| " + strings.Join(cells, " | ") + " |"
}

// engineCell names the engine of a run with its version.
func engineCell(t apitypes.BenchTarget, c cleaner) string {
	name := c.text(t.EngineName)
	if name == "" {
		return notRecorded
	}
	ver := c.strictText(t.EngineVersion, engineVersionForms)
	if ver == "" {
		return name + " (version not recorded)"
	}
	return name + " " + ver
}

// launchCell writes the launch settings of an instance, one key=value at a
// time, in the order of the keys.
func launchCell(t apitypes.BenchTarget, c cleaner) string {
	if len(t.LaunchSettings) == 0 {
		return engineDefaults
	}
	keys := make([]string, 0, len(t.LaunchSettings))
	for k := range t.LaunchSettings {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, launchSetting(k, t.LaunchSettings[k], c))
	}
	return strings.Join(parts, ", ")
}

// launchSetting writes one launch setting as key=value. Only the value is
// judged: a value that is not a plain token, or that looks like a key, is
// withheld, and its key stays.
func launchSetting(key string, value any, c cleaner) string {
	name := c.text(key)
	val := settingText(value)
	if !plainTokenPattern.MatchString(val) || settingLooksLikeKey(val) {
		return name + "=" + withheld
	}
	return name + "=" + c.text(val)
}

// settingText writes the value of a launch setting. A number has no exponent,
// so a count reads as a whole number. A saved run gives every number as a
// float64.
func settingText(value any) string {
	if f, ok := value.(float64); ok {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return fmt.Sprint(value)
}

// contextCell writes the context length with grouped thousands.
func contextCell(t apitypes.BenchTarget) string {
	if t.ContextLength <= 0 {
		return notRecorded
	}
	return groupDigits(int64(t.ContextLength))
}

// speedCell writes a median of a case with the format, or "Not measured".
func speedCell(run apitypes.BenchRun, caseID, format string, pick func(apitypes.BenchMedians) *float64) string {
	cs := caseOf(run, caseID)
	if cs == nil {
		return notMeasured
	}
	v := pick(cs.Median)
	if v == nil {
		return notMeasured
	}
	return fmt.Sprintf(format, *v)
}

// promptCell writes the prompt speed of the longest prompt case that has a
// median, with the number of words of its prompt.
func promptCell(run apitypes.BenchRun) string {
	for _, id := range []string{casePromptLong, casePromptShort} {
		cs := caseOf(run, id)
		if cs == nil || cs.Median.PromptTokensPerSecond == nil {
			continue
		}
		return groupDigits(int64(math.Round(*cs.Median.PromptTokensPerSecond))) +
			" tok/s (" + groupDigits(int64(cs.PromptWords)) + " words)"
	}
	return notMeasured
}

// UsableSeconds reports whether a load time in seconds is a real duration: a
// number that is not negative. A NaN, an infinite value and a negative value
// are not.
func UsableSeconds(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0
}

// loadSecondsOf returns the load time of the run: the one stored with the
// run, or else the one that the fleet still lists. A value that is not usable
// is skipped. It is nil when neither has a usable value.
func loadSecondsOf(r ReportRun) *float64 {
	if usableLoad(r.Run.Target.LoadSeconds) {
		return r.Run.Target.LoadSeconds
	}
	if usableLoad(r.LoadSeconds) {
		return r.LoadSeconds
	}
	return nil
}

// usableLoad reports whether a load time is set and usable.
func usableLoad(v *float64) bool {
	return v != nil && UsableSeconds(*v)
}

// loadCell writes the load time of the instance of a run.
func loadCell(seconds *float64) string {
	if seconds == nil {
		return notRecorded
	}
	return fmt.Sprintf("%.1f s", *seconds)
}

// caseOf returns the case of a run with the ID, or nil.
func caseOf(run apitypes.BenchRun, id string) *apitypes.BenchCaseResult {
	for i := range run.Cases {
		if run.Cases[i].ID == id {
			return &run.Cases[i]
		}
	}
	return nil
}

// doctorBody writes the part under "Doctor": the grade, and the findings
// that are not ok.
func doctorBody(d *apitypes.DoctorReport, c cleaner) string {
	if d == nil {
		return doctorNotRun
	}
	line := "Grade " + string(d.Grade) + "."
	if reason := c.text(d.GradeReason); reason != "" {
		line += " " + reason
	}
	var items []string
	for _, g := range d.Groups {
		for _, f := range g.Findings {
			if f.Status == apitypes.DoctorOK {
				continue
			}
			items = append(items, "- "+string(f.Status)+" `"+c.text(f.Check)+"`: "+findingText(f, c))
		}
	}
	if len(items) == 0 {
		return line + "\n\n" + allChecksPass
	}
	return line + "\n\n" + strings.Join(items, "\n")
}

// findingText writes what a finding says: its summary, or its title when the
// summary is empty. The summary of env.ports or device.wifi that lists programs
// or adapters ends before the colon, so the names stay out. Any other summary
// is written whole. A finding whose GPU facts come from an earlier read also
// gives their age, because its summary can name the driver version (D1715).
// The explanation and the rest of the evidence stay out.
func findingText(f apitypes.DoctorFinding, c cleaner) string {
	text := f.Summary
	if text == "" {
		text = f.Title
	}
	// Only the summary that lists programs or adapters is cut. Its prefix is the
	// text of the check, which the drift test in report_test.go reads.
	switch f.Check {
	case "env.ports":
		if strings.HasPrefix(text, portsListPrefix) {
			text = strings.TrimSuffix(portsListPrefix, ": ") + "."
		}
	case "device.wifi":
		if loc := adapterListPattern.FindStringIndex(text); loc != nil {
			// The match ends with ": ". The head keeps the words before it.
			text = text[:loc[1]-len(": ")] + "."
		}
	}
	// The summary and the age are cleaned as one text. If the cleaner withholds
	// the age, it withholds the version with it.
	if age := keptFactsAge(f); age != "" {
		text += " When Doctor ran, the GPU facts were " + age + "."
	}
	return c.text(text)
}

// keptFactsLabel is the label of the evidence row that a finding has when its
// GPU facts come from an earlier read. The Doctor package writes it, and a
// test runs the real checks, so the two cannot drift apart.
const keptFactsLabel = "GPU facts"

// keptFactsAge returns the value of the row that says how old the GPU facts of
// a finding are. It is empty for the facts of the read of that Doctor run.
func keptFactsAge(f apitypes.DoctorFinding) string {
	for _, e := range f.Evidence {
		if e.Label == keptFactsLabel {
			return e.Value
		}
	}
	return ""
}

// portsListPrefix starts the summary of env.ports that lists the programs on a
// watched port.
const portsListPrefix = "Other programs hold watched ports: "

// adapterListPattern matches the summary of device.wifi that lists the
// adapters with a problem: one adapter, or more.
var adapterListPattern = regexp.MustCompile(`^(A network adapter reports|[0-9]+ network adapters report) a problem: `)

// groupDigits writes a count with a comma between thousands: "12,345".
func groupDigits(n int64) string {
	s := strconv.FormatInt(n, 10)
	var b strings.Builder
	for i := range len(s) {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
