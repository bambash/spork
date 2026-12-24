package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
)

// The limits of spork run. A prompt and a history stay in memory, so the
// limits keep one session from growing without bound.
const (
	// maxInputBytes is the longest line of input, and the longest piped input.
	maxInputBytes = 1 << 20
	// maxStreamLine is the longest line of the stream of a reply.
	maxStreamLine = 64 << 10
	// maxTurns is the number of messages that the history of a session holds.
	maxTurns = 1000
	// maxHistoryBytes is the length of the text that the history of a session holds.
	maxHistoryBytes = 8 << 20
)

// The stable codes of the errors of spork run.
const (
	codeEmptyPrompt    = "empty_prompt"
	codeInputTooLong   = "input_too_long"
	codeHistoryFull    = "history_full"
	codeReplyCutOff    = "reply_cut_off"
	codeReplyFailed    = "reply_failed"
	codeReplyBadStream = "reply_bad_stream"
	codeReplyTooLong   = "reply_too_long"
)

// chatAPI is what spork run asks of the daemon: the fleet calls and the chat.
// *client.Client has these methods.
type chatAPI interface {
	fleetAPI
	ChatStream(ctx context.Context, req apitypes.ChatRequest) (io.ReadCloser, error)
}

// runDeps are the parts of spork run that tests replace. The serve
// dependencies load the model; chat opens the connection that carries the
// chat.
type runDeps struct {
	*serveDeps
	chat func(config.Layout) (chatAPI, error)
	// thinkLimit and replyLimit replace the bounds of one reply, in bytes, when
	// they are above zero. A test sets them low.
	thinkLimit, replyLimit int
}

// bound returns v when it is set, and the default otherwise.
func bound(v, def int) int {
	if v > 0 {
		return v
	}
	return def
}

// defaultRunDeps returns the real dependencies.
func defaultRunDeps() *runDeps {
	return &runDeps{
		serveDeps: defaultServeDeps(),
		chat: func(layout config.Layout) (chatAPI, error) {
			c, err := client.New(layout)
			if err != nil {
				return nil, err
			}
			return c, nil
		},
	}
}

