package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
)

// fakeChat is a chatAPI with a scripted answer to each chat call. It keeps
// the requests that it got.
type fakeChat struct {
	*fakeFleet

	mu       sync.Mutex
	requests []apitypes.ChatRequest

	// body gives the stream of the call with the given number, from zero.
	body func(ctx context.Context, call int) io.Reader
	// err, when set, is the error of every call.
	err error
	// started receives one value when a call starts.
	started chan struct{}
}

// ChatStream records the request and answers with the scripted stream.
func (f *fakeChat) ChatStream(ctx context.Context, req apitypes.ChatRequest) (io.ReadCloser, error) {
	f.mu.Lock()
	f.requests = append(f.requests, req)
	call := len(f.requests) - 1
	f.mu.Unlock()
	if f.started != nil {
		f.started <- struct{}{}
	}
	if f.err != nil {
		return nil, f.err
	}
	return io.NopCloser(f.body(ctx, call)), nil
}

// sent returns the requests of the chat calls, in order.
func (f *fakeChat) sent() []apitypes.ChatRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]apitypes.ChatRequest(nil), f.requests...)
}

// scripted answers call n with bodies[n], and the last body repeats.
func scripted(bodies ...string) func(context.Context, int) io.Reader {
	return func(_ context.Context, call int) io.Reader {
		return strings.NewReader(bodies[min(call, len(bodies)-1)])
	}
}

// waitReader is a reader that returns only when its context ends.
type waitReader struct{ ctx context.Context }

func (w *waitReader) Read([]byte) (int, error) {
	<-w.ctx.Done()
	return 0, w.ctx.Err()
}

// sse writes one event of the stream.
func sse(v any) string {
	b, _ := json.Marshal(v)
	return "data: " + string(b) + "\n\n"
}

