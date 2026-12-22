package doctor

import (
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/winsys"
)

// wslVMProcess is the process that holds the memory of the WSL 2 virtual
// machine on Windows 11, in lower case and without ".exe". It exists only
// while the virtual machine runs, so the process table tells whether WSL
// runs without starting anything.
const wslVMProcess = "vmmemwsl"

// wslExplanation says why the memory limit of WSL matters, and how to lower
// it.
const wslExplanation = "WSL takes its memory from the RAM that Windows sees, not from the GPU share. " +
	"A limit above half of that RAM can leave Windows almost nothing while a model is loaded, and an engine needs free Windows RAM even when every weight is on the GPU. " +
	"To lower it, set memory in the [wsl2] section of the file .wslconfig in your user folder, then run \"wsl --shutdown\" so that the new limit applies."

// noEnvFacts is the result of an environment check without a reader of the
// environment. It is information, so a doctor built without one keeps its
// grade.
func noEnvFacts() Result {
	return Result{Status: apitypes.DoctorInfo, Summary: "Spork has no reader of the environment here, so it cannot tell."}
}

// errorEvidence is the evidence of a read that failed.
func errorEvidence(err error) []apitypes.DoctorEvidence {
	return []apitypes.DoctorEvidence{{Label: "error", Value: err.Error()}}
}

// envWSL reports whether WSL runs, its memory limit, and what the limit
// leaves Windows (FN-10). It reads the process table and the WSL settings
// file in the user's folder. It never runs wsl.exe, because that can start
// the virtual machine.
func envWSL(env EnvFacts, memory func() (winsys.MemoryStatus, error)) Check {
	return Check{
		ID: "env.wsl", Title: "WSL leaves Windows enough memory", Group: GroupEnv,
		Run: func(context.Context) Result {
			if env == nil {
				return noEnvFacts()
			}
			procs, err := env.Processes()
			switch {
			case errors.Is(err, winsys.ErrUnsupported):
				return Result{Status: apitypes.DoctorInfo, Summary: "This check reads the process table of Windows, and this system is not Windows."}
			case err != nil:
				return Result{Status: apitypes.DoctorInfo, Summary: "Spork could not read the process table, so it cannot tell whether WSL runs.",
					Evidence: errorEvidence(err)}
			}
			running := slices.ContainsFunc(procs, func(p winsys.ProcessEntry) bool {
				return strings.TrimSuffix(strings.ToLower(p.Exe), ".exe") == wslVMProcess
			})
			var total int64
			if memory != nil {
				if status, err := memory(); err == nil {
					total = clampBytes(status.PhysicalTotalBytes)
				}
			}
			limit, set, err := wslLimit(env)
			return wslResult(running, total, limit, set, err)
		},
	}
}

