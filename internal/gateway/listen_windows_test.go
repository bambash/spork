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

// TestPortTableFindsThisProcess holds a port with this process and reads the
// system tables. Other programs of the machine may be in the list too, so the
// test looks only at the entry of this process. Its failure messages print no
// other entry: not its name, not its process ID and not the list itself. It
// runs as the plain user, so it also shows that the lookup needs no
// administrator rights.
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
	self := uint32(os.Getpid())
	var mine *PortHolder
	for i := range got {
		if got[i].PID == self {
			mine = &got[i]
		}
	}
	if mine == nil {
		t.Fatalf("this process is not in the list of %d holders", len(got))
	}
	if !mine.Self {
		t.Error("the entry of this process is not marked as this process")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(mine.Image, filepath.Base(exe)) {
		t.Error("the image name of this process is not the file name of this program")
	}
	if strings.ContainsAny(mine.Image, `\/:`) {
		t.Error("the image name of this process holds a folder")
	}
}