// textEvent is an event with a piece of the reply.
func textEvent(text string) string {
	return sse(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": text}}}})
}

// done is the end of a stream.
const done = "data: [DONE]\n\n"

// readyFleet has the model ready, so that a chat starts with no load.
func readyFleet(model string) *fakeFleet {
	return &fakeFleet{models: demoModels(),
		steps: []fleetStep{{insts: []apitypes.Instance{readyInst("i-1", model)}}}}
}

// chatDeps returns the dependencies of spork run with the fakes. The terminal
// is the reader term, when it is not nil.
func chatDeps(c *fakeChat, term io.Reader) *runDeps {
	deps := &runDeps{
		serveDeps: fakeServeDeps(c.fakeFleet),
		chat:      func(config.Layout) (chatAPI, error) { return c, nil },
	}
	deps.isTerminal = func(f any) bool { return term != nil && f == term }
	return deps
}

// runWithInput runs spork run with the standard input.
func runWithInput(t *testing.T, cmd *cobra.Command, in io.Reader, args ...string) result {
	t.Helper()
	cmd.SetIn(in)
	return runCmd(t, cmd, args...)
}

// messagesOf returns the messages of a request as "role: content" lines.
func messagesOf(req apitypes.ChatRequest) []string {
	var out []string
	for _, m := range req.Messages {
		out = append(out, m.Role+": "+m.Content)
	}
	return out
}

// TestReadChatStream checks the text that a stream prints, and how it ends.
func TestReadChatStream(t *testing.T) {
	long := "data: " + strings.Repeat("x", maxStreamLine) + "\n\n"
	tests := []struct {
		name      string
		input     string
		want      string // the text that is printed
		limit     bool
		thinking  bool
		wantCode  string // the code of the error, or "" for none
		wantNoEsc bool
	}{
		{name: "text and the end", input: textEvent("Hel") + textEvent("lo") + done, want: "Hello"},
		{
			name:     "reasoning is not printed",
			input:    sse(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"reasoning_content": "secret"}}}}) + textEvent("Answer") + done,
			want:     "Answer",
			thinking: true,
		},
		{name: "a think block is not printed", input: textEvent("<think>plan it</think>\nThe answer.") + done, want: "The answer.", thinking: true},
		{name: "finish reason length", input: textEvent("cut") + sse(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{}, "finish_reason": "length"}}}) + done, want: "cut", limit: true},
		{name: "an error event", input: textEvent("part") + sse(map[string]any{"error": map[string]any{"message": "out of memory", "type": "server_error"}}), want: "part", wantCode: codeReplyFailed},
		{name: "the stream ends before DONE", input: textEvent("part"), want: "part", wantCode: codeReplyCutOff},
		{name: "a line over 64 KiB", input: long + done, wantCode: codeReplyBadStream},
		{name: "an event that is not JSON", input: "data: {not json\n\n" + done, wantCode: codeReplyBadStream},
		{name: "an escape in a chunk", input: textEvent("\x1b[31mred\x1b[0m") + done, want: `\u001b[31mred\u001b[0m`, wantNoEsc: true},
		{name: "an escape split over two chunks", input: textEvent("a\x1b") + textEvent("[2Jb") + done, want: `a\u001b[2Jb`, wantNoEsc: true},
		{name: "a bidi override", input: textEvent("ab\u202ecd") + done, want: `ab\u202ecd`, wantNoEsc: true},
		{name: "a carriage return", input: textEvent("one\rtwo\nthree\tfour") + done, want: `one\u000dtwo` + "\n" + "three\tfour", wantNoEsc: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			rep := &reply{out: &out}
			err := rep.read(strings.NewReader(tt.input))
			if ferr := rep.finish(); ferr != nil {
				t.Fatalf("finish: %v", ferr)
			}
			if got := out.String(); got != tt.want {
				t.Errorf("printed %q, want %q", got, tt.want)
			}
			if tt.wantNoEsc && strings.ContainsRune(out.String(), 0x1b) {
				t.Error("the output holds an escape byte")
			}
			if rep.limit != tt.limit || rep.thinking != tt.thinking {
				t.Errorf("limit = %v, thinking = %v", rep.limit, rep.thinking)
			}
			if tt.wantCode == "" {
				if err != nil {
					t.Errorf("read: %v", err)
				}
				return
			}
			var se serveError
			if !errors.As(err, &se) || se.code != tt.wantCode {
				t.Errorf("error = %v, want code %s", err, tt.wantCode)
			}
		})
	}
}

// TestThinkFilterAcrossChunks checks that a think block is hidden when its
// tags are split over chunks, and that a block that never closes prints
// nothing more.
func TestThinkFilterAcrossChunks(t *testing.T) {
	tests := []struct {
		name   string
		chunks []string
		want   string
	}{
		{"split open tag", []string{"<thi", "nk>secret</think>Shown"}, "Shown"},
		{"split close tag", []string{"<think>secret</th", "ink>Shown"}, "Shown"},
		{"split close tag over three chunks", []string{"<think>a</", "thi", "nk>Shown"}, "Shown"},
		{"a block that never closes", []string{"<think>never ends", " and more"}, ""},
		{"a text that starts like a tag", []string{"<thing>", " here"}, "<thing> here"},
		{"white space before the block", []string{"\n", "<think>x</think>", "\n Shown"}, "\nShown"},
		{"a tag in the middle is text", []string{"Hi <think>x</think>"}, "Hi <think>x</think>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var f thinkFilter
			var got strings.Builder
			for _, c := range tt.chunks {
				got.WriteString(f.feed(c))
			}
			got.WriteString(f.finish())
			if got.String() != tt.want {
				t.Errorf("visible = %q, want %q", got.String(), tt.want)
			}
		})
	}
}

