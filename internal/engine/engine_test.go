package engine_test

import (
	"bytes"
	"context"
	"io"
	"testing"
	"time"

	"github.com/piotutic/phinema/internal/engine"
	"github.com/piotutic/phinema/internal/testutil"
)

// fetch downloads the whole file from seed into a fresh engine and reports
// how long it took. limit is applied to the downloader after it has started.
func fetch(t *testing.T, seed *testutil.Seeded, data []byte, downloadLimit int) time.Duration {
	t.Helper()
	eng, err := engine.New(engine.Config{DataDir: t.TempDir(), Offline: true})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	eng.SetDownloadRate(downloadLimit)

	if _, err := eng.AddTorrentFile(seed.TorrentFile); err != nil {
		t.Fatal(err)
	}
	seed.Connect(eng)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	start := time.Now()
	s, err := eng.Open(ctx, seed.Meta.InfoHash, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := io.ReadAll(s)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Fatal("downloaded bytes differ from the source")
	}
	d := time.Since(start)
	t.Logf("download limit %d B/s: %v", downloadLimit, d)
	return d
}

// TestRateLimits checks that both limits throttle and can be changed while
// the client runs. Each limiter lets a 1 MiB burst through at once, so the
// file is 1.5 MiB and the rate 512 KiB/s: about one second when limited.
func TestRateLimits(t *testing.T) {
	const rate = 512 << 10
	const slow = 700 * time.Millisecond
	data := testutil.RandomBytes(11, 3<<19)
	seed := testutil.Seed(t, "synthetic.mp4", map[string][]byte{"synthetic.mp4": data})

	if d := fetch(t, seed, data, 0); d >= slow {
		t.Fatalf("unlimited download took %v; too slow to tell limits apart", d)
	}
	if d := fetch(t, seed, data, rate); d < slow {
		t.Errorf("download limited to %d B/s took only %v", rate, d)
	}

	seed.Engine.SetUploadRate(rate)
	if d := fetch(t, seed, data, 0); d < slow {
		t.Errorf("upload limited to %d B/s took only %v", rate, d)
	}
	seed.Engine.SetUploadRate(0)
	if d := fetch(t, seed, data, 0); d >= slow {
		t.Errorf("after lifting the upload limit the download took %v", d)
	}
}