// wslResult grades the facts of env.wsl. total is the RAM that Windows sees,
// or 0 when it is not known. A limit that the file does not set is the
// default of WSL: half of that RAM. The check warns only when WSL runs and
// the file sets a limit above half of the RAM: WSL may then take more than
// Windows keeps, which FN-10 measured as harmful while a model is loaded.
// The same limit while WSL does not run is information.
func wslResult(running bool, total, limit int64, set bool, limitErr error) Result {
	state := "does not run"
	if running {
		state = "runs"
	}
	evidence := []apitypes.DoctorEvidence{{Label: "WSL", Value: state}}
	if limitErr != nil {
		evidence = append(evidence, apitypes.DoctorEvidence{Label: "memory limit", Value: "not readable: " + limitErr.Error()})
		return Result{Status: apitypes.DoctorInfo, Summary: "Spork cannot read the memory limit in the settings file of WSL.",
			Explanation: wslExplanation, Evidence: evidence, FieldNote: "FN-10"}
	}
	limitText := sizeText(limit) + ", set in .wslconfig"
	if !set {
		limit = total / 2
		limitText = "half the RAM that Windows sees, the default of WSL"
		if total > 0 {
			limitText = sizeText(limit) + ", " + limitText
		}
	}
	evidence = append(evidence, apitypes.DoctorEvidence{Label: "memory limit", Value: limitText})
	var left int64
	if total > 0 {
		left = max(total-limit, 0)
		evidence = append(evidence,
			apitypes.DoctorEvidence{Label: "RAM that Windows sees", Value: sizeText(total)},
			apitypes.DoctorEvidence{Label: "left for Windows", Value: sizeText(left)})
	}
	tooHigh := set && total > 0 && limit > total/2
	r := Result{Status: apitypes.DoctorOK, Explanation: wslExplanation, Evidence: evidence, FieldNote: "FN-10"}
	switch {
	case running && tooHigh:
		r.Status = apitypes.DoctorWarn
		r.Summary = fmt.Sprintf("WSL runs with a memory limit of %s, which leaves Windows %s of %s.", sizeText(limit), sizeText(left), sizeText(total))
	case tooHigh:
		r.Status = apitypes.DoctorInfo
		r.Summary = fmt.Sprintf("WSL does not run now. When it runs, its memory limit of %s leaves Windows %s of %s.", sizeText(limit), sizeText(left), sizeText(total))
	case running && total == 0:
		r.Status = apitypes.DoctorInfo
		r.Summary = "WSL runs. Spork could not read the RAM of Windows, so it cannot tell what the memory limit leaves."
	case running:
		r.Summary = "WSL runs, and its memory limit leaves Windows at least half of its RAM."
	default:
		r.Summary = "WSL does not run now."
	}
	return r
}

// wslLimit reads the memory limit of the WSL settings file. set is false
// when the file does not exist or sets no limit. The error never holds the
// path of the file.
func wslLimit(env EnvFacts) (limit int64, set bool, err error) {
	content, err := env.WSLConfig()
	if errors.Is(err, fs.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, errors.New("the file .wslconfig cannot be read")
	}
	return wslMemoryLimit(content)
}

// wslMemoryLimit returns the memory key of the [wsl2] section of a
// .wslconfig, in bytes. set is false when the section has no such key; the
// last key wins. Section and key names compare without case. A # or a ;
// starts a comment that runs to the end of the line. The file may be UTF-8,
// with or without a byte order mark, or UTF-16 with one, as Windows
// PowerShell writes it.
func wslMemoryLimit(content []byte) (int64, bool, error) {
	section, value, set := "", "", false
	for line := range strings.Lines(wslText(content)) {
		if i := strings.IndexAny(line, "#;"); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			continue
		}
		key, v, ok := strings.Cut(line, "=")
		if !ok || section != "wsl2" || !strings.EqualFold(strings.TrimSpace(key), "memory") {
			continue
		}
		value, set = strings.Trim(strings.TrimSpace(v), `"`), true
	}
	if !set {
		return 0, false, nil
	}
	n, err := parseWSLSize(value)
	if err != nil {
		return 0, true, err
	}
	return n, true, nil
}

// wslText decodes the content of a settings file.
func wslText(content []byte) string {
	if len(content) >= 2 && content[0] == 0xFF && content[1] == 0xFE {
		units := make([]uint16, (len(content)-2)/2)
		for i := range units {
			units[i] = binary.LittleEndian.Uint16(content[2+2*i:])
		}
		return string(utf16.Decode(units))
	}
	return strings.TrimPrefix(string(content), "\ufeff")
}

