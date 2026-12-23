package basalt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/bambash/spork/internal/engine"
)

// CodeSettingRefused is the code of a setting that "basalt config check"
// refuses.
const CodeSettingRefused engine.Code = "basalt_setting_refused"

// ErrCheckUnavailable is the error of CheckSettings for a build that cannot
// check a settings file.
var ErrCheckUnavailable = errors.New("this build of Basalt cannot check a settings file")

// ErrCheckFailed is the error of CheckSettings when the check could not
// run or could not be read. It says nothing about the settings.
var ErrCheckFailed = errors.New("the settings of the recipe could not be checked")

// checkFileName is the name of the settings file in the instance folder.
const checkFileName = "config-check.json"

// CheckSettings asks the build whether it accepts the settings of a request,
// before a start, with "basalt config check <file> --json" (FN-37). It writes
// the request as a version 2 config file in the instance folder, runs the
// check with a time limit, and removes the file.
//
// The problems name the recipe option in Error.Key. The list is empty when
// the settings pass. The error is not nil when the check did not run or its
// answer cannot be read: exit code 2 of the program means "could not check",
// which is not a refusal. A build without the command gives
// ErrCheckUnavailable.
//
// The file holds the model, the served name, the settings of the recipe and
// the managed switches. It never holds the key and not even the path of the
// key file: the server takes the key from the command line only.
func (a *Adapter) CheckSettings(ctx context.Context, inst engine.Installation, req engine.LaunchRequest) ([]*engine.Error, error) {
	if !req.Capabilities.HasFeature(FeatureConfigCheck) {
		return nil, ErrCheckUnavailable
	}
	if inst.Engine != engine.Basalt || !filepath.IsAbs(inst.Executable) || !filepath.IsAbs(inst.Root) {
		return nil, engine.NewError(engine.CodeRequestInvalid, "installation", "the installation is not a copy of Basalt with absolute paths")
	}
	// The settings go to a file that the build reads, so the shared rules
	// apply first: no managed option, no refused option and no unknown option
	// is ever written.
	if err := engine.CheckRequest(a, req); err != nil {
		return nil, err
	}
	if err := a.checkLaunch(req); err != nil {
		return nil, err
	}
	text, err := renderConfig(req)
	if err != nil {
		return nil, err
	}
	set, err := a.ownEnv(inst.Root)
	if err != nil {
		return nil, err
	}
	env, err := engine.BuildEnv(req.BaseEnv, engine.EnvSpec{Extra: req.Env, Refuse: refusedEnv(), Set: set})
	if err != nil {
		return nil, err
	}

	file := engine.PlanFile{Path: filepath.Join(req.InstanceDir, checkFileName), Content: text, Mode: 0o600}
	if err := (engine.LaunchPlan{Files: []engine.PlanFile{file}}).WriteFiles(req.InstanceDir); err != nil {
		return nil, fmt.Errorf("write the settings file for the check: %w", err)
	}
	defer os.Remove(file.Path)

	res, err := a.runner.Run(ctx, Command{
		Path: inst.Executable, Args: []string{"config", "check", file.Path, "--json"},
		Dir: inst.Root, Env: env, Timeout: a.checkTimeout, MaxOutput: maxOutput,
	})
	program := filepath.Base(inst.Executable)
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case errors.Is(err, ErrTimeout):
		return nil, fmt.Errorf("%w: %s did not answer in time", ErrCheckFailed, program)
	case err != nil:
		return nil, fmt.Errorf("%w: %w", ErrCheckFailed, err)
	case res.ExitCode != 0 && res.ExitCode != 1:
		return nil, fmt.Errorf("%w: %s ended with the exit code %d", ErrCheckFailed, program, res.ExitCode)
	}
	return readCheck(res.Stdout, req)
}

// checkAnswer is the JSON of "config check --json".
type checkAnswer struct {
	OK     *bool `json:"ok"`
	Errors []struct {
		Path    *string `json:"path"`
		Message string  `json:"message"`
	} `json:"errors"`
}

// readCheck turns the answer of the check into problems.
func readCheck(data []byte, req engine.LaunchRequest) ([]*engine.Error, error) {
	var answer checkAnswer
	if err := json.Unmarshal(data, &answer); err != nil || answer.OK == nil {
		return nil, fmt.Errorf("%w: the answer is not the JSON that the check writes", ErrCheckFailed)
	}
	if *answer.OK && len(answer.Errors) == 0 {
		return nil, nil
	}
	var out []*engine.Error
	for _, e := range answer.Errors {
		path := ""
		if e.Path != nil {
			path = *e.Path
		}
		out = append(out, engine.NewError(CodeSettingRefused, recipeKey(path, req.Options), "%s", plainMessage(e.Message, req)))
	}
	if len(out) == 0 {
		out = append(out, engine.NewError(CodeSettingRefused, "", "Basalt refused the settings and did not say why"))
	}
	return out, nil
}

var pathPattern = regexp.MustCompile(`^(?:server\.|engine\.|models\[\d+\]\.)?(?:--)?([a-z][a-z0-9-]*)$`)

// recipeKey returns the recipe option that a path of the answer names, or an
// empty text when it names none that the recipe sets. A path is "server.KEY",
// "engine.KEY", "models[N].KEY", "--FLAG", "engine", "models[N]" or null.
func recipeKey(path string, options engine.Options) string {
	m := pathPattern.FindStringSubmatch(path)
	if m == nil {
		return ""
	}
	if _, set := options[m[1]]; set {
		return m[1]
	}
	return ""
}

// plainMessage makes the text of the check safe to show: one line, no control
// character, and no path of the pack or the instance.
func plainMessage(text string, req engine.LaunchRequest) string {
	for _, p := range []string{req.Model.Path, req.InstanceDir} {
		if p != "" {
			text = strings.ReplaceAll(text, p, "<path>")
		}
	}
	return plainText(text)
}

// renderConfig writes the request as the text of a version 2 config file.
func renderConfig(req engine.LaunchRequest) (string, error) {
	server := map[string]any{
		"host":              req.Host,
		"port":              req.Port,
		"image-remote-only": true,
	}
	if req.Capabilities.HasOption("health-loading") {
		server["health-loading"] = 503
	}
	entry := map[string]any{"model": req.Model.Path, "alias": req.Model.Name}
	inServer := serverBlock()
	for _, key := range req.Options.Keys() {
		value, err := configValue(req.Options[key])
		if err != nil {
			return "", engine.NewError(engine.CodeOptionValueInvalid, key, "option %q %v", key, err)
		}
		if inServer[key] {
			server[key] = value
		} else {
			entry[key] = value
		}
	}
	doc := map[string]any{
		"version": 2,
		"server":  server,
		"models":  []any{entry},
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return "", fmt.Errorf("write the settings file for the check: %w", err)
	}
	return string(data) + "\n", nil
}

// configValue returns the JSON value of an option value. A whole number stays
// a whole number, because the server refuses "32768.0".
func configValue(v engine.Value) (any, error) {
	switch v.Kind() {
	case engine.KindBool:
		b, _ := v.AsBool()
		return b, nil
	case engine.KindInt:
		i, _ := v.AsInt()
		return i, nil
	case engine.KindFloat:
		f, _ := v.AsFloat()
		return json.Number(strconv.FormatFloat(f, 'g', -1, 64)), nil
	case engine.KindString:
		s, _ := v.AsString()
		return s, nil
	}
	return nil, errors.New("has no value")
}
