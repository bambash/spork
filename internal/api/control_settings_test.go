package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
)

// controlSettingsOfServer reads GET /api/v1/settings/control with the bearer
// token of the caller.
func controlSettingsOfServer(t *testing.T, h *harness, changes ...func(*http.Request)) apitypes.ControlSettings {
	t.Helper()
	rec := h.serve(request(http.MethodGet, "/api/v1/settings/control", changes...))
	wantStatus(t, rec, http.StatusOK)
	var got apitypes.ControlSettings
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestControlSettingsOnLoopback(t *testing.T) {
	h := newHarness(t)
	got := controlSettingsOfServer(t, h, withBearer(h.token))
	want := apitypes.ControlSettings{
		Host:          "127.0.0.1",
		Port:          8765,
		LAN:           false,
		BoundAddr:     "127.0.0.1:7776",
		WorkbenchURLs: []string{"http://127.0.0.1:7776/"},
		PasswordSet:   false,
		CanChange:     true,
	}
	if !equalSettings(got, want) {
		t.Errorf("settings = %+v, want %+v", got, want)
	}
}

func TestControlSettingsOnEveryAddress(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	fastPasswords(h)

	got := controlSettingsOfServer(t, h, withBearer(h.token), withRemote(testLocal))
	if got.BoundAddr != "0.0.0.0:7776" {
		t.Errorf("bound_addr = %q, want 0.0.0.0:7776", got.BoundAddr)
	}
	// The machine's addresses are HTTPS addresses: the listener serves TLS there.
	wantURLs := []string{"http://127.0.0.1:7776/", "https://192.168.1.20:7776/"}
	if !equalStrings(got.WorkbenchURLs, wantURLs) {
		t.Errorf("workbench_urls = %q, want %q", got.WorkbenchURLs, wantURLs)
	}

	// A session that signed in over HTTPS has every right of a session of this
	// machine, so it may change the address.
	network := h.signInFrom(testRemote)
	if got := controlSettingsOfServer(t, h, withBearer(network), withRemote(testRemote), withTLS()); !got.CanChange {
		t.Error("can_change is false for a session made over HTTPS")
	}
	// A session that was made over plain HTTP from the network may not. The
	// request comes from this machine here, so the transport check passes it
	// and the session alone decides.
	plain := h.plainNetworkSession()
	if got := controlSettingsOfServer(t, h, withBearer(plain), withRemote(testLocal)); got.CanChange {
		t.Error("can_change is true for a session of the network made over plain HTTP")
	}

	setPassword(t, h, testPassword)
	if got := controlSettingsOfServer(t, h, withBearer(h.token), withRemote(testLocal)); !got.PasswordSet {
		t.Error("password_set is false after the password was set")
	}
}

func TestControlSettingsReportTheFallback(t *testing.T) {
	h := newHarness(t, func(o *Options) { o.ControlFallback = true })
	if got := controlSettingsOfServer(t, h, withBearer(h.token)); !got.LANFallback {
		t.Error("lan_fallback is false, want true")
	}
}

func TestControlSettingsPutSavesForTheNextStart(t *testing.T) {
	h := newHarness(t)
	put := func(body string) apitypes.ControlSettings {
		t.Helper()
		rec := h.serve(request(http.MethodPut, "/api/v1/settings/control", withBearer(h.token), withJSON(body)))
		wantStatus(t, rec, http.StatusOK)
		var got apitypes.ControlSettings
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		return got
	}

	got := put(`{"host":"0.0.0.0","port":7780}`)
	if got.Host != "0.0.0.0" || !got.LAN || got.Port != 7780 {
		t.Errorf("answer = %+v, want host 0.0.0.0, lan true, port 7780", got)
	}
	if got.BoundAddr != "127.0.0.1:7776" {
		t.Errorf("bound_addr = %q, want the address that runs now", got.BoundAddr)
	}
	saved, err := config.Load(h.layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	if saved.Control.Host != "0.0.0.0" || saved.Control.Port != 7780 || !saved.Control.LAN {
		t.Errorf("config file holds %+v, want 0.0.0.0, 7780, lan", saved.Control)
	}

	if again := put(`{"host":"127.0.0.1","port":7776}`); again.LAN {
		t.Error("lan is true after the save of a loopback host")
	}
}

func TestControlSettingsPutRefusesWhatTheRulesRefuse(t *testing.T) {
	tests := []struct {
		name  string
		body  string
		code  string
		field string
	}{
		{"a host of the network", `{"host":"192.168.1.20","port":7780}`, config.CodeInvalidHost, apitypes.ControlFieldHost},
		{"a name", `{"host":"localhost","port":7780}`, config.CodeInvalidHost, apitypes.ControlFieldHost},
		{"port 0", `{"host":"127.0.0.1","port":0}`, config.CodePortOutOfRange, apitypes.ControlFieldPort},
		{"port 80", `{"host":"127.0.0.1","port":80}`, config.CodePortHTTPDefault, apitypes.ControlFieldPort},
		{"the gateway port", `{"host":"127.0.0.1","port":7775}`, config.CodePortsEqual, apitypes.ControlFieldPort},
		{"a port of the engines", `{"host":"127.0.0.1","port":7790}`, config.CodePortRangeInvalid, apitypes.ControlFieldPort},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			rec := h.serve(request(http.MethodPut, "/api/v1/settings/control", withBearer(h.token), withJSON(tt.body)))
			info := wantError(t, rec, http.StatusBadRequest, tt.code)
			if info.Detail["field"] != tt.field {
				t.Errorf("field = %v, want %q", info.Detail["field"], tt.field)
			}
			cfg, err := config.Load(h.layout.ConfigFile())
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Control != config.Default().Control {
				t.Errorf("the config file changed: %+v", cfg.Control)
			}
		})
	}
}