// TestSafeTextAcrossChunks checks the escapes of control characters, and that
// a multi-byte rune split over two chunks is printed whole.
func TestSafeTextAcrossChunks(t *testing.T) {
	tests := []struct {
		name   string
		chunks []string
		want   string
	}{
		{"a bell and a backspace", []string{"a\x07b\x08c"}, `a\u0007b\u0008c`},
		{"a C1 control", []string{"x\u009by"}, `x\u009by`},
		{"a direction isolate", []string{"x\u2067y\u2069z"}, `x\u2067y\u2069z`},
		{"keeps the line feed and the tab", []string{"a\n\tb"}, "a\n\tb"},
		{"a rune split over two chunks", []string{"caf\xc3", "\xa9!"}, "café!"},
		{"a rune split over three chunks", []string{"\xe2", "\x82", "\xac"}, "€"},
		{"an invalid byte", []string{"a\xffb"}, `a\xffb`},
		{"a held tail at the end", []string{"end\xc3"}, `end\xc3`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var s safeText
			var got strings.Builder
			for _, c := range tt.chunks {
				got.WriteString(s.feed(c))
			}
			got.WriteString(s.flush())
			if got.String() != tt.want {
				t.Errorf("output = %q, want %q", got.String(), tt.want)
			}
		})
	}
}

// TestReadInputLine checks the bound of one line of input: a line over 1 MiB
// is dropped, and the next line reads as usual.
func TestReadInputLine(t *testing.T) {
	long := strings.Repeat("a", maxInputBytes+1) + "\n"
	in := bufio.NewReader(strings.NewReader(long + "ok\r\nlast"))
	if _, err := readInputLine(in); !errors.Is(err, errLineTooLong) {
		t.Fatalf("first line: err = %v, want errLineTooLong", err)
	}
	if got, err := readInputLine(in); err != nil || got != "ok" {
		t.Errorf("second line = %q, %v", got, err)
	}
	if got, err := readInputLine(in); err != nil || got != "last" {
		t.Errorf("last line without a break = %q, %v", got, err)
	}
	if _, err := readInputLine(in); !errors.Is(err, io.EOF) {
		t.Errorf("after the end: err = %v, want EOF", err)
	}
}

// TestRunPipedInputAnswersOnce checks one request with one user message, the
// reply on standard output, and no banner.
func TestRunPipedInputAnswersOnce(t *testing.T) {
	c := &fakeChat{fakeFleet: readyFleet("demo-mirepoix-9b"), body: scripted(textEvent("Hello") + done)}
	got := runWithInput(t, newRunCmd(chatDeps(c, nil)), strings.NewReader("hi\n"), "demo-mirepoix-9b")
	got.wantCode(t, ExitOK)
	if got.stdout != "Hello\n" {
		t.Errorf("stdout = %q, want the reply and a line feed", got.stdout)
	}
	if strings.Contains(got.stderr, "Type /exit") {
		t.Errorf("stderr shows a banner: %q", got.stderr)
	}
	reqs := c.sent()
	if len(reqs) != 1 || !slices.Equal(messagesOf(reqs[0]), []string{"user: hi"}) {
		t.Fatalf("requests = %+v", reqs)
	}
	if reqs[0].Model != "mirepoix-9b" || !reqs[0].Stream || reqs[0].StreamOptions == nil || !reqs[0].StreamOptions.IncludeUsage {
		t.Errorf("request = %+v", reqs[0])
	}
}

// TestRunPromptArgsAndPipe checks how the words and the piped input join.
func TestRunPromptArgsAndPipe(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		stdin string
		want  string
	}{
		{"words", []string{"hi", "there"}, "", "hi there"},
		{"words and piped input", []string{"summarize"}, "more text\n", "summarize\n\nmore text"},
		{"piped input only", nil, "only this\n", "only this"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &fakeChat{fakeFleet: readyFleet("demo-mirepoix-9b"), body: scripted(done)}
			args := append([]string{"demo-mirepoix-9b"}, tt.args...)
			got := runWithInput(t, newRunCmd(chatDeps(c, nil)), strings.NewReader(tt.stdin), args...)
			got.wantCode(t, ExitOK)
			reqs := c.sent()
			if len(reqs) != 1 || !slices.Equal(messagesOf(reqs[0]), []string{"user: " + tt.want}) {
				t.Errorf("messages = %v, want user: %q", reqs, tt.want)
			}
		})
	}
}

