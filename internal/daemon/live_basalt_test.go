package daemon

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine/basalt"
	"github.com/bambash/spork/internal/models/basaltpack"
)

// The opt-in test starts a real copy of Basalt with a real pack. CI never sets
// these variables. Only the supervisor sets them, on an RTX Spark.
const (
	liveBasaltDirEnv  = "SPORK_TEST_BASALT_DIR"
	liveBasaltPackEnv = "SPORK_TEST_BASALT_PACK"
)

// TestLiveBasaltServesAChat starts the Basalt copy in the folder of
// liveBasaltDirEnv with the pack of liveBasaltPackEnv, then sends one chat
// through the gateway and stops the instance. It is skipped unless both
// variables are set.
func TestLiveBasaltServesAChat(t *testing.T) {
	dir, pack := os.Getenv(liveBasaltDirEnv), os.Getenv(liveBasaltPackEnv)
	if dir == "" || pack == "" {
		t.Skipf("%s and %s are not both set", liveBasaltDirEnv, liveBasaltPackEnv)
	}
	if !filepath.IsAbs(dir) || !filepath.IsAbs(pack) {
		t.Fatalf("%s and %s must be full paths", liveBasaltDirEnv, liveBasaltPackEnv)
	}
	info, err := basaltpack.Read(context.Background(), pack)
	if err != nil {
		t.Fatalf("read the pack: %v", err)
	}
	want := packEntry(pack, info)

	opts := testOptions(t)
	opts.Config.Models.ExtraDirs = []string{filepath.Dir(pack)}
	opts.Config.Engines.Dirs = []string{dir}
	liveChat(t, opts, want.Ref.ID, basalt.ReadyTimeout+time.Minute)
}