// TestControlSettingsPutKeepsAChangeOfAnotherKey: a save of the workbench
// address keeps updates.check as the file holds it when the save runs.
func TestControlSettingsPutKeepsAChangeOfAnotherKey(t *testing.T) {
	h := newHarness(t)
	if err := os.WriteFile(h.layout.ConfigFile(), []byte("[updates]\ncheck = false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := h.serve(request(http.MethodPut, "/api/v1/settings/control", withBearer(h.token), withJSON(`{"host":"127.0.0.1","port":7780}`)))
	wantStatus(t, rec, http.StatusOK)
	saved, err := config.Load(h.layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	if saved.Control.Port != 7780 {
		t.Errorf("control.port = %d, want 7780", saved.Control.Port)
	}
	if saved.Updates.Check {
		t.Error("updates.check is true: the save lost the value of the file")
	}
}

// TestControlSettingsPutOfAFileItCannotParse: a file that cannot be read is
// answered with its code and is not written.
func TestControlSettingsPutOfAFileItCannotParse(t *testing.T) {
	h := newHarness(t)
	const text = "[control\nport = \n"
	if err := os.WriteFile(h.layout.ConfigFile(), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := h.serve(request(http.MethodPut, "/api/v1/settings/control", withBearer(h.token), withJSON(`{"host":"127.0.0.1","port":7780}`)))
	wantError(t, rec, http.StatusInternalServerError, config.CodeInvalidFile)
	got, err := os.ReadFile(h.layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != text {
		t.Errorf("the file changed:\n%s", got)
	}
}

// TestSettingsWritersKeepEachOthersChanges runs the two settings routes and
// a config.Update of a third key at the same time, for many rounds. Each
// writer reads the file under the lock, so no writer loses another's change.
func TestSettingsWritersKeepEachOthersChanges(t *testing.T) {
	h := newHarness(t)
	h.srv.services.UpdateCheck = stubUpdateCheck{}
	const rounds = 20
	ports := []int{7780, 7779}
	retention := []int{120, 90}
	errs := make(chan string, 3*rounds)
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for i := range rounds {
			body := `{"host":"127.0.0.1","port":` + strconv.Itoa(ports[i%2]) + `}`
			rec := h.serve(request(http.MethodPut, "/api/v1/settings/control", withBearer(h.token), withJSON(body)))
			if rec.Code != http.StatusOK {
				errs <- "control PUT: " + rec.Body.String()
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := range rounds {
			body := `{"check":` + strconv.FormatBool(i%2 == 0) + `}`
			rec := h.serve(request(http.MethodPut, "/api/v1/settings/updates", withBearer(h.token), withJSON(body)))
			if rec.Code != http.StatusOK {
				errs <- "updates PUT: " + rec.Body.String()
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := range rounds {
			days := retention[i%2]
			_, err := config.Update(context.Background(), h.layout.ConfigFile(), func(c *config.Config) error {
				if c.History.RetentionDays == days {
					return config.ErrNoChange
				}
				c.History.RetentionDays = days
				return nil
			})
			if err != nil {
				errs <- "config.Update: " + err.Error()
			}
		}
	}()
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Error(msg)
	}
	saved, err := config.Load(h.layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	if saved.History.RetentionDays != retention[(rounds-1)%2] {
		t.Errorf("history.retention_days = %d, want %d: the last change of the file was lost", saved.History.RetentionDays, retention[(rounds-1)%2])
	}
	if saved.Updates.Check {
		t.Error("updates.check is true, want false: the last PUT turned it off")
	}
	if saved.Control.Port != ports[(rounds-1)%2] {
		t.Errorf("control.port = %d, want %d: the last PUT", saved.Control.Port, ports[(rounds-1)%2])
	}
}

// putControl sends PUT /api/v1/settings/control with the admin token.
func putControl(h *harness, body string) *httptest.ResponseRecorder {
	return h.serve(request(http.MethodPut, "/api/v1/settings/control", withBearer(h.token), withJSON(body)))
}

// decodeControlSettings reads the answer of the settings route.
func decodeControlSettings(t *testing.T, rec *httptest.ResponseRecorder) apitypes.ControlSettings {
	t.Helper()
	var got apitypes.ControlSettings
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

// savedAddresses reads network.addresses from the config file.
func savedAddresses(t *testing.T, h *harness) []string {
	t.Helper()
	cfg, err := config.Load(h.layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	return cfg.Network.Addresses
}

// TestControlSettingsAddressesKeepAbsentAndEmpty: a PUT with a list saves it.
// A PUT without the field keeps the saved list. A PUT with [] empties it, and
// the answer holds [] and never null.
func TestControlSettingsAddressesKeepAbsentAndEmpty(t *testing.T) {
	h := newHarness(t)
	want := []string{"192.168.1.20", "10.0.0.5"}

	rec := putControl(h, `{"host":"127.0.0.1","port":7780,"addresses":["192.168.1.20","10.0.0.5"]}`)
	wantStatus(t, rec, http.StatusOK)
	if got := decodeControlSettings(t, rec).Addresses; !equalStrings(got, want) {
		t.Errorf("answer addresses = %q, want %q", got, want)
	}
	if got := savedAddresses(t, h); !equalStrings(got, want) {
		t.Errorf("config file addresses = %q, want %q", got, want)
	}

	rec = putControl(h, `{"host":"127.0.0.1","port":7780}`)
	wantStatus(t, rec, http.StatusOK)
	if got := savedAddresses(t, h); !equalStrings(got, want) {
		t.Errorf("a PUT without addresses changed the list to %q, want %q", got, want)
	}

	rec = putControl(h, `{"host":"127.0.0.1","port":7780,"addresses":[]}`)
	wantStatus(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `"addresses":[]`) {
		t.Errorf("answer of an empty list = %s, want \"addresses\":[]", rec.Body.String())
	}
	if got := savedAddresses(t, h); len(got) != 0 {
		t.Errorf("config file addresses = %q after [], want none", got)
	}

	rec = h.serve(request(http.MethodGet, "/api/v1/settings/control", withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `"addresses":[]`) {
		t.Errorf("GET of an empty list = %s, want \"addresses\":[]", rec.Body.String())
	}
}

// TestControlSettingsPutRefusesABadAddress: a list that the config rules
// refuse gets 400 with the field addresses. Nothing is saved, and the port of
// the same request is not saved either.
func TestControlSettingsPutRefusesABadAddress(t *testing.T) {
	nine := `"10.0.0.1","10.0.0.2","10.0.0.3","10.0.0.4","10.0.0.5","10.0.0.6","10.0.0.7","10.0.0.8","10.0.0.9"`
	tests := []struct {
		name string
		list string
		code string
	}{
		{"a public address", `"192.0.2.10"`, config.CodeInvalidAddress},
		{"a host name", `"pc.example"`, config.CodeInvalidAddress},
		{"an address with a port", `"192.168.1.20:7775"`, config.CodeInvalidAddress},
		{"a loopback address", `"127.0.0.1"`, config.CodeInvalidAddress},
		{"a repeat", `"192.168.1.20","192.168.1.20"`, config.CodeRepeatedEntry},
		{"nine entries", nine, config.CodeTooManyEntries},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			body := `{"host":"127.0.0.1","port":7780,"addresses":[` + tt.list + `]}`
			rec := putControl(h, body)
			info := wantError(t, rec, http.StatusBadRequest, tt.code)
			if info.Detail["field"] != apitypes.ControlFieldAddresses {
				t.Errorf("field = %v, want %q", info.Detail["field"], apitypes.ControlFieldAddresses)
			}
			if !strings.Contains(info.Message, "network.addresses") {
				t.Errorf("message = %q, want it to name network.addresses", info.Message)
			}
			cfg, err := config.Load(h.layout.ConfigFile())
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Control != config.Default().Control || len(cfg.Network.Addresses) != 0 {
				t.Errorf("the config file changed: control %+v, addresses %q", cfg.Control, cfg.Network.Addresses)
			}
		})
	}
}

// TestControlSettingsAddressesNeedALocalSession: a session of the network that
// signed in over plain HTTP may not change the list, as it may not change the
// other control settings. The file keeps its list.
func TestControlSettingsAddressesNeedALocalSession(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	fastPasswords(h)
	plain := h.plainNetworkSession()

	rec := h.serve(request(http.MethodPut, "/api/v1/settings/control",
		withBearer(plain), withRemote(testLocal), withJSON(`{"host":"0.0.0.0","port":7780,"addresses":["192.168.1.20"]}`)))
	wantError(t, rec, http.StatusForbidden, apitypes.CodeLocalSessionRequired)
	if got := savedAddresses(t, h); len(got) != 0 {
		t.Errorf("config file addresses = %q after a refused session, want none", got)
	}
}

// TestControlSettingsBadListInFileDoesNotBlockOtherSaves: a bad entry that is
// already in the file does not refuse a save of the port or the host, as on the
// main line. A request with the list refuses the same entry, and the file keeps
// its values.
func TestControlSettingsBadListInFileDoesNotBlockOtherSaves(t *testing.T) {
	h := newHarness(t)
	const bad = "[network]\naddresses = [\"192.0.2.10\"]\n"
	if err := os.WriteFile(h.layout.ConfigFile(), []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}

	rec := putControl(h, `{"host":"127.0.0.1","port":7780}`)
	wantStatus(t, rec, http.StatusOK)
	saved, err := config.Load(h.layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	if saved.Control.Port != 7780 {
		t.Errorf("control.port = %d, want 7780", saved.Control.Port)
	}
	if got := savedAddresses(t, h); !equalStrings(got, []string{"192.0.2.10"}) {
		t.Errorf("config file addresses = %q, want the bad list kept", got)
	}

	rec = putControl(h, `{"host":"127.0.0.1","port":7780,"addresses":["192.0.2.10"]}`)
	info := wantError(t, rec, http.StatusBadRequest, config.CodeInvalidAddress)
	if info.Detail["field"] != apitypes.ControlFieldAddresses {
		t.Errorf("field = %v, want %q", info.Detail["field"], apitypes.ControlFieldAddresses)
	}
	after, err := config.Load(h.layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	if after.Control.Port != 7780 || !equalStrings(after.Network.Addresses, []string{"192.0.2.10"}) {
		t.Errorf("the refused save changed the file: port %d, addresses %q", after.Control.Port, after.Network.Addresses)
	}
}

// equalSettings compares two answers of the settings route field by field.
func equalSettings(a, b apitypes.ControlSettings) bool {
	return a.Host == b.Host && a.Port == b.Port && a.LAN == b.LAN && a.BoundAddr == b.BoundAddr &&
		equalStrings(a.WorkbenchURLs, b.WorkbenchURLs) && a.LANFallback == b.LANFallback &&
		a.PasswordSet == b.PasswordSet && a.CanChange == b.CanChange
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestControlSettingsShowTheCertificateAndNoKey: the settings give the public
// certificate of the authority and never a key.
func TestControlSettingsShowTheCertificateAndNoKey(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	got := controlSettingsOfServer(t, h, withBearer(h.token), withRemote(testLocal))
	if got.Certificate == nil {
		t.Fatal("certificate is null on the network")
	}
	if !strings.HasPrefix(got.Certificate.AuthorityPEM, "-----BEGIN CERTIFICATE-----") {
		t.Errorf("authority_pem does not begin with a certificate: %q", got.Certificate.AuthorityPEM)
	}
	rec := h.serve(request(http.MethodGet, "/api/v1/settings/control", withBearer(h.token), withRemote(testLocal)))
	if strings.Contains(rec.Body.String(), "PRIVATE KEY") {
		t.Error("the settings answer holds a private key")
	}
}

// TestWriteControlSettingsErrorAnswersABusyFile: both settings routes answer
// through writeControlSettingsError. A file that another writer holds gets
// 503 with its code. A problem of another code keeps its 500.
func TestWriteControlSettingsErrorAnswersABusyFile(t *testing.T) {
	busy := config.Problem{Code: config.CodeFileBusy, Message: "Spork cannot change the config file. Try again."}
	rec := httptest.NewRecorder()
	writeControlSettingsError(rec, busy, "Spork could not save the workbench address.")
	info := wantError(t, rec, http.StatusServiceUnavailable, config.CodeFileBusy)
	if info.Message != busy.Message {
		t.Errorf("message = %q, want %q", info.Message, busy.Message)
	}

	other := config.Problem{Code: config.CodeInvalidFile, Message: "the file cannot be read."}
	rec = httptest.NewRecorder()
	writeControlSettingsError(rec, other, "Spork could not save the workbench address.")
	wantError(t, rec, http.StatusInternalServerError, config.CodeInvalidFile)
}
