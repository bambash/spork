package chats

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

var t0 = time.Date(2026, time.December, 21, 9, 0, 0, 0, time.UTC)

// testClock is a clock that a test moves.
type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *testClock) add(d time.Duration) { c.mu.Lock(); c.now = c.now.Add(d); c.mu.Unlock() }

// counter gives each read the next number, so the IDs of a test differ.
type counter struct {
	mu sync.Mutex
	n  uint32
}

func (c *counter) Read(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v := c.n + 0x00010203
	c.n++
	for i := range p {
		p[i] = byte(v >> (8 * (len(p) - 1 - i)))
	}
	return len(p), nil
}

// keepSwitch is the setting of a test. Its error, when set, makes the read
// fail.
type keepSwitch struct {
	mu  sync.Mutex
	on  bool
	err error
}

func (k *keepSwitch) Keep() (bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.on, k.err
}

func (k *keepSwitch) set(on bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.on = on
}

// published records the events of the store.
type published struct {
	mu     sync.Mutex
	events []apitypes.ConversationChange
}

func (p *published) Publish(topic string, data any) {
	if topic != apitypes.TopicChats {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, data.(apitypes.ConversationChange))
}

func (p *published) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.events)
}

// syncBuffer is the log of a test. Several goroutines can log at once.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// fixture is a store in a temporary folder with its fakes.
type fixture struct {
	t     *testing.T
	dir   string
	clock *testClock
	keep  *keepSwitch
	evs   *published
	logs  *syncBuffer
	store *Store
}

// newFixture returns a store whose folder is chats in a temporary folder.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{
		t:     t,
		dir:   filepath.Join(t.TempDir(), "chats"),
		clock: &testClock{now: t0},
		keep:  &keepSwitch{on: true},
		evs:   &published{},
		logs:  &syncBuffer{},
	}
	f.store = f.open(f.dir)
	return f
}

// open returns a store on dir with the fakes of the fixture.
func (f *fixture) open(dir string) *Store {
	return Open(Options{
		Dir:    dir,
		Keep:   f.keep.Keep,
		Events: f.evs,
		Now:    f.clock.Now,
		Rand:   &counter{},
		Logger: slog.New(slog.NewTextHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})
}

// create makes a conversation with one prompt and one reply.
func (f *fixture) create(title string) apitypes.ConversationSummary {
	f.t.Helper()
	sum, err := f.store.Create(context.Background(), apitypes.ConversationCreateRequest{
		Title:    title,
		Model:    "model-a",
		Messages: sampleMessages(),
	})
	if err != nil {
		f.t.Fatalf("Create: %v", err)
	}
	return sum
}

// path returns the file of a conversation in the fixture folder.
func (f *fixture) path(id string) string { return filepath.Join(f.dir, id+".json") }

// read returns the bytes of a file of the fixture folder.
func (f *fixture) read(name string) []byte {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.dir, name))
	if err != nil {
		f.t.Fatalf("read %s: %v", name, err)
	}
	return data
}

// sampleMessages returns one prompt and one reply, with characters that
// need care in JSON and in HTML.
func sampleMessages() []apitypes.ConversationMessage {
	return []apitypes.ConversationMessage{
		{Role: apitypes.ConversationRoleUser, Content: "Say \"hi\" <b>\nline two & ü 話"},
		{
			Role:     apitypes.ConversationRoleAssistant,
			Content:  "Hi & welcome <i>\n日本",
			Thinking: "a \"thought\"",
			Ended:    apitypes.ConversationEndedDone,
		},
	}
}