// parseWSLSize reads a size as WSL writes it: a number, then an optional
// unit B, K, KB, M, MB, G, GB, T or TB in any case. A size without a unit is
// in bytes. The units are powers of 1024.
func parseWSLSize(s string) (int64, error) {
	s = strings.TrimSpace(s)
	i := 0
	for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '.') {
		i++
	}
	num, err := strconv.ParseFloat(s[:i], 64)
	if err != nil {
		return 0, fmt.Errorf("the value %q is not a size", s)
	}
	units := map[string]float64{"": 1, "B": 1, "K": 1 << 10, "KB": 1 << 10, "M": 1 << 20, "MB": 1 << 20,
		"G": 1 << 30, "GB": 1 << 30, "T": 1 << 40, "TB": 1 << 40}
	mult, ok := units[strings.ToUpper(strings.TrimSpace(s[i:]))]
	if !ok {
		return 0, fmt.Errorf("the value %q has a unit that WSL does not know", s)
	}
	v := num * mult
	if v < 1 || v > math.MaxInt64/2 {
		return 0, fmt.Errorf("the value %q is not a size", s)
	}
	return int64(v), nil
}

// commonToolPort names the local inference tool whose default port is port,
// or gives "". A program on one of these ports often holds memory that a
// model needs. The check reads which program holds the port; it never
// connects to it.
func commonToolPort(port int) string {
	switch port {
	case 1234:
		return "the default port of LM Studio"
	case 8000:
		return "the default port of vLLM"
	case 8080:
		return "the default port of the llama.cpp server"
	case 11434:
		return "the default port of Ollama"
	}
	return ""
}

// watchedPort says why env.ports watches a port, and whether it is a port of
// Spork. It gives "" for a port that the check does not watch. engines says
// whether the check watches the engine port range.
func watchedPort(port int, cfg config.Config, engines bool) (string, bool) {
	switch {
	case port == 0:
		return "", false
	case port == cfg.Control.Port:
		return "the control port of Spork", true
	case port == cfg.Gateway.Port:
		return "the gateway port of Spork", true
	case engines && port >= cfg.Engines.PortMin && port <= cfg.Engines.PortMax:
		return "a port of the engine range of Spork", true
	}
	return commonToolPort(port), false
}

// portHolder is a program that holds a watched port.
type portHolder struct {
	port    int
	pid     uint32
	program string
	what    string
	spork   bool
}

// envPorts names the other programs that hold a port of Spork or the
// default port of a common local tool. It reads the table of listening
// ports of the system and the process table; it never binds or connects to
// a port. A port that the running daemon or one of its engines holds is not
// another program's. Without enginePorts the check leaves the engine range
// out, because it cannot tell an engine of Spork from another program
// there. The answer names the program by its file name, never by a path or
// a command line.
func envPorts(env EnvFacts, cfg config.Config, daemonPorts, enginePorts func(context.Context) []int) Check {
	return Check{
		ID: "env.ports", Title: "Other programs on the ports of Spork and of common tools", Group: GroupEnv,
		Run: func(ctx context.Context) Result {
			if env == nil {
				return noEnvFacts()
			}
			listeners, err := env.Listeners()
			switch {
			case errors.Is(err, winsys.ErrUnsupported):
				return Result{Status: apitypes.DoctorInfo, Summary: "Not checked: this check reads the table of ports of Windows, and this system is not Windows."}
			case err != nil:
				return Result{Status: apitypes.DoctorInfo, Summary: "Spork could not read the table of listening ports, so it cannot tell.",
					Evidence: errorEvidence(err)}
			}
			own := make(map[int]bool)
			for _, ports := range []func(context.Context) []int{daemonPorts, enginePorts} {
				if ports == nil {
					continue
				}
				for _, p := range ports(ctx) {
					own[p] = true
				}
			}
			names := make(map[uint32]string)
			if procs, err := env.Processes(); err == nil {
				for _, p := range procs {
					names[p.PID] = p.Exe
				}
			}
			var held []portHolder
			for _, l := range listeners {
				port := int(l.Port)
				what, spork := watchedPort(port, cfg, enginePorts != nil)
				if what == "" || own[port] || slices.ContainsFunc(held, func(h portHolder) bool { return h.port == port && h.pid == l.PID }) {
					continue
				}
				program := names[l.PID]
				if program == "" {
					program = "an unknown program"
				}
				held = append(held, portHolder{port: port, pid: l.PID, program: program, what: what, spork: spork})
			}
			if len(held) == 0 {
				return Result{Status: apitypes.DoctorOK, Summary: "No other program holds a port of Spork or the default port of a common local tool."}
			}
			slices.SortFunc(held, func(a, b portHolder) int {
				return cmp.Or(cmp.Compare(a.port, b.port), strings.Compare(a.program, b.program))
			})
			evidence := make([]apitypes.DoctorEvidence, 0, len(held))
			var parts []string
			sporkPort, toolPort := false, false
			for _, h := range held {
				evidence = append(evidence, apitypes.DoctorEvidence{Label: fmt.Sprintf("port %d", h.port), Value: h.program + ", " + h.what})
				parts = append(parts, fmt.Sprintf("%s on %d", h.program, h.port))
				sporkPort = sporkPort || h.spork
				toolPort = toolPort || !h.spork
			}
			var why []string
			if sporkPort {
				why = append(why, "A program on the control or the gateway port stops Spork from starting: close it, or choose another port with \"spork config set control.port <port>\" or gateway.port. Spork skips a port of the engine range that another program holds.")
			}
			if toolPort {
				why = append(why, "Another inference tool can hold GPU memory and Windows RAM that a model of Spork needs. Close it before you load a large model.")
			}
			return Result{Status: apitypes.DoctorInfo, Summary: "Other programs hold watched ports: " + strings.Join(parts, ", ") + ".",
				Explanation: strings.Join(why, " "), Evidence: evidence}
		},
	}
}