// TestRunEmptyPromptIsUsage checks that a prompt with no text ends with exit
// code 2, before the model loads.
func TestRunEmptyPromptIsUsage(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		stdin string
	}{
		{"an empty word", []string{"  "}, ""},
		{"empty piped input", nil, "\n  \n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := readyFleet("demo-mirepoix-9b")
			c := &fakeChat{fakeFleet: f, body: scripted(done)}
			args := append([]string{"demo-mirepoix-9b"}, tt.args...)
			got := runWithInput(t, newRunCmd(chatDeps(c, nil)), strings.NewReader(tt.stdin), args...)
			got.wantCode(t, ExitUsage)
			if len(c.sent()) != 0 {
				t.Errorf("a request was sent for an empty prompt")
			}
			if started, _, _ := f.calls(); len(started) != 0 {
				t.Errorf("the model was started for an empty prompt")
			}
		})
	}
}

// TestRunPipedInputOverOneMiB checks that piped input over 1 MiB is refused.
func TestRunPipedInputOverOneMiB(t *testing.T) {
	c := &fakeChat{fakeFleet: readyFleet("demo-mirepoix-9b"), body: scripted(done)}
	big := strings.Repeat("a", maxInputBytes+1)
	got := runWithInput(t, newRunCmd(chatDeps(c, nil)), strings.NewReader(big), "demo-mirepoix-9b")
	got.wantCode(t, ExitUsage)
	if !strings.Contains(got.stderr, "[input_too_long]") || len(c.sent()) != 0 {
		t.Errorf("stderr = %q, requests = %d", got.stderr, len(c.sent()))
	}
}

// pipeInput is the standard input of a session: lines written by the test
// arrive one at a time, as a terminal delivers them.
type pipeInput struct {
	r *io.PipeReader
	w *io.PipeWriter
}

func newPipeInput() pipeInput {
	r, w := io.Pipe()
	return pipeInput{r: r, w: w}
}

// send writes one line of input. It returns when the session has read it.
func (p pipeInput) send(line string) { _, _ = io.WriteString(p.w, line+"\n") }

// TestRunInteractive checks a session: the history in each request, /clear,
// and the line that says the model stays loaded.
func TestRunInteractive(t *testing.T) {
	in := newPipeInput()
	c := &fakeChat{fakeFleet: readyFleet("demo-mirepoix-9b"), body: scripted(textEvent("first reply")+done, textEvent("second reply")+done, textEvent("third")+done)}
	var got result
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		deps := chatDeps(c, in.r)
		got = runWithInput(t, newRunCmd(deps), in.r, "demo-mirepoix-9b")
	}()
	in.send("hello")
	in.send("again")
	in.send("/clear")
	in.send("fresh")
	in.send("/exit")
	<-finished
	got.wantCode(t, ExitOK)

	reqs := c.sent()
	if len(reqs) != 3 {
		t.Fatalf("requests = %d, want 3", len(reqs))
	}
	want := [][]string{
		{"user: hello"},
		{"user: hello", "assistant: first reply", "user: again"},
		{"user: fresh"},
	}
	for i := range want {
		if !slices.Equal(messagesOf(reqs[i]), want[i]) {
			t.Errorf("request %d messages = %v, want %v", i, messagesOf(reqs[i]), want[i])
		}
	}
	if !strings.Contains(got.stderr, "Chatting with Mirepoix 9B. Type /exit to leave.") {
		t.Errorf("stderr has no banner: %q", got.stderr)
	}
	if !strings.Contains(got.stderr, "Mirepoix 9B stays loaded. Unload it with spork unload demo-mirepoix-9b.") {
		t.Errorf("stderr has no leave line: %q", got.stderr)
	}
}