// newRunCmd builds spork run.
func newRunCmd(deps *runDeps) *cobra.Command {
	if deps == nil {
		deps = defaultRunDeps()
	}
	var recipe string
	cmd := &cobra.Command{
		Use:   "run MODEL [PROMPT...]",
		Short: "Chat with a model from the terminal",
		Long: "Send a prompt to a model and print the reply. " + modelArgHelp + " To use a recipe, pass\n" +
			"--recipe NAME directly after MODEL, or MODEL:NAME.\n" +
			"The command loads the model first when it is not loaded.\n\n" +
			"Give the prompt as words, or on standard input, or type it in a session. A session\n" +
			"starts when the command has no prompt and runs in a terminal. Type /clear to start\n" +
			"again, and /exit to leave.\n\n" +
			"The model stays loaded when the command leaves. Spork writes no chat to disk.\n" +
			"Ctrl+C stops a reply. The first Ctrl+C during a reply stops it, and the next one,\n" +
			"at the prompt, leaves the session.",
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
				return usageError{fmt.Errorf("%s takes a MODEL", cmd.CommandPath())}
			}
			return nil
		},
		ValidArgsFunction: completeModels(deps.serveDeps, libraryRefs),
		RunE: func(cmd *cobra.Command, args []string) error {
			given := cmd.Flags().Changed("recipe")
			name, words, after := recipeAfterModel(args[1:])
			switch {
			case given && after:
				return usageError{errors.New("name the recipe once: before MODEL or after it")}
			case after:
				recipe = name
			}
			if (given || after) && recipe == "" {
				return usageError{errors.New("--recipe needs a name")}
			}
			return runChat(commandContext(cmd), deps, args[0], recipe, words, cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	cmd.Flags().StringVar(&recipe, "recipe", "", "chat with this recipe of the model")
	_ = cmd.RegisterFlagCompletionFunc("recipe", completeRecipes(deps.serveDeps, 0))
	// The words after MODEL are the prompt, even when a word looks like a flag.
	// --recipe directly after MODEL is the one exception (D1606).
	cmd.Flags().SetInterspersed(false)
	return cmd
}

// recipeAfterModel takes --recipe NAME or --recipe=NAME from the start of the
// words after MODEL. The words after MODEL are the prompt, so the flag counts
// only in the first place (D1606). A quoted prompt is one word, and it is
// never read as the flag unless it starts with "--recipe=".
func recipeAfterModel(words []string) (recipe string, rest []string, given bool) {
	if len(words) == 0 {
		return "", words, false
	}
	if name, ok := strings.CutPrefix(words[0], "--recipe="); ok {
		return name, words[1:], true
	}
	if words[0] != "--recipe" {
		return "", words, false
	}
	if len(words) == 1 {
		return "", nil, true
	}
	return words[1], words[2:], true
}

// runChat matches the model, loads it, and chats with it. A terminal input
// with no prompt starts a session. Any other input is one reply. The recipe
// is the one that the flag or the colon names, or empty.
func runChat(ctx context.Context, deps *runDeps, arg, flag string, words []string, stdin io.Reader, stdout, stderr io.Writer) error {
	layout, err := deps.layout()
	if err != nil {
		return err
	}
	api, err := deps.api(layout)
	if err != nil {
		return apiError(err)
	}
	defer api.Close()
	model, recipe, err := chooseModel(ctx, api, arg, flag)
	if err != nil {
		return err
	}

	interactive := len(words) == 0 && deps.isTerminal(stdin)
	var prompt string
	if !interactive {
		// Standard input is read only after the model matched, so a daemon
		// that is not running ends the command without a wait for input.
		piped := ""
		if !deps.isTerminal(stdin) {
			data, err := io.ReadAll(io.LimitReader(stdin, maxInputBytes+1))
			if err != nil {
				return fmt.Errorf("read standard input: %w", err)
			}
			if len(data) > maxInputBytes {
				return serveError{exit: ExitUsage, code: codeInputTooLong,
					message: "The input is over 1 MiB."}
			}
			piped = strings.TrimSpace(string(data))
		}
		prompt = joinPrompt(words, piped)
		if prompt == "" {
			return serveError{exit: ExitUsage, code: codeEmptyPrompt,
				message: "The prompt is empty. Give it as words, or on standard input."}
		}
	}

	if err := loadModel(ctx, deps.serveDeps, api, model, loadOptions{recipe: recipe}, stderr, stderr); err != nil {
		return err
	}
	chat, err := deps.chat(layout)
	if err != nil {
		return apiError(err)
	}
	defer chat.Close()
	inst, err := readyInstance(ctx, chat, model, recipe)
	if err != nil {
		return err
	}

	// A chat with a recipe names the model and the recipe in each request. When
	// another client loads the model with other settings, the next turn asks for
	// the recipe again. With load on demand on, that loads the recipe and unloads
	// the other settings (D1440-2). With it off, the turn fails (D1440-3). The
	// plain name would go on with the other settings, so the recipe is named (D1606).
	name := inst.ServedName
	if recipe != "" {
		name = inst.Model + ":" + recipe
	}
	ch, stop := deps.interrupts()
	defer stop()
	s := &session{
		deps:   deps,
		chat:   chat,
		inst:   inst,
		name:   name,
		stdout: stdout,
		stderr: stderr,
	}
	if !interactive {
		stopped, err := s.turn(ctx, ch, prompt)
		if stopped {
			return serveError{exit: exitInterrupted, code: codeInterrupted, message: "Stopped the reply."}
		}
		return err
	}
	return s.interactive(ctx, ch, bufio.NewReader(stdin))
}

// chooseModel matches arg against the models that the daemon can serve, and
// returns the model and the recipe that arg or flag names. It reads the library
// once, and the instances only when the library alone does not decide.
func chooseModel(ctx context.Context, api fleetAPI, arg, flag string) (modelRef, string, error) {
	models, err := bounded(ctx, api.Models)
	if err != nil {
		return modelRef{}, "", apiError(err)
	}
	var ref modelRef
	var recipe string
	err = matchLibrary(ctx, models, api.Fleet, func(cands []modelRef) error {
		var merr error
		ref, recipe, merr = matchModelRecipe(cands, arg, flag)
		return merr
	})
	return ref, recipe, err
}

// readyInstance returns the ready instance of the model that was loaded with
// the recipe, or without one when recipe is empty. The served name of that
// instance is the name that the chat request sends.
func readyInstance(ctx context.Context, api fleetAPI, model modelRef, recipe string) (apitypes.Instance, error) {
	fleet, err := bounded(ctx, api.Fleet)
	if err != nil {
		return apitypes.Instance{}, apiError(err)
	}
	inst, ok := findLoad(fleet, model.ID, recipe)
	if !ok || inst.State != apitypes.InstanceReady {
		return apitypes.Instance{}, serveError{exit: exitFailed, code: codeLoadMissing,
			message: fmt.Sprintf("%s is not loaded.", plain(model.Name))}
	}
	return inst, nil
}

// joinPrompt is the prompt of a run: the words, then a blank line and the
// piped input when both are given.
func joinPrompt(words []string, piped string) string {
	p := strings.TrimSpace(strings.Join(words, " "))
	switch {
	case p == "":
		return piped
	case piped == "":
		return p
	default:
		return p + "\n\n" + piped
	}
}

// session is one chat with a loaded model. The history lives in memory only.
type session struct {
	deps *runDeps
	chat chatAPI
	inst apitypes.Instance
	// name is the model name that each chat request sends.
	name   string
	stdout io.Writer
	stderr io.Writer

	history      []apitypes.ChatMessage
	historyBytes int
}

// interactive runs the prompt loop until the person leaves. A Ctrl+C at the
// prompt leaves; during a reply it stops the reply.
func (s *session) interactive(ctx context.Context, ch <-chan struct{}, in *bufio.Reader) error {
	name := plain(displayName(s.inst))
	fmt.Fprintf(s.stderr, "Chatting with %s. Type /exit to leave. Ctrl+C stops a reply.\n", name)
	for {
		// A press that came during a reply was aimed at the reply. Only a press
		// while the prompt waits leaves the session.
		drainInterrupts(ch)
		fmt.Fprint(s.stdout, "> ")
		line, interrupted := readPrompt(in, ch)
		if interrupted || errors.Is(line.err, io.EOF) {
			return s.leave()
		}
		if errors.Is(line.err, errLineTooLong) {
			s.report(serveError{exit: ExitError, code: codeInputTooLong,
				message: "The line is over 1 MiB. It was not sent."})
			continue
		}
		if line.err != nil {
			return fmt.Errorf("read the prompt: %w", line.err)
		}
		text := strings.TrimSpace(line.text)
		switch text {
		case "":
			continue
		case "/exit":
			return s.leave()
		case "/clear":
			s.history = nil
			s.historyBytes = 0
			fmt.Fprintln(s.stderr, "History cleared.")
			continue
		}
		stopped, err := s.turn(ctx, ch, text)
		if stopped {
			fmt.Fprintln(s.stderr, "[stopped]")
			continue
		}
		if err != nil {
			if exitOf(err) == exitNotRunning {
				return err
			}
			s.report(err)
		}
	}
}

// drainInterrupts drops the presses that are waiting, without blocking.
func drainInterrupts(ch <-chan struct{}) {
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}

// leave ends a session. The model stays loaded, and the line says how to
// unload it.
func (s *session) leave() error {
	fmt.Fprintf(s.stderr, "%s stays loaded. Unload it with spork unload %s.\n",
		plain(displayName(s.inst)), plain(s.inst.Model))
	return nil
}

// report prints an error of a turn. The session goes on after it.
func (s *session) report(err error) {
	fmt.Fprintln(s.stderr, "spork:", err)
}

// lineRead is the answer of one read of the prompt.
type lineRead struct {
	text string
	err  error
}

// readPrompt reads one line of input. It returns interrupted when a Ctrl+C
// comes first. The read runs only when the loop asks for a line, so no read
// is pending during a reply.
func readPrompt(in *bufio.Reader, ch <-chan struct{}) (lineRead, bool) {
	res := make(chan lineRead, 1)
	go func() {
		t, err := readInputLine(in)
		res <- lineRead{text: t, err: err}
	}()
	select {
	case r := <-res:
		return r, false
	case <-ch:
		return lineRead{}, true
	}
}

// errLineTooLong says that a line of input is over maxInputBytes. The line
// is read to its end and dropped.
var errLineTooLong = errors.New("the line is too long")

// readInputLine reads one line without its line break. A line over
// maxInputBytes is dropped, and the call returns errLineTooLong.
func readInputLine(in *bufio.Reader) (string, error) {
	var line []byte
	long := false
	for {
		part, err := in.ReadSlice('\n')
		if !long {
			if len(line)+len(part) > maxInputBytes+2 {
				long = true
				line = nil
			} else {
				line = append(line, part...)
			}
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if long {
			return "", errLineTooLong
		}
		if err != nil && (!errors.Is(err, io.EOF) || len(line) == 0) {
			return "", err
		}
		text := strings.TrimRight(string(line), "\r\n")
		if len(text) > maxInputBytes {
			return "", errLineTooLong
		}
		return text, nil
	}
}

// turn sends the history with the new message, and prints the reply. It
// keeps the turn in the history when the reply was answered, or when the
// person saw part of it. It reports whether a Ctrl+C stopped the reply.
func (s *session) turn(ctx context.Context, ch <-chan struct{}, text string) (bool, error) {
	if len(s.history) >= maxTurns || s.historyBytes+len(text) > maxHistoryBytes {
		return false, serveError{exit: ExitError, code: codeHistoryFull,
			message: "The history is full. Type /clear to start again."}
	}
	s.history = append(s.history, apitypes.ChatMessage{Role: "user", Content: text})
	s.historyBytes += len(text)

	stopped, visible, err := s.stream(ctx, ch)
	if strings.TrimSpace(visible) != "" {
		s.history = append(s.history, apitypes.ChatMessage{Role: "assistant", Content: visible})
		s.historyBytes += len(visible)
	} else {
		s.history = s.history[:len(s.history)-1]
		s.historyBytes -= len(text)
	}
	return stopped, err
}

// stream sends the history and prints the reply as it arrives. A Ctrl+C
// during the call cancels the request, and reports stopped.
func (s *session) stream(ctx context.Context, ch <-chan struct{}) (stopped bool, visible string, err error) {
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var interrupted atomic.Bool
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ch:
			interrupted.Store(true)
			cancel()
		case <-done:
		}
	}()

	var status *progressWriter
	if s.deps.isTerminal(s.stderr) {
		status = &progressWriter{w: s.stderr, terminal: true}
	}
	rep := &reply{out: s.stdout, status: status,
		maxThink:   bound(s.deps.thinkLimit, maxThinkBytes),
		maxVisible: bound(s.deps.replyLimit, maxReplyBytes)}
	req := apitypes.ChatRequest{
		Model:         s.name,
		Messages:      slices.Clone(s.history),
		Stream:        true,
		StreamOptions: &apitypes.ChatStreamOptions{IncludeUsage: true},
	}
	body, err := s.chat.ChatStream(rctx, req)
	if err == nil {
		err = rep.read(body)
		body.Close()
	} else {
		err = turnError(err)
	}
	ferr := rep.finish()
	if rep.last != 0 && rep.last != '\n' {
		fmt.Fprintln(s.stdout)
	}
	visible = rep.visible.String()
	if interrupted.Load() {
		return true, visible, nil
	}
	if err != nil {
		return false, visible, err
	}
	if ferr != nil {
		return false, visible, ferr
	}
	if rep.limit {
		fmt.Fprintln(s.stderr, "The reply reached its token limit.")
	}
	switch {
	case rep.think.unclosed():
		fmt.Fprintln(s.stderr, "The thinking did not end, so the reply has no text.")
	case rep.thinking && strings.TrimSpace(rep.visible.String()) == "":
		fmt.Fprintln(s.stderr, "The reply held only thinking.")
	}
	return false, visible, nil
}