// hubCacheFolder returns the folder of the Hugging Face cache by the rules of
// the Hub tools: HF_HUB_CACHE, then the older HUGGINGFACE_HUB_CACHE, then
// HF_HOME/hub, then XDG_CACHE_HOME/huggingface/hub, then
// .cache/huggingface/hub in the user's folder. A value that is not a full
// path is skipped, because it would name a folder under the working folder
// of Spork. It returns "" when no rule gives a folder.
func hubCacheFolder(env EnvFacts) string {
	for _, name := range []string{"HF_HUB_CACHE", "HUGGINGFACE_HUB_CACHE"} {
		if p := env.Getenv(name); filepath.IsAbs(p) {
			return filepath.Clean(p)
		}
	}
	if p := env.Getenv("HF_HOME"); filepath.IsAbs(p) {
		return filepath.Join(p, "hub")
	}
	if p := env.Getenv("XDG_CACHE_HOME"); filepath.IsAbs(p) {
		return filepath.Join(p, "huggingface", "hub")
	}
	home, err := env.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return ""
	}
	return filepath.Join(home, ".cache", "huggingface", "hub")
}

// hfExplanation says what the Hugging Face cache is to Spork.
const hfExplanation = "Tools that download from the Hugging Face Hub keep the files in this folder. " +
	"Spork can read the models there in place when you add the folder as a models folder. " +
	"A token lets a download reach gated repos. Spork reads whether a token is present, never its value."