// errCode returns the code of a refusal, or "" when err is not a refusal.
func errCode(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// expectCode fails the test unless err is a refusal with the code.
func expectCode(t *testing.T, err error, code string) {
	t.Helper()
	if got := errCode(err); got != code {
		t.Fatalf("error = %v (code %q), want code %q", err, got, code)
	}
}

// sameConversation fails the test unless the two conversations hold the same
// values. Times compare by instant.
func sameConversation(t *testing.T, got, want apitypes.Conversation) {
	t.Helper()
	if got.ID != want.ID || got.Title != want.Title || got.Model != want.Model || got.Revision != want.Revision {
		t.Errorf("conversation = %+v, want %+v", got, want)
	}
	if !got.CreatedAt.Equal(want.CreatedAt) || !got.UpdatedAt.Equal(want.UpdatedAt) {
		t.Errorf("times = %v %v, want %v %v", got.CreatedAt, got.UpdatedAt, want.CreatedAt, want.UpdatedAt)
	}
	if fmt.Sprint(got.Messages) != fmt.Sprint(want.Messages) {
		t.Errorf("messages = %q, want %q", got.Messages, want.Messages)
	}
}

// compactSize returns the size that the limit counts, for a conversation.
func compactSize(t *testing.T, title, model string, messages []apitypes.ConversationMessage) int {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	body := struct {
		Title    string                         `json:"title"`
		Model    string                         `json:"model"`
		Messages []apitypes.ConversationMessage `json:"messages"`
	}{title, model, messages}
	if err := enc.Encode(body); err != nil {
		t.Fatal(err)
	}
	return buf.Len() - 1
}

func TestAConversationRoundTrips(t *testing.T) {
	f := newFixture(t)
	title := `Quotes "q" <tag> & Ünïcode 話`
	sum := f.create(title)
	if sum.Revision != 1 || sum.Title != title || sum.Model != "model-a" {
		t.Fatalf("summary = %+v", sum)
	}
	want := apitypes.Conversation{
		ID: sum.ID, Title: title, Model: "model-a", CreatedAt: t0, UpdatedAt: t0, Revision: 1,
		Messages: sampleMessages(),
	}
	got, err := f.store.Get(context.Background(), sum.ID)
	if err != nil {
		t.Fatal(err)
	}
	sameConversation(t, got, want)

	clock := f.clock
	clock.add(time.Minute)
	next, err := f.store.Replace(context.Background(), sum.ID, apitypes.ConversationSaveRequest{
		Revision: 1,
		Title:    "Renamed <ü>",
		Model:    "model-b",
		Messages: []apitypes.ConversationMessage{{Role: apitypes.ConversationRoleUser, Content: "only \"one\" & \n"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if next.Revision != 2 || !next.UpdatedAt.Equal(t0.Add(time.Minute)) || !next.CreatedAt.Equal(t0) {
		t.Fatalf("replaced summary = %+v", next)
	}
	want = apitypes.Conversation{
		ID: sum.ID, Title: "Renamed <ü>", Model: "model-b", CreatedAt: t0, UpdatedAt: t0.Add(time.Minute), Revision: 2,
		Messages: []apitypes.ConversationMessage{{Role: apitypes.ConversationRoleUser, Content: "only \"one\" & \n"}},
	}

	// A second store on the same folder reads the same conversation.
	reopened := f.open(f.dir)
	got, err = reopened.Get(context.Background(), sum.ID)
	if err != nil {
		t.Fatal(err)
	}
	sameConversation(t, got, want)
}

func TestAStaleRevisionChangesNothing(t *testing.T) {
	f := newFixture(t)
	sum := f.create("first")
	before := f.read(sum.ID + ".json")
	events := f.evs.count()

	for _, rev := range []int{0, 2} {
		_, err := f.store.Replace(context.Background(), sum.ID, apitypes.ConversationSaveRequest{
			Revision: rev, Title: "changed", Model: "m", Messages: []apitypes.ConversationMessage{},
		})
		expectCode(t, err, apitypes.CodeChatRevisionStale)
		if got := errDetail(t, err, "revision"); got != 1 {
			t.Errorf("revision in detail = %v, want 1", got)
		}
	}
	if !bytes.Equal(before, f.read(sum.ID+".json")) {
		t.Error("a stale save changed the file")
	}
	if f.evs.count() != events {
		t.Error("a stale save sent an event")
	}
}

// errDetail returns one value of the detail of a refusal.
func errDetail(t *testing.T, err error, key string) any {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("error %v is not a refusal", err)
	}
	return e.Detail[key]
}

func TestEachLimitRefusesAndChangesNothing(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	sum := f.create("base")

	// refused runs a call that must fail with the code, and checks that the
	// count and the events stay the same.
	refused := func(t *testing.T, code string, call func() error) error {
		t.Helper()
		stored, err := f.store.Stored(ctx)
		if err != nil {
			t.Fatal(err)
		}
		events := f.evs.count()
		refusal := call()
		expectCode(t, refusal, code)
		if got, err := f.store.Stored(ctx); err != nil || got != stored {
			t.Errorf("Stored after the refusal = %d, %v; want %d", got, err, stored)
		}
		if got := f.evs.count(); got != events {
			t.Errorf("events after the refusal = %d, want %d", got, events)
		}
		return refusal
	}

	t.Run("title of 200 runes is accepted and 201 is refused", func(t *testing.T) {
		ok := strings.Repeat("é", MaxTitleRunes)
		if _, err := f.store.Create(ctx, apitypes.ConversationCreateRequest{Title: ok, Messages: []apitypes.ConversationMessage{}}); err != nil {
			t.Fatalf("title of %d runes: %v", MaxTitleRunes, err)
		}
		err := refused(t, apitypes.CodeChatTitleTooLong, func() error {
			_, err := f.store.Create(ctx, apitypes.ConversationCreateRequest{Title: ok + "é", Messages: []apitypes.ConversationMessage{}})
			return err
		})
		if got := errDetail(t, err, "limit"); got != MaxTitleRunes {
			t.Errorf("limit = %v, want %d", got, MaxTitleRunes)
		}
	})

	t.Run("model of 512 bytes is accepted and 513 is refused", func(t *testing.T) {
		model := strings.Repeat("m", maxModelBytes)
		if _, err := f.store.Replace(ctx, sum.ID, apitypes.ConversationSaveRequest{Revision: 1, Title: "t", Model: model, Messages: []apitypes.ConversationMessage{}}); err != nil {
			t.Fatalf("model of %d bytes: %v", maxModelBytes, err)
		}
		refused(t, apitypes.CodeInvalidRequest, func() error {
			_, err := f.store.Replace(ctx, sum.ID, apitypes.ConversationSaveRequest{Revision: 2, Title: "t", Model: model + "m", Messages: []apitypes.ConversationMessage{}})
			return err
		})
	})

	t.Run("size at the limit is accepted and one byte over is refused", func(t *testing.T) {
		msgs := func(n int) []apitypes.ConversationMessage {
			return []apitypes.ConversationMessage{{Role: apitypes.ConversationRoleUser, Content: strings.Repeat("a", n)}}
		}
		base := compactSize(t, "t", "m", msgs(0))
		fit := MaxConversationBytes - base
		if _, err := f.store.Create(ctx, apitypes.ConversationCreateRequest{Title: "t", Model: "m", Messages: msgs(fit)}); err != nil {
			t.Fatalf("size at the limit: %v", err)
		}
		err := refused(t, apitypes.CodeChatTooLarge, func() error {
			_, err := f.store.Create(ctx, apitypes.ConversationCreateRequest{Title: "t", Model: "m", Messages: msgs(fit + 1)})
			return err
		})
		if got := errDetail(t, err, "limit_bytes"); got != MaxConversationBytes {
			t.Errorf("limit_bytes = %v, want %d", got, MaxConversationBytes)
		}
	})

	t.Run("messages at the count are accepted and one more is refused", func(t *testing.T) {
		many := func(n int) []apitypes.ConversationMessage {
			out := make([]apitypes.ConversationMessage, n)
			for i := range out {
				out[i] = apitypes.ConversationMessage{Role: apitypes.ConversationRoleUser, Content: "x"}
			}
			return out
		}
		if _, err := f.store.Create(ctx, apitypes.ConversationCreateRequest{Title: "t", Messages: many(MaxMessages)}); err != nil {
			t.Fatalf("%d messages: %v", MaxMessages, err)
		}
		err := refused(t, apitypes.CodeChatTooLarge, func() error {
			_, err := f.store.Create(ctx, apitypes.ConversationCreateRequest{Title: "t", Messages: many(MaxMessages + 1)})
			return err
		})
		if got := errDetail(t, err, "limit_messages"); got != MaxMessages {
			t.Errorf("limit_messages = %v, want %d", got, MaxMessages)
		}
	})

	// The accepted model save made revision 2. Each refusal above left the
	// conversation at that revision.
	if got, err := f.store.Get(ctx, sum.ID); err != nil || got.Revision != 2 {
		t.Errorf("base conversation after the refusals = revision %d, %v; want 2", got.Revision, err)
	}
}

func TestTheStoreRefusesAtTheCountAndStillTakesASave(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	first := f.create("first")
	for i := 1; i < MaxConversations; i++ {
		f.create(fmt.Sprintf("conversation %d", i))
	}
	stored, err := f.store.Stored(ctx)
	if err != nil || stored != MaxConversations {
		t.Fatalf("Stored = %d, %v; want %d", stored, err, MaxConversations)
	}
	events := f.evs.count()
	_, err = f.store.Create(ctx, apitypes.ConversationCreateRequest{Title: "one more", Messages: []apitypes.ConversationMessage{}})
	expectCode(t, err, apitypes.CodeChatStoreFull)
	if got := errDetail(t, err, "limit"); got != MaxConversations {
		t.Errorf("limit = %v, want %d", got, MaxConversations)
	}
	stored, _ = f.store.Stored(ctx)
	if stored != MaxConversations {
		t.Errorf("a refused create changed the count to %d", stored)
	}
	if f.evs.count() != events {
		t.Error("a refused create sent an event")
	}
	if _, err := f.store.Replace(ctx, first.ID, apitypes.ConversationSaveRequest{Revision: 1, Title: "still", Messages: []apitypes.ConversationMessage{}}); err != nil {
		t.Errorf("a full store refused a save: %v", err)
	}
}

func TestTheListIsNewestChangeFirst(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	a := f.create("a")
	f.clock.add(time.Minute)
	b := f.create("b")
	f.clock.add(time.Minute)
	c := f.create("c")
	f.clock.add(time.Minute)
	if _, err := f.store.Replace(ctx, a.ID, apitypes.ConversationSaveRequest{Revision: 1, Title: "a2", Messages: []apitypes.ConversationMessage{}}); err != nil {
		t.Fatal(err)
	}
	list, err := f.store.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, s := range list.Chats {
		ids = append(ids, s.ID)
	}
	if want := []string{a.ID, c.ID, b.ID}; fmt.Sprint(ids) != fmt.Sprint(want) {
		t.Errorf("order = %v, want %v", ids, want)
	}
	if !list.KeepHistory {
		t.Error("KeepHistory is false with the setting on")
	}

	// Equal times go by ID, so the order does not depend on the map.
	g := newFixture(t)
	x := g.create("x")
	y := g.create("y")
	list, _ = g.store.List(ctx)
	if list.Chats[0].ID != min(x.ID, y.ID) {
		t.Errorf("equal times: first = %s, want the smaller ID", list.Chats[0].ID)
	}
}

// outsideIDs are the values that are not an ID the daemon makes. Each one
// must reach no file.
var outsideIDs = []string{
	"../outside",
	`..\outside`,
	"c-",
	"c-001122334455667",
	"c-00112233445566778",
	"c-00112233445566AB",
	"c-0011223344556677.json",
	"c-00\x0011223344556",
	"",
}

func TestAnUnknownIDReachesNoFile(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	parent := filepath.Dir(f.dir)
	outside := filepath.Join(parent, "outside.json")
	if err := os.WriteFile(outside, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	ids := append([]string{filepath.Join(parent, "outside")}, outsideIDs...)
	for _, id := range ids {
		if _, err := f.store.Get(ctx, id); errCode(err) != apitypes.CodeChatNotFound {
			t.Errorf("Get(%q) = %v, want chat_not_found", id, err)
		}
		_, err := f.store.Replace(ctx, id, apitypes.ConversationSaveRequest{Revision: 1, Title: "t", Messages: []apitypes.ConversationMessage{}})
		if errCode(err) != apitypes.CodeChatNotFound {
			t.Errorf("Replace(%q) = %v, want chat_not_found", id, err)
		}
		if err := f.store.Delete(ctx, id); errCode(err) != apitypes.CodeChatNotFound {
			t.Errorf("Delete(%q) = %v, want chat_not_found", id, err)
		}
	}
	if got, err := os.ReadFile(outside); err != nil || string(got) != "keep me" {
		t.Errorf("outside.json = %q, %v; want it unchanged", got, err)
	}
	if _, err := os.Stat(filepath.Join(parent, "outside")); err == nil {
		t.Error("a save made a file outside the folder")
	}
}

func TestWithKeepOffWritesAreRefusedAndFilesStay(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	kept := f.create("kept")
	deleted := f.create("deleted")
	before := f.read(kept.ID + ".json")
	f.keep.set(false)

	_, err := f.store.Create(ctx, apitypes.ConversationCreateRequest{Title: "new", Messages: []apitypes.ConversationMessage{}})
	expectCode(t, err, apitypes.CodeChatHistoryOff)
	_, err = f.store.Replace(ctx, kept.ID, apitypes.ConversationSaveRequest{Revision: 1, Title: "x", Messages: []apitypes.ConversationMessage{}})
	expectCode(t, err, apitypes.CodeChatHistoryOff)
	if !bytes.Equal(before, f.read(kept.ID+".json")) {
		t.Error("a refused save changed the file")
	}

	list, err := f.store.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if list.KeepHistory || len(list.Chats) != 0 || list.Chats == nil {
		t.Errorf("list with the setting off = %+v, want no chats and KeepHistory false", list)
	}
	if stored, _ := f.store.Stored(ctx); stored != 2 {
		t.Errorf("Stored = %d, want 2", stored)
	}
	if _, err := f.store.Get(ctx, kept.ID); err != nil {
		t.Errorf("Get with the setting off: %v", err)
	}
	if err := f.store.Delete(ctx, deleted.ID); err != nil {
		t.Errorf("Delete with the setting off: %v", err)
	}
	if _, err := os.Stat(f.path(deleted.ID)); !os.IsNotExist(err) {
		t.Error("Delete did not remove the file")
	}

	f.keep.set(true)
	list, _ = f.store.List(ctx)
	if len(list.Chats) != 1 || list.Chats[0].ID != kept.ID {
		t.Errorf("list after the setting is on again = %+v", list.Chats)
	}
}

func TestAKeepThatCannotBeReadRefusesAWrite(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	sum := f.create("first")
	f.keep.mu.Lock()
	f.keep.err = errors.New("the config file is locked")
	f.keep.mu.Unlock()

	_, err := f.store.Create(ctx, apitypes.ConversationCreateRequest{Title: "x", Messages: []apitypes.ConversationMessage{}})
	if err == nil || errCode(err) != "" {
		t.Errorf("Create with an unreadable setting = %v, want an error that is not a refusal", err)
	}
	_, err = f.store.Replace(ctx, sum.ID, apitypes.ConversationSaveRequest{Revision: 1, Title: "x", Messages: []apitypes.ConversationMessage{}})
	if err == nil || errCode(err) != "" {
		t.Errorf("Replace with an unreadable setting = %v, want an error that is not a refusal", err)
	}
	if _, err := f.store.List(ctx); err == nil {
		t.Error("List with an unreadable setting gave no error")
	}
}

func TestDeleteAndDeleteAll(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	a := f.create("a")
	f.create("b")
	damaged := "c-0011223344556677"
	if err := os.WriteFile(filepath.Join(f.dir, damaged+".json"), []byte("not JSON"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.dir, "notes.txt"), []byte("stays"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := f.store.Delete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if got := f.evs.events[len(f.evs.events)-1]; got.ID != a.ID {
		t.Errorf("event of Delete = %+v, want the ID", got)
	}

	// A temporary file of an interrupted save holds text. DeleteAll removes it
	// at once, so its age must be past the zero age that DeleteAll uses.
	temp := filepath.Join(f.dir, damaged+".json.spork-123.tmp")
	if err := os.WriteFile(temp, []byte("text of a save"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(temp, time.Now().Add(-time.Minute), time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}

	if err := f.store.DeleteAll(ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.evs.events[len(f.evs.events)-1]; got.ID != "" {
		t.Errorf("event of DeleteAll = %+v, want an empty ID", got)
	}
	list, _ := f.store.List(ctx)
	if len(list.Chats) != 0 {
		t.Errorf("list after DeleteAll = %d chats", len(list.Chats))
	}
	if _, err := os.Stat(filepath.Join(f.dir, damaged+".json")); !os.IsNotExist(err) {
		t.Error("DeleteAll kept a damaged conversation file")
	}
	if _, err := os.Stat(temp); !os.IsNotExist(err) {
		t.Error("DeleteAll kept a temporary file of a conversation")
	}
	if got, err := os.ReadFile(filepath.Join(f.dir, "notes.txt")); err != nil || string(got) != "stays" {
		t.Errorf("notes.txt = %q, %v; want it kept", got, err)
	}
}

func TestADamagedFileIsPassedOver(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	if err := os.MkdirAll(f.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	header := func(id, version, created string) string {
		return fmt.Sprintf(`{"version":%s,"id":%q,"title":"t","model":"","created_at":%s,"updated_at":"2026-12-21T09:00:00Z","revision":1,"messages":[]}`,
			version, id, created)
	}
	good := "c-0000000000000006"
	files := map[string]string{
		"c-0000000000000001.json": "not JSON",
		"c-0000000000000002.json": header("c-0000000000000002", "2", `"2026-12-21T09:00:00Z"`),
		"c-0000000000000003.json": header("c-0000000000000009", "1", `"2026-12-21T09:00:00Z"`),
		"c-0000000000000005.json": header("c-0000000000000005", "1", `"heron-secret"`),
		good + ".json":            header(good, "1", `"2026-12-21T09:00:00Z"`),
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(f.dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	big := make([]byte, maxFileBytes+1)
	for i := range big {
		big[i] = ' '
	}
	if err := os.WriteFile(filepath.Join(f.dir, "c-0000000000000004.json"), big, 0o600); err != nil {
		t.Fatal(err)
	}

	list, err := f.store.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Chats) != 1 || list.Chats[0].ID != good {
		t.Errorf("list = %+v, want only %s", list.Chats, good)
	}
	for name := range files {
		if _, err := os.Stat(filepath.Join(f.dir, name)); err != nil {
			t.Errorf("%s was removed: %v", name, err)
		}
	}
	if strings.Contains(f.logs.String(), "heron-secret") {
		t.Error("the log holds the text of a damaged file")
	}
}

func TestAFileThatIsGoneIsNotFound(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	a := f.create("a")
	if err := os.Remove(f.path(a.ID)); err != nil {
		t.Fatal(err)
	}
	_, err := f.store.Get(ctx, a.ID)
	expectCode(t, err, apitypes.CodeChatNotFound)

	b := f.create("b")
	if err := os.Remove(f.path(b.ID)); err != nil {
		t.Fatal(err)
	}
	_, err = f.store.Replace(ctx, b.ID, apitypes.ConversationSaveRequest{Revision: 1, Title: "x", Messages: []apitypes.ConversationMessage{}})
	expectCode(t, err, apitypes.CodeChatNotFound)
	if _, err := os.Stat(f.path(b.ID)); !os.IsNotExist(err) {
		t.Error("a save brought back a deleted conversation")
	}
}

// TestSettingsRoundTrip checks that the settings are read back after a create
// and a save, also by a second store on the same folder.
func TestSettingsRoundTrip(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	sum, err := f.store.Create(ctx, apitypes.ConversationCreateRequest{
		Title:    "settings",
		Settings: &apitypes.ConversationSettings{Instructions: "Answer in two sentences.", Temperature: ptrFloat(0.7), MaxTokens: ptrInt(64), ThinkingOff: true},
		Messages: []apitypes.ConversationMessage{},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := apitypes.ConversationSettings{Instructions: "Answer in two sentences.", Temperature: ptrFloat(0.7), MaxTokens: ptrInt(64), ThinkingOff: true}
	check := func(store *Store, when string, wantSettings apitypes.ConversationSettings) {
		t.Helper()
		conv, err := store.Get(ctx, sum.ID)
		if err != nil {
			t.Fatalf("Get %s: %v", when, err)
		}
		if !sameSettings(conv.Settings, wantSettings) {
			t.Errorf("settings %s = %+v, want %+v", when, conv.Settings, wantSettings)
		}
	}
	check(f.store, "after the create", want)

	// The switch goes back to on, and the save and a second store both show it.
	next := apitypes.ConversationSettings{Instructions: "Two words.", Temperature: ptrFloat(0), MaxTokens: nil, ThinkingOff: false}
	if _, err := f.store.Replace(ctx, sum.ID, apitypes.ConversationSaveRequest{Revision: 1, Title: "settings", Settings: &next, Messages: []apitypes.ConversationMessage{}}); err != nil {
		t.Fatal(err)
	}
	check(f.store, "after the save", next)
	check(f.open(f.dir), "in a second store", next)
}

// TestASaveWithoutSettingsKeepsThem checks that a save with no settings keeps
// the stored ones, and that a save with empty settings clears them.
func TestASaveWithoutSettingsKeepsThem(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	stored := apitypes.ConversationSettings{Instructions: "Be brief.", Temperature: ptrFloat(1.5), MaxTokens: ptrInt(8)}
	sum, err := f.store.Create(ctx, apitypes.ConversationCreateRequest{Title: "kept", Settings: &stored, Messages: []apitypes.ConversationMessage{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Replace(ctx, sum.ID, apitypes.ConversationSaveRequest{Revision: 1, Title: "renamed", Messages: []apitypes.ConversationMessage{}}); err != nil {
		t.Fatal(err)
	}
	conv, err := f.store.Get(ctx, sum.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !sameSettings(conv.Settings, stored) {
		t.Fatalf("settings after a save without them = %+v, want %+v", conv.Settings, stored)
	}

	if _, err := f.store.Replace(ctx, sum.ID, apitypes.ConversationSaveRequest{Revision: 2, Title: "renamed", Settings: &apitypes.ConversationSettings{}, Messages: []apitypes.ConversationMessage{}}); err != nil {
		t.Fatal(err)
	}
	conv, err = f.store.Get(ctx, sum.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !sameSettings(conv.Settings, apitypes.ConversationSettings{}) {
		t.Errorf("settings after a save with empty settings = %+v, want none", conv.Settings)
	}
}

// TestAFileWithoutSettingsLoadsAndSaves writes a version 1 file with no
// settings key, and checks that it loads with empty settings and saves.
func TestAFileWithoutSettingsLoadsAndSaves(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	const id = "c-0011223344556677"
	if err := os.MkdirAll(f.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	old := `{"version":1,"id":"` + id + `","title":"old","model":"m","created_at":"2026-12-20T09:00:00Z",` +
		`"updated_at":"2026-12-20T09:00:00Z","revision":1,"messages":[{"role":"user","content":"hi","thinking":"","ended":""}]}`
	if err := os.WriteFile(f.path(id), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	store := f.open(f.dir)
	conv, err := store.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get of an old file: %v", err)
	}
	if !sameSettings(conv.Settings, apitypes.ConversationSettings{}) {
		t.Errorf("settings of an old file = %+v, want none", conv.Settings)
	}
	if _, err := store.Replace(ctx, id, apitypes.ConversationSaveRequest{Revision: 1, Title: "new", Messages: []apitypes.ConversationMessage{}}); err != nil {
		t.Fatalf("save of an old file: %v", err)
	}
	conv, err = store.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if conv.Title != "new" || conv.Revision != 2 {
		t.Errorf("after the save = %q revision %d, want new revision 2", conv.Title, conv.Revision)
	}
}

func ptrFloat(v float64) *float64 { return &v }

func ptrInt(v int) *int { return &v }

// sameSettings reports whether two settings hold the same values.
func sameSettings(a, b apitypes.ConversationSettings) bool {
	return a.Instructions == b.Instructions && samePtr(a.Temperature, b.Temperature) && samePtr(a.MaxTokens, b.MaxTokens) &&
		a.ThinkingOff == b.ThinkingOff
}

// samePtr reports whether two pointers are both nil, or both hold one value.
func samePtr[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func TestNoEventAndNoLogHoldsAText(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	markers := []string{"marker-title-7731", "marker-prompt-7732", "marker-reply-7733", "marker-think-7734", "marker-instructions-7735"}
	sum, err := f.store.Create(ctx, apitypes.ConversationCreateRequest{
		Title:    markers[0],
		Settings: &apitypes.ConversationSettings{Instructions: markers[4]},
		Messages: []apitypes.ConversationMessage{
			{Role: apitypes.ConversationRoleUser, Content: markers[1]},
			{Role: apitypes.ConversationRoleAssistant, Content: markers[2], Thinking: markers[3], Ended: apitypes.ConversationEndedDone},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Replace(ctx, sum.ID, apitypes.ConversationSaveRequest{Revision: 1, Title: markers[0], Messages: []apitypes.ConversationMessage{}}); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Delete(ctx, sum.ID); err != nil {
		t.Fatal(err)
	}
	// A refused request with the markers in it must not echo them.
	_, err = f.store.Create(ctx, apitypes.ConversationCreateRequest{Title: markers[0] + "\n", Messages: []apitypes.ConversationMessage{}})
	if err == nil || strings.Contains(err.Error(), "marker") {
		t.Errorf("refusal = %v, want a refusal that holds no marker", err)
	}
	// A refused setting holds its field, and never the instructions.
	_, err = f.store.Create(ctx, apitypes.ConversationCreateRequest{
		Title:    "refused",
		Settings: &apitypes.ConversationSettings{Instructions: markers[4], Temperature: ptrFloat(3)},
		Messages: []apitypes.ConversationMessage{},
	})
	if err == nil || strings.Contains(err.Error(), "marker") {
		t.Errorf("refusal of a setting = %v, want a refusal that holds no marker", err)
	}

	for _, ev := range f.evs.events {
		if ev.ID != "" && !validID(ev.ID) {
			t.Errorf("event ID %q is not an ID", ev.ID)
		}
	}

	// clean fails when the text holds a marker. Each check names the place
	// that it reads.
	clean := func(where, text string) {
		t.Helper()
		if strings.Contains(text, "marker") {
			t.Errorf("%s holds a marker: %q", where, text)
		}
	}

	// A write that fails. The index loads first, so the load does not fail.
	// The folder becomes a file after the ID is made: createLocked calls the
	// clock between the ID and the write, so the hook below puts the file there
	// at that point. An ID check on a path under a file would fail on Linux
	// before the write, so the file must not exist while the ID is made.
	blocked := filepath.Join(t.TempDir(), "chats")
	bad := f.open(blocked)
	if _, err := bad.List(ctx); err != nil {
		t.Fatal(err)
	}
	bad.now = func() time.Time {
		if err := os.WriteFile(blocked, []byte("a file"), 0o600); err != nil {
			t.Fatal(err)
		}
		return t0
	}
	_, err = bad.Create(ctx, apitypes.ConversationCreateRequest{Title: markers[0], Messages: []apitypes.ConversationMessage{{Role: apitypes.ConversationRoleUser, Content: markers[1]}}})
	if err == nil {
		t.Fatal("a create into a file gave no error")
	}
	if errCode(err) != "" {
		t.Errorf("a failed write is a refusal with code %q", errCode(err))
	}
	if !strings.Contains(err.Error(), "make the conversations folder") {
		t.Errorf("the create failed at %q, want the failure of the write", err)
	}
	clean("the error of a failed write", err.Error())

	// A damaged file whose header has a marker in a time field. A raw time
	// error would quote the marker.
	d, err := f.store.Create(ctx, apitypes.ConversationCreateRequest{Title: "damaged", Messages: []apitypes.ConversationMessage{}})
	if err != nil {
		t.Fatal(err)
	}
	damaged := fmt.Sprintf(`{"version":1,"id":%q,"title":%q,"model":"","created_at":%q,"updated_at":"2026-12-21T09:00:00Z","revision":1,"settings":{"instructions":%q},"messages":[{"role":"user","content":%q}]}`,
		d.ID, markers[0], markers[1], markers[4], markers[2])
	if err := os.WriteFile(f.path(d.ID), []byte(damaged), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = f.store.Get(ctx, d.ID)
	if err == nil || errCode(err) != "" {
		t.Fatalf("Get of a damaged file = %v, want an error that is not a refusal", err)
	}
	clean("the error of a damaged file", err.Error())

	// The log of a damaged file is written. The line proves that the log has
	// something to check.
	if _, err := f.open(f.dir).List(ctx); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.logs.String(), "is not listed and stays on the disk") {
		t.Fatalf("the log lacks the line of the damaged file:\n%s", f.logs.String())
	}
	clean("the log", f.logs.String())
}

func TestConcurrentSavesKeepOneWinner(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	sum := f.create("first")
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins, stale := 0, 0
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := f.store.Replace(ctx, sum.ID, apitypes.ConversationSaveRequest{Revision: 1, Title: "racer", Messages: []apitypes.ConversationMessage{}})
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				wins++
			case errCode(err) == apitypes.CodeChatRevisionStale:
				stale++
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Wait()
	if wins != 1 || stale != 19 {
		t.Errorf("wins = %d, stale = %d; want 1 and 19", wins, stale)
	}
}

// heldFile is the opener of a store that cannot read one file while held is
// true. It counts the opens of that file.
type heldFile struct {
	path    string
	held    bool
	failure func() (io.ReadCloser, error)
	opens   int
}

func (h *heldFile) open(path string) (io.ReadCloser, error) {
	if path == h.path {
		h.opens++
		if h.held {
			return h.failure()
		}
	}
	return openDisk(path)
}

// heldFailures are the two ways that a file can be held: the open fails, or
// the read fails.
var heldFailures = []struct {
	name    string
	failure func() (io.ReadCloser, error)
}{
	{"cannot be opened", func() (io.ReadCloser, error) { return nil, errors.New("held") }},
	{"cannot be read", func() (io.ReadCloser, error) { return io.NopCloser(iotest.ErrReader(errors.New("held"))), nil }},
}

// holdFile returns a second store on the folder of f. Its opens of path fail
// while the file is held, and the file is held at the start.
func holdFile(f *fixture, path string, failure func() (io.ReadCloser, error)) (*Store, *heldFile) {
	h := &heldFile{path: path, held: true, failure: failure}
	second := f.open(f.dir)
	second.open = h.open
	return second, h
}

func TestDeleteAllDropsEntriesWhoseFilesAreGone(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name   string
		remove func(f *fixture, a, b apitypes.ConversationSummary) error
	}{
		{"one of two files", func(f *fixture, a, _ apitypes.ConversationSummary) error {
			return os.Remove(f.path(a.ID))
		}},
		{"both files", func(f *fixture, a, b apitypes.ConversationSummary) error {
			if err := os.Remove(f.path(a.ID)); err != nil {
				return err
			}
			return os.Remove(f.path(b.ID))
		}},
		{"the folder", func(f *fixture, _, _ apitypes.ConversationSummary) error {
			return os.RemoveAll(f.dir)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			a := f.create("a")
			b := f.create("b")
			if err := tc.remove(f, a, b); err != nil {
				t.Fatal(err)
			}
			events := f.evs.count()

			if err := f.store.DeleteAll(ctx); err != nil {
				t.Fatalf("DeleteAll: %v", err)
			}
			if f.evs.count() != events+1 {
				t.Fatalf("events after DeleteAll = %d, want %d", f.evs.count(), events+1)
			}
			if got := f.evs.events[len(f.evs.events)-1]; got.ID != "" {
				t.Errorf("event of DeleteAll = %+v, want an empty ID", got)
			}
			list, err := f.store.List(ctx)
			if err != nil || len(list.Chats) != 0 {
				t.Errorf("List after DeleteAll = %d chats, %v; want none", len(list.Chats), err)
			}
			if got, err := f.store.Stored(ctx); err != nil || got != 0 {
				t.Errorf("Stored after DeleteAll = %d, %v; want 0", got, err)
			}

			if err := f.store.DeleteAll(ctx); err != nil {
				t.Errorf("second DeleteAll: %v", err)
			}
			if f.evs.count() != events+1 {
				t.Errorf("a second DeleteAll sent an event")
			}
		})
	}
}

func TestAHeldFileIsListedOnceItCanBeRead(t *testing.T) {
	ctx := context.Background()
	for _, tc := range heldFailures {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			a := f.create("a")
			b := f.create("b")
			events := f.evs.count()
			second, h := holdFile(f, f.path(a.ID), tc.failure)

			list, err := second.List(ctx)
			if err != nil || len(list.Chats) != 1 || list.Chats[0].ID != b.ID {
				t.Fatalf("first List = %+v, %v; want only %s", list.Chats, err, b.ID)
			}
			if got, err := second.Stored(ctx); err != nil || got != 1 {
				t.Errorf("Stored with a held file = %d, %v; want 1", got, err)
			}
			list, err = second.List(ctx)
			if err != nil || len(list.Chats) != 1 || list.Chats[0].ID != b.ID {
				t.Errorf("second List = %+v, %v; want only %s", list.Chats, err, b.ID)
			}
			if n := strings.Count(f.logs.String(), "is not listed until it can be read"); n != 1 {
				t.Errorf("warnings about the held file = %d, want 1", n)
			}

			h.held = false
			list, err = second.List(ctx)
			if err != nil || len(list.Chats) != 2 {
				t.Fatalf("List after the file can be read = %d chats, %v; want 2", len(list.Chats), err)
			}
			if got, err := second.Stored(ctx); err != nil || got != 2 {
				t.Errorf("Stored after the file can be read = %d, %v; want 2", got, err)
			}
			got, err := second.Get(ctx, a.ID)
			if err != nil {
				t.Fatal(err)
			}
			sameConversation(t, got, apitypes.Conversation{
				ID: a.ID, Title: "a", Model: "model-a", CreatedAt: t0, UpdatedAt: t0, Revision: 1,
				Messages: sampleMessages(),
			})

			// A file that was read is not tried again.
			opens := h.opens
			if _, err := second.List(ctx); err != nil {
				t.Fatal(err)
			}
			if h.opens != opens {
				t.Errorf("a listed file was opened again: %d opens, want %d", h.opens, opens)
			}
			if f.evs.count() != events {
				t.Errorf("reads sent %d events, want none", f.evs.count()-events)
			}
		})
	}
}

func TestAHeldFileThatTurnsOutBadIsPassedOver(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	a := f.create("a")
	second, h := holdFile(f, f.path(a.ID), heldFailures[0].failure)
	if list, err := second.List(ctx); err != nil || len(list.Chats) != 0 {
		t.Fatalf("List with the file held = %d chats, %v; want none", len(list.Chats), err)
	}

	good := f.read(a.ID + ".json")
	if err := os.WriteFile(f.path(a.ID), []byte("not JSON"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.held = false
	if list, err := second.List(ctx); err != nil || len(list.Chats) != 0 {
		t.Fatalf("List of a file with bad content = %d chats, %v; want none", len(list.Chats), err)
	}
	if !strings.Contains(f.logs.String(), "is not listed and stays on the disk") {
		t.Errorf("the log lacks the line of the file with bad content:\n%s", f.logs.String())
	}

	// The file is passed over for good: even with good bytes, it is not tried.
	opens := h.opens
	if err := os.WriteFile(f.path(a.ID), good, 0o600); err != nil {
		t.Fatal(err)
	}
	if list, err := second.List(ctx); err != nil || len(list.Chats) != 0 {
		t.Errorf("List after the good bytes are back = %d chats, %v; want none", len(list.Chats), err)
	}
	if h.opens != opens {
		t.Errorf("a file with bad content was opened again: %d opens, want %d", h.opens, opens)
	}
}

func TestAHeldFileThatIsGoneIsForgotten(t *testing.T) {
	ctx := context.Background()

	t.Run("removed outside", func(t *testing.T) {
		f := newFixture(t)
		a := f.create("a")
		second, h := holdFile(f, f.path(a.ID), heldFailures[0].failure)
		if _, err := second.List(ctx); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(f.path(a.ID)); err != nil {
			t.Fatal(err)
		}
		h.held = false

		list, err := second.List(ctx)
		if err != nil || len(list.Chats) != 0 {
			t.Errorf("List after the file is gone = %d chats, %v; want none", len(list.Chats), err)
		}
		if len(second.unread) != 0 {
			t.Errorf("unread after the file is gone = %d, want 0", len(second.unread))
		}
		if strings.Contains(f.logs.String(), "stays on the disk") {
			t.Error("a file that is gone was logged as a damaged file")
		}
	})

	t.Run("removed by delete all", func(t *testing.T) {
		f := newFixture(t)
		a := f.create("a")
		second, h := holdFile(f, f.path(a.ID), heldFailures[0].failure)
		if _, err := second.List(ctx); err != nil {
			t.Fatal(err)
		}
		events := f.evs.count()
		if err := second.DeleteAll(ctx); err != nil {
			t.Fatal(err)
		}
		if f.evs.count() != events+1 || f.evs.events[len(f.evs.events)-1].ID != "" {
			t.Errorf("DeleteAll with a held file sent no event with an empty ID")
		}
		h.held = false

		list, err := second.List(ctx)
		if err != nil || len(list.Chats) != 0 {
			t.Errorf("List after DeleteAll = %d chats, %v; want none", len(list.Chats), err)
		}
		if len(second.unread) != 0 {
			t.Errorf("unread after DeleteAll = %d, want 0", len(second.unread))
		}
		if strings.Contains(f.logs.String(), "stays on the disk") {
			t.Error("a file that was deleted was logged as a damaged file")
		}
	})
}

func TestAHeldFileCountsAtTheLimit(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	a := f.create("a")
	second, _ := holdFile(f, f.path(a.ID), heldFailures[0].failure)
	if _, err := second.List(ctx); err != nil {
		t.Fatal(err)
	}

	// The index holds MaxConversations-1 conversations and the held file is
	// one more. The store is full.
	key := func(i int) string { return fmt.Sprintf("c-%016x", 1000+i) }
	for i := range MaxConversations - 1 {
		second.entries[key(i)] = entry{}
	}
	_, err := second.Create(ctx, apitypes.ConversationCreateRequest{Title: "one more", Messages: []apitypes.ConversationMessage{}})
	expectCode(t, err, apitypes.CodeChatStoreFull)

	// One entry less makes room for the create.
	delete(second.entries, key(0))
	if _, err := second.Create(ctx, apitypes.ConversationCreateRequest{Title: "fits", Messages: []apitypes.ConversationMessage{}}); err != nil {
		t.Fatalf("Create with room for one more: %v", err)
	}
}
