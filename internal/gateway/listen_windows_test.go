package gateway

import (
	"context"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/winsys"
)

// TestPortTableFindsThisProcess holds a port with this process and reads it
// back from the system tables. It runs as the plain user, so it also shows
// that the lookup needs no administrator rights. It asserts on this process
// only.
func TestPortTableFindsThisProcess(t *testing.T) {
	lc := net.ListenConfig{Control: winsys.ControlExclusive}
	ln, err := lc.Listen(context.Background(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port

	got, err := PortTable{}.Holders(context.Background(), netip.MustParseAddr("127.0.0.1"), port)
	if err != nil {
		t.Fatalf("Holders: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("holders = %+v, want exactly this process", got)
	}
	h := got[0]
	if h.PID != uint32(os.Getpid()) || !h.Self {
		t.Errorf("holder PID %d, Self %v; want this process", h.PID, h.Self)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(h.Image, filepath.Base(exe)) {
		t.Errorf("Image = %q, want the file name of this program", h.Image)
	}
	if strings.ContainsAny(h.Image, `\/:`) {
		t.Errorf("Image %q holds a folder", h.Image)
	}
}