// TestRunInteractiveLongLineGoesOn checks that a line over 1 MiB is refused
// with one message, and that the session goes on.
func TestRunInteractiveLongLineGoesOn(t *testing.T) {
	in := newPipeInput()
	c := &fakeChat{fakeFleet: readyFleet("demo-mirepoix-9b"), body: scripted(textEvent("ok") + done)}
	var got result
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		got = runWithInput(t, newRunCmd(chatDeps(c, in.r)), in.r, "demo-mirepoix-9b")
	}()
	_, _ = io.WriteString(in.w, strings.Repeat("a", maxInputBytes+1)+"\n")
	in.send("short")
	in.send("/exit")
	<-finished
	got.wantCode(t, ExitOK)
	if strings.Count(got.stderr, "[input_too_long]") != 1 {
		t.Errorf("stderr = %q, want one refusal", got.stderr)
	}
	reqs := c.sent()
	if len(reqs) != 1 || !slices.Equal(messagesOf(reqs[0]), []string{"user: short"}) {
		t.Errorf("requests = %+v", reqs)
	}
}

// TestRunInterruptStopsTheReplyThenLeaves checks that a Ctrl+C during a reply
// cancels the request and keeps the partial reply, and that the session goes
// on.
func TestRunInterruptStopsTheReplyThenLeaves(t *testing.T) {
	in := newPipeInput()
	started := make(chan struct{}, 4)
	c := &fakeChat{fakeFleet: readyFleet("demo-mirepoix-9b"),
		body:    waitOrReply,
		started: started}
	interrupt := make(chan struct{}, 1)
	deps := chatDeps(c, in.r)
	deps.interrupts = func() (<-chan struct{}, func()) { return interrupt, func() {} }

	var got result
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		got = runWithInput(t, newRunCmd(deps), in.r, "demo-mirepoix-9b")
	}()
	in.send("hello")
	<-started
	interrupt <- struct{}{}
	in.send("next")
	in.send("/exit")
	<-finished
	got.wantCode(t, ExitOK)

	if !strings.Contains(got.stderr, "[stopped]") {
		t.Errorf("stderr = %q, want [stopped]", got.stderr)
	}
	reqs := c.sent()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	want := []string{"user: hello", "assistant: Partial", "user: next"}
	if !slices.Equal(messagesOf(reqs[1]), want) {
		t.Errorf("second request = %v, want %v", messagesOf(reqs[1]), want)
	}
}

// waitOrReply answers the first call with a partial reply that waits for
// the cancel, and the next calls with a full reply.
func waitOrReply(ctx context.Context, call int) io.Reader {
	if call == 0 {
		return io.MultiReader(strings.NewReader(textEvent("Partial")), &waitReader{ctx: ctx})
	}
	return strings.NewReader(textEvent("Done") + done)
}

// TestRunInterruptAtThePromptLeaves checks that a Ctrl+C at the prompt leaves
// with exit code 0 and the leave line.
func TestRunInterruptAtThePromptLeaves(t *testing.T) {
	in := newPipeInput()
	interrupt := make(chan struct{}, 1)
	interrupt <- struct{}{}
	deps := chatDeps(&fakeChat{fakeFleet: readyFleet("demo-mirepoix-9b"), body: scripted(done)}, in.r)
	deps.interrupts = func() (<-chan struct{}, func()) { return interrupt, func() {} }
	got := runWithInput(t, newRunCmd(deps), in.r, "demo-mirepoix-9b")
	got.wantCode(t, ExitOK)
	if !strings.Contains(got.stderr, "Mirepoix 9B stays loaded. Unload it with spork unload demo-mirepoix-9b.") {
		t.Errorf("stderr = %q", got.stderr)
	}
}

// TestRunOneReplyInterrupted checks that a Ctrl+C during a one-reply run ends
// with exit code 130.
func TestRunOneReplyInterrupted(t *testing.T) {
	started := make(chan struct{}, 4)
	c := &fakeChat{fakeFleet: readyFleet("demo-mirepoix-9b"),
		body:    func(ctx context.Context, call int) io.Reader { return waitOrReply(ctx, 0) },
		started: started}
	interrupt := make(chan struct{}, 1)
	deps := chatDeps(c, nil)
	deps.interrupts = func() (<-chan struct{}, func()) { return interrupt, func() {} }
	go func() {
		<-started
		interrupt <- struct{}{}
	}()
	got := runWithInput(t, newRunCmd(deps), strings.NewReader(""), "demo-mirepoix-9b", "hello")
	got.wantCode(t, exitInterrupted)
}