// envHF reports where the Hugging Face cache is, its size on disk, and
// whether a token is present. The size comes from a bounded walk. The check
// is information only: a large cache is a choice of the user.
func envHF(env EnvFacts, now func() time.Time) Check {
	return Check{
		ID: "env.hf", Title: "The Hugging Face cache", Group: GroupEnv,
		Run: func(ctx context.Context) Result {
			if env == nil {
				return noEnvFacts()
			}
			token := "none"
			if env.HubToken() {
				token = "present"
			}
			evidence := []apitypes.DoctorEvidence{{Label: "token", Value: token}}
			folder := hubCacheFolder(env)
			if folder == "" {
				return Result{Status: apitypes.DoctorInfo, Summary: "Spork cannot find the folder of the Hugging Face cache.",
					Explanation: "The Hub tools keep their cache under the user's folder, and Spork found no user's folder.", Evidence: evidence}
			}
			evidence = append(evidence, apitypes.DoctorEvidence{Label: "cache folder", Value: folder})
			size, err := measureFolder(ctx, folder, defaultWalkLimits(now))
			switch {
			case errors.Is(err, fs.ErrNotExist):
				return Result{Status: apitypes.DoctorInfo, Summary: "This machine has no Hugging Face cache.", Explanation: hfExplanation, Evidence: evidence}
			case err != nil:
				return Result{Status: apitypes.DoctorInfo, Summary: "Spork could not measure the Hugging Face cache.", Explanation: hfExplanation,
					Evidence: append(evidence, errorEvidence(err)...)}
			}
			evidence = append(evidence,
				apitypes.DoctorEvidence{Label: "size on disk", Value: sizeWords(size)},
				apitypes.DoctorEvidence{Label: "files", Value: filesWords(size)})
			return Result{Status: apitypes.DoctorInfo, Summary: fmt.Sprintf("The Hugging Face cache takes %s on disk.", sizeWords(size)),
				Explanation: hfExplanation, Evidence: evidence}
		},
	}
}

// homeAccess reports whether another account can change, or read, the files of
// the home directory and of the engines and tools folders inside it. Spork
// starts programs from those folders as the user, so a change right for
// another account is a fail, and Ensure refuses such a home. read gives the
// rule of config; the check changes no list.
func homeAccess(layout config.Layout, read func(config.Layout) (config.HomeAccess, error), privacy homePrivacy) Check {
	check := Check{
		ID: "home-access", Title: "Other accounts cannot change the home directory", Group: GroupSpork,
		Run: func(context.Context) Result {
			access, err := read(layout)
			if err != nil {
				return Result{Status: apitypes.DoctorWarn, Summary: "Spork cannot tell who can change the home directory.",
					Explanation: "Spork cannot read the folder, so it cannot tell whether another account can change it. Check that your account can read the home directory.",
					Evidence:    errorEvidence(err)}
			}
			result := homeAccessResult(access)
			if privacy != nil {
				result = offerHomeFix(result, access, privacy)
			}
			return result
		},
	}
	if privacy != nil {
		check.Fix = homePrivateFix(privacy)
	}
	return check
}

// homeFixSentence says what the fix of the home folder does. It starts the
// explanation of a finding that offers the fix.
const homeFixSentence = "The fix home-private makes the home directory private, and an undo puts the old access rights back."

// offerHomeFix adds the fix to a finding about the home folder that another
// account can open. The fix is offered when the privacy steps accept the home.
// Otherwise the evidence says why it is not offered. The result names no path.
func offerHomeFix(result Result, access config.HomeAccess, privacy homePrivacy) Result {
	for _, f := range access.Folders {
		if f.Role != config.RoleHome || f.Err != nil || (!f.Open.Change && !f.Open.Read) {
			continue
		}
		if err := privacy.Refusal(); err != nil {
			result.Evidence = append(result.Evidence, apitypes.DoctorEvidence{Label: "fix home-private", Value: "not offered: " + err.Error()})
			return result
		}
		result.OfferFix = true
		if result.Status == apitypes.DoctorFail {
			result.Explanation = strings.Replace(result.Explanation, "Spork does not start from this home. ", "Spork does not start from this home. "+homeFixSentence+" ", 1)
		} else {
			result.Explanation = homeFixSentence + " " + result.Explanation
		}
		return result
	}
	return result
}