// turnError turns an error of the chat call into the error of the command.
// The daemon errors keep their exit codes. A refusal of the chat is a failed
// reply.
func turnError(err error) error {
	if errors.Is(err, client.ErrNotRunning) || errors.Is(err, client.ErrNoAnswer) {
		return apiError(err)
	}
	var ce *client.Error
	if errors.As(err, &ce) {
		code := ce.Code
		if code == "" {
			code = codeReplyFailed
		}
		message := plain(ce.Message)
		if message == "" {
			message = "The reply failed."
		}
		return serveError{exit: exitFailed, code: plain(code), message: message}
	}
	return serveError{exit: exitFailed, code: codeReplyFailed, message: "The reply failed."}
}

// reply is one streamed reply. Its text goes to out after the filters: the
// thinking is left out, and control characters are written as escapes.
type reply struct {
	out     io.Writer
	status  *progressWriter // shows "thinking..." on a terminal; nil otherwise
	think   thinkFilter
	safe    safeText
	visible strings.Builder // the text of the reply, without thinking and before the escapes
	last    byte            // the last byte written to out; 0 before the first write
	// thinkBytes counts the thinking of the reply: the reasoning fields and
	// the text inside the thinking blocks.
	thinkBytes int
	// maxThink and maxVisible are the bounds of one reply, in bytes.
	maxThink   int
	maxVisible int
	// thinking is set when any thinking arrived, in a field or in a block.
	thinking bool
	// limit is set when a choice ended at its token limit.
	limit bool
}