// TestRunRefusedAndFailedLoad checks the exit codes of a load that the
// daemon refuses, and of a load that fails.
func TestRunRefusedAndFailedLoad(t *testing.T) {
	t.Run("refused", func(t *testing.T) {
		f := &fakeFleet{models: demoModels(), startErr: &client.Error{Status: 409, Code: apitypes.CodeBusy, Message: "busy"}}
		c := &fakeChat{fakeFleet: f, body: scripted(done)}
		got := runWithInput(t, newRunCmd(chatDeps(c, nil)), strings.NewReader(""), "demo-brioche-27b", "hi")
		got.wantCode(t, exitRefused)
		if len(c.sent()) != 0 {
			t.Error("a chat was sent after a refused load")
		}
	})
	t.Run("failed", func(t *testing.T) {
		failed := failedInst("i-1", "demo-mirepoix-9b", &apitypes.InstanceFailure{Code: "engine_exited", Message: "The engine stopped."})
		f := &fakeFleet{models: demoModels(), startAnswer: fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceStarting),
			steps: []fleetStep{{}, {insts: []apitypes.Instance{failed}}}}
		c := &fakeChat{fakeFleet: f, body: scripted(done)}
		got := runWithInput(t, newRunCmd(chatDeps(c, nil)), strings.NewReader(""), "demo-mirepoix-9b", "hi")
		got.wantCode(t, exitFailed)
		if len(c.sent()) != 0 {
			t.Error("a chat was sent after a failed load")
		}
	})
}

// TestRunLoadsFirst checks that a model that is not loaded starts and waits,
// and that the chat follows.
func TestRunLoadsFirst(t *testing.T) {
	f := &fakeFleet{models: demoModels(),
		startAnswer: fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceStarting),
		steps: []fleetStep{
			{},
			{insts: []apitypes.Instance{readyInst("i-1", "demo-mirepoix-9b")}},
		}}
	c := &fakeChat{fakeFleet: f, body: scripted(textEvent("hi back") + done)}
	got := runWithInput(t, newRunCmd(chatDeps(c, nil)), strings.NewReader(""), "demo-mirepoix-9b", "hi")
	got.wantCode(t, ExitOK)
	if started, _, _ := f.calls(); len(started) != 1 || started[0].Model != "demo-mirepoix-9b" {
		t.Errorf("starts = %+v", started)
	}
	if got.stdout != "hi back\n" {
		t.Errorf("stdout = %q", got.stdout)
	}
}

// TestRunReplyFailuresAndNotes checks the exit codes of a failed reply, and
// the notes that a reply can end with.
func TestRunReplyFailuresAndNotes(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		err        error
		wantExit   int
		wantStderr string
		wantStdout string
	}{
		{name: "an engine error", body: textEvent("x") + sse(map[string]any{"error": map[string]any{"message": "boom"}}), wantExit: exitFailed, wantStderr: "[reply_failed]", wantStdout: "x\n"},
		{name: "cut off", body: textEvent("x"), wantExit: exitFailed, wantStderr: "The reply was cut off. [reply_cut_off]", wantStdout: "x\n"},
		{name: "the token limit", body: textEvent("x") + sse(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{}, "finish_reason": "length"}}}) + done, wantExit: ExitOK, wantStderr: "The reply reached its token limit.", wantStdout: "x\n"},
		{name: "only thinking", body: textEvent("<think>nothing shown") + done, wantExit: ExitOK, wantStderr: "The reply held only thinking.", wantStdout: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &fakeChat{fakeFleet: readyFleet("demo-mirepoix-9b"), body: scripted(tt.body)}
			got := runWithInput(t, newRunCmd(chatDeps(c, nil)), strings.NewReader(""), "demo-mirepoix-9b", "hi")
			got.wantCode(t, tt.wantExit)
			if !strings.Contains(got.stderr, tt.wantStderr) {
				t.Errorf("stderr = %q, want %q", got.stderr, tt.wantStderr)
			}
			if got.stdout != tt.wantStdout {
				t.Errorf("stdout = %q, want %q", got.stdout, tt.wantStdout)
			}
		})
	}
}