// homeAccessResult grades the folders of the home. A folder that does not exist
// yet is not a finding, except the home itself: Spork makes the folders at its
// first start. A folder whose access cannot be read is a warning, because the
// check could not finish, and Ensure does not refuse it. A folder open to
// change is a fail, because Ensure refuses the home with the code home_open. A
// folder open to reading is a warning.
func homeAccessResult(access config.HomeAccess) Result {
	var evidence []apitypes.DoctorEvidence
	var changed, read, unknown *config.FolderAccess
	for i := range access.Folders {
		f := &access.Folders[i]
		name := homeFolderName(f.Role)
		switch {
		case f.Err != nil && errors.Is(f.Err, fs.ErrNotExist) && f.Role == config.RoleHome:
			return Result{Status: apitypes.DoctorInfo, Summary: "The home directory does not exist yet.",
				Explanation: "Spork makes it at its first start."}
		case f.Err != nil && errors.Is(f.Err, fs.ErrNotExist):
			evidence = append(evidence, apitypes.DoctorEvidence{Label: name, Value: "not made yet"})
		case f.Err != nil:
			evidence = append(evidence, apitypes.DoctorEvidence{Label: name, Value: "unknown: " + f.Err.Error()})
			if unknown == nil {
				unknown = f
			}
		case f.Open.Change:
			evidence = append(evidence, apitypes.DoctorEvidence{Label: name, Value: openWords(f.Open.Reason)})
			if changed == nil {
				changed = f
			}
		case f.Open.Read:
			evidence = append(evidence, apitypes.DoctorEvidence{Label: name, Value: openWords(f.Open.Reason)})
			if read == nil {
				read = f
			}
		default:
			evidence = append(evidence, apitypes.DoctorEvidence{Label: name, Value: "private"})
		}
	}
	switch {
	case changed != nil:
		return Result{Status: apitypes.DoctorFail,
			Summary:     fmt.Sprintf("Other accounts can change files in the %s.", homeFolderName(changed.Role)),
			Explanation: "Spork does not start from this home. " + openNextStep(changed) + " Spork runs programs from this folder as you, so another account can make them run code as you.",
			Evidence:    evidence}
	case read != nil:
		return Result{Status: apitypes.DoctorWarn,
			Summary:     fmt.Sprintf("Other accounts can read files in the %s.", homeFolderName(read.Role)),
			Explanation: openNextStep(read) + " Spork keeps its secrets in the run folder, which only your account can open.",
			Evidence:    evidence}
	case unknown != nil:
		return Result{Status: apitypes.DoctorWarn,
			Summary:     fmt.Sprintf("Spork cannot read the access list of the %s.", homeFolderName(unknown.Role)),
			Explanation: "Spork cannot tell whether another account can change the folder. Check that your account can read it.",
			Evidence:    evidence}
	}
	return Result{Status: apitypes.DoctorOK, Summary: "Other accounts cannot change files in the home directory.", Evidence: evidence}
}

// homeNextStep is the next step for a folder that other accounts can reach.
// Engines are in the home, so a new home has none until they are installed
// again. The models are not in the home, and config.toml is in the home, so
// the settings stay in the old home.
const homeNextStep = "Set SPORK_HOME to a folder that does not exist yet, and Spork makes it private to your account. " +
	"Engines in the old home are not in the new one, so install them again. " +
	"Your settings in config.toml stay in the old home."

// homeNoListsStep is the next step for a folder on a volume that keeps no access
// lists. The words match the run folder check.
const homeNoListsStep = "This volume keeps no access lists, so every account on this computer can change files on it. " +
	"Set SPORK_HOME to a folder on an NTFS volume."

// openNextStep is the next step for a folder that other accounts can reach.
func openNextStep(f *config.FolderAccess) string {
	if f.NoAccessLists {
		return homeNoListsStep
	}
	return homeNextStep
}

// homeFolderName is the name of a folder of the home in a finding.
func homeFolderName(role string) string {
	switch role {
	case config.RoleEngines:
		return "engines folder"
	case config.RoleTools:
		return "tools folder"
	default:
		return "home directory"
	}
}

// openWords says which holder makes a folder open, in words that name no
// account.
func openWords(r config.Reason) string {
	if r.Holder == config.HolderOwner {
		return "its owner is another account"
	}
	who := "another account"
	if r.Holder == config.HolderGroup {
		who = "a group"
	}
	if r.Right == config.RightRead {
		return who + " can read it"
	}
	return who + " can change it"
}