// The bounds of one reply, in bytes. runDeps can replace them in a test.
const (
	maxThinkBytes = 1 << 20
	maxReplyBytes = 8 << 20
)

// streamChunk is one event of the stream, with the fields that spork run reads.
// The thinking fields are not in apitypes, which carries only the answer.
type streamChunk struct {
	Choices []struct {
		Delta struct {
			Content          *string `json:"content"`
			ReasoningContent *string `json:"reasoning_content"`
			Reasoning        *string `json:"reasoning"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Error *apitypes.ChatFault `json:"error"`
}

// read reads the events of the stream. An event is its data lines, joined by
// a line feed, and it ends with a blank line. It returns nil when the stream
// ends with [DONE]. Any other end is a failed reply.
func (r *reply) read(src io.Reader) error {
	sc := bufio.NewScanner(src)
	sc.Buffer(make([]byte, 0, 4096), maxStreamLine)
	var data []string
	sawField := false
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			if len(data) == 0 {
				continue
			}
			payload := strings.Join(data, "\n")
			data = data[:0]
			if payload == apitypes.ChatStreamDone {
				return nil
			}
			if err := r.chunk(payload); err != nil {
				return err
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			sawField = true
			continue
		}
		name, value, _ := strings.Cut(line, ":")
		switch name {
		case "data":
			sawField = true
			data = append(data, strings.TrimPrefix(value, " "))
		case "event", "id", "retry":
			sawField = true
		default:
			// A line that is no field before the first event is not a stream,
			// such as a plain JSON answer.
			if !sawField {
				return serveError{exit: exitFailed, code: codeReplyBadStream,
					message: "The daemon did not send a stream."}
			}
		}
	}
	if err := sc.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return serveError{exit: exitFailed, code: codeReplyBadStream,
				message: "The engine sent a line that is over 64 KiB."}
		}
		return serveError{exit: exitFailed, code: codeReplyCutOff, message: "The reply was cut off."}
	}
	if !sawField {
		return serveError{exit: exitFailed, code: codeReplyBadStream,
			message: "The daemon did not send a stream."}
	}
	return serveError{exit: exitFailed, code: codeReplyCutOff, message: "The reply was cut off."}
}

// chunk handles the data of one event. The text of a bad event is not put in
// the error: the event may hold the reply.
func (r *reply) chunk(data string) error {
	var c streamChunk
	if err := json.Unmarshal([]byte(data), &c); err != nil {
		return serveError{exit: exitFailed, code: codeReplyBadStream,
			message: "The engine sent an event that is not valid."}
	}
	if c.Error != nil {
		return serveError{exit: exitFailed, code: codeReplyFailed,
			message: "The engine stopped the reply: " + plain(c.Error.Message)}
	}
	if len(c.Choices) == 0 {
		return nil
	}
	first := c.Choices[0]
	for _, field := range []*string{first.Delta.ReasoningContent, first.Delta.Reasoning} {
		if field != nil && *field != "" {
			r.markThinking()
			if err := r.addThinking(len(*field)); err != nil {
				return err
			}
		}
	}
	if first.Delta.Content != nil {
		if err := r.content(*first.Delta.Content); err != nil {
			return err
		}
	}
	if first.FinishReason != nil && *first.FinishReason == "length" {
		r.limit = true
	}
	return nil
}

// addThinking counts n bytes of thinking. Past the bound, the reply stops.
func (r *reply) addThinking(n int) error {
	r.thinkBytes += n
	if r.thinkBytes > r.maxThink {
		return serveError{exit: exitFailed, code: codeReplyBadStream,
			message: "The model kept thinking past the limit, so Spork stopped the reply."}
	}
	return nil
}

// markThinking records thinking and shows it, while no text has arrived.
func (r *reply) markThinking() {
	r.thinking = true
	if r.status != nil && strings.TrimSpace(r.visible.String()) == "" {
		r.status.show("thinking...")
	}
}

// content filters the text of one delta and prints the text that is left.
func (r *reply) content(s string) error {
	before := r.think.dropped
	vis := r.think.feed(s)
	if r.think.entered {
		r.markThinking()
	}
	if err := r.addThinking(r.think.dropped - before); err != nil {
		return err
	}
	return r.emit(vis)
}

// finish prints what the filters still hold, and clears the progress line.
func (r *reply) finish() error {
	if err := r.emit(r.think.finish()); err != nil {
		return err
	}
	if r.status != nil {
		r.status.clear()
	}
	return r.write(r.safe.flush())
}

// emit prints visible text, after the escapes of the control characters. Past
// the bound, the reply stops, and the text shown before it stays.
func (r *reply) emit(vis string) error {
	if vis == "" {
		return nil
	}
	if r.visible.Len()+len(vis) > r.maxVisible {
		return serveError{exit: exitFailed, code: codeReplyTooLong,
			message: "The reply passed the size limit, so Spork stopped it."}
	}
	if r.status != nil {
		r.status.clear()
	}
	r.visible.WriteString(vis)
	return r.write(r.safe.feed(vis))
}

// write prints escaped text to out.
func (r *reply) write(text string) error {
	if text == "" {
		return nil
	}
	if _, err := io.WriteString(r.out, text); err != nil {
		return fmt.Errorf("print the reply: %w", err)
	}
	r.last = text[len(text)-1]
	return nil
}

// maxHeldBlanks is the most white space, and the most text of a tag, that
// the filter holds before it decides that the reply is text.
const maxHeldBlanks = 64 << 10

// thinkFilter hides the thinking block of a reply: a <think> block that
// opens the reply and closes with </think>. It holds the white space before
// the block and the bytes that may begin a tag, so a tag split over two
// chunks is still found.
type thinkFilter struct {
	state int
	// pending holds the white space and the start of the text that is not
	// decided yet, or the end of a thinking block.
	pending string
	// entered is set once a thinking block has opened.
	entered bool
	// dropped counts the bytes of the text inside a thinking block.
	dropped int
}

// The states of thinkFilter.
const (
	thStart = iota // no visible text yet
	thText         // the reply shows its text
	thThink        // inside the thinking block
	thAfter        // after the block: the white space before the text is dropped
)

const (
	thinkOpen   = "<think>"
	thinkClose  = "</think>"
	thinkBlanks = " \t\r\n"
)

// feed returns the visible part of s.
func (f *thinkFilter) feed(s string) string {
	var out strings.Builder
	for {
		switch f.state {
		case thText:
			out.WriteString(s)
			return out.String()
		case thAfter:
			t := strings.TrimLeft(s, thinkBlanks)
			if t == "" {
				return out.String()
			}
			f.state = thText
			s = t
		case thThink:
			f.dropped += len(s)
			text := f.pending + s
			f.pending = ""
			i := strings.Index(text, thinkClose)
			if i < 0 {
				keep := max(len(text)-(len(thinkClose)-1), 0)
				f.pending = text[keep:]
				return out.String()
			}
			s = text[i+len(thinkClose):]
			f.state = thAfter
		case thStart:
			text := f.pending + s
			f.pending = ""
			if len(text) > maxHeldBlanks {
				f.state = thText
				s = text
				continue
			}
			t := strings.TrimLeft(text, thinkBlanks)
			switch {
			case t == "":
				f.pending = text
				return out.String()
			case strings.HasPrefix(t, thinkOpen):
				f.state = thThink
				f.entered = true
				s = t[len(thinkOpen):]
			case strings.HasPrefix(thinkOpen, t):
				f.pending = text
				return out.String()
			default:
				f.state = thText
				s = text
			}
		}
	}
}

// finish returns the text that is held back when the reply ends. A block
// that never closed prints nothing more.
func (f *thinkFilter) finish() string {
	p := f.pending
	f.pending = ""
	if f.state == thStart {
		f.state = thText
		return p
	}
	return ""
}

// unclosed reports whether the reply ended inside a thinking block.
func (f *thinkFilter) unclosed() bool { return f.state == thThink }

// safeText writes text so that it cannot drive a terminal. Control
// characters, other than the line break and the tab, and the bidirectional
// overrides become escapes. A multi-byte rune split over two chunks is held
// until the next chunk.
type safeText struct {
	tail string
}

// feed returns the escaped form of text, after the bytes that the last call
// held back.
func (s *safeText) feed(text string) string {
	data := s.tail + text
	s.tail = ""
	var b strings.Builder
	for data != "" {
		if !utf8.FullRuneInString(data) {
			s.tail = data
			break
		}
		r, n := utf8.DecodeRuneInString(data)
		switch {
		case r == utf8.RuneError && n == 1:
			fmt.Fprintf(&b, `\x%02x`, data[0])
		case r == '\n' || r == '\t':
			b.WriteByte(byte(r))
		case unsafeRune(r):
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteString(data[:n])
		}
		data = data[n:]
	}
	return b.String()
}

// flush returns the escaped form of the bytes that the last call held back.
func (s *safeText) flush() string {
	var b strings.Builder
	for i := 0; i < len(s.tail); i++ {
		fmt.Fprintf(&b, `\x%02x`, s.tail[i])
	}
	s.tail = ""
	return b.String()
}

// unsafeRune reports whether a rune must be escaped on a screen. It holds the
// control characters, the bidirectional controls, the separators and the
// invisible format characters that hide or reorder text. The joiners that
// scripts and emoji need are not in the set.
func unsafeRune(r rune) bool {
	switch {
	case r < 0x20, r >= 0x7f && r <= 0x9f:
		return true
	case r == 0x061c, r == 0x200e, r == 0x200f:
		return true
	case r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
		return true
	case r == 0x200b, r >= 0x2060 && r <= 0x2064:
		return true
	case r == 0x2028, r == 0x2029, r == 0xfeff:
		return true
	case r >= 0xe0000 && r <= 0xe007f:
		return true
	}
	return false
}