// TestRunNeverLogsText checks that neither the prompt nor the reply reaches
// the log, or the text of an error.
func TestRunNeverLogsText(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	const prompt = "tell me about the secret garden"
	const reply = "the garden is full of blue herbs"
	c := &fakeChat{fakeFleet: readyFleet("demo-mirepoix-9b"),
		body: scripted(textEvent(reply)+done, textEvent(reply)+sse(map[string]any{"error": map[string]any{"message": "failed"}}))}
	first := runWithInput(t, newRunCmd(chatDeps(c, nil)), strings.NewReader(""), "demo-mirepoix-9b", prompt)
	first.wantCode(t, ExitOK)
	second := runWithInput(t, newRunCmd(chatDeps(c, nil)), strings.NewReader(""), "demo-mirepoix-9b", prompt)
	second.wantCode(t, exitFailed)

	for name, text := range map[string]string{"log": logs.String(), "stderr": first.stderr + second.stderr} {
		if strings.Contains(text, "secret garden") || strings.Contains(text, "blue herbs") {
			t.Errorf("the %s holds the prompt or the reply: %q", name, text)
		}
	}
}

// TestRunHistoryBoundRefusesTheTurn checks that a full history refuses a new
// turn, and sends no request.
func TestRunHistoryBoundRefusesTheTurn(t *testing.T) {
	c := &fakeChat{fakeFleet: readyFleet("demo-mirepoix-9b"), body: scripted(done)}
	s := &session{deps: chatDeps(c, nil), chat: c, inst: readyInst("i-1", "demo-mirepoix-9b")}
	s.history = make([]apitypes.ChatMessage, maxTurns)
	ch := make(chan struct{})
	stopped, err := s.turn(context.Background(), ch, "one more")
	if stopped || !strings.Contains(fmt.Sprint(err), "[history_full]") {
		t.Errorf("turn = %v, %v; want history_full", stopped, err)
	}
	if len(c.sent()) != 0 {
		t.Error("a request was sent with a full history")
	}
}

// TestRunNotRunningEndsWithThree checks that a daemon that is not running
// ends the command with exit code 3 and the one line of the serve commands.
func TestRunNotRunningEndsWithThree(t *testing.T) {
	f := &fakeFleet{modelsErr: fmt.Errorf("%w: test", client.ErrNotRunning)}
	c := &fakeChat{fakeFleet: f, body: scripted(done)}
	got := runWithInput(t, newRunCmd(chatDeps(c, nil)), strings.NewReader(""), "demo-mirepoix-9b", "hi")
	got.wantCode(t, exitNotRunning)
	if !strings.Contains(got.stderr, "[not_running]") {
		t.Errorf("stderr = %q", got.stderr)
	}
}

// TestRunAgainstDemoDaemon runs one reply against a demo daemon of this
// process.
func TestRunAgainstDemoDaemon(t *testing.T) {
	d := startTestDaemon(t)
	setModelOptions(t, d, "demo-mirepoix-9b", map[string]any{"load-time": 0.2})
	got := runWithInput(t, newRunCmd(&runDeps{serveDeps: fastDeps(), chat: func(l config.Layout) (chatAPI, error) {
		c, err := client.New(l)
		if err != nil {
			return nil, err
		}
		return c, nil
	}}), strings.NewReader(""), "demo-mirepoix-9b", "hello")
	got.wantCode(t, ExitOK)
	if strings.TrimSpace(got.stdout) == "" {
		t.Errorf("the reply is empty; stderr = %q", got.stderr)
	}
}
