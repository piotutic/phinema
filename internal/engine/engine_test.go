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
	s, err := eng.Open(ctx, seed.Meta.InfoHash, 0, 1<<20)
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

// TestRangesAndCachedReads downloads one stretch of a file and checks that
// the engine reports exactly that stretch, that OpenCached serves it, and
// that OpenCached refuses the rest without downloading it.
func TestRangesAndCachedReads(t *testing.T) {
	const piece = testutil.PieceLength
	data := testutil.RandomBytes(12, 20*piece+1000)
	seed := testutil.Seed(t, "synthetic.mkv", map[string][]byte{"synthetic.mkv": data})
	eng, err := engine.New(engine.Config{DataDir: t.TempDir(), Offline: true})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	if _, err := eng.AddTorrentFile(seed.TorrentFile); err != nil {
		t.Fatal(err)
	}
	h := seed.Meta.InfoHash
	if size, ranges, err := eng.FileRanges(h, 0); err != nil || size != int64(len(data)) || len(ranges) != 0 {
		t.Fatalf("before download: %d %v %v", size, ranges, err)
	}
	if _, err := eng.OpenCached(h, 1); err != engine.ErrNotFound {
		t.Fatalf("OpenCached of a missing file: %v", err)
	}
	seed.Connect(eng)

	// Read pieces 5 to 7 with a reader that fetches nothing ahead.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s, err := eng.Open(ctx, h, 0, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	s.Seek(5*piece, io.SeekStart)
	if _, err := io.ReadFull(s, make([]byte, 3*piece)); err != nil {
		t.Fatal(err)
	}
	s.Close()

	// The last piece read may still be being verified.
	var ranges []engine.Range
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		_, ranges, _ = eng.FileRanges(h, 0)
		var inside bool
		for _, r := range ranges {
			if r.Start%piece != 0 || r.Start >= r.End {
				t.Fatalf("range %v is not piece aligned", r)
			}
			inside = inside || r.Start <= 5*piece && 8*piece <= r.End
		}
		if inside {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("ranges %v do not cover pieces 5 to 7", ranges)
		}
	}
	if last := ranges[len(ranges)-1]; last.End == int64(len(data)) {
		t.Fatalf("the end of the file was downloaded too: %v", ranges)
	}

	c, err := eng.OpenCached(h, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if !eng.Streaming(h) {
		t.Error("a cached reader does not count as an open stream")
	}
	got := make([]byte, piece+500)
	c.Seek(5*piece+100, io.SeekStart)
	if _, err := io.ReadFull(c, got); err != nil || !bytes.Equal(got, data[5*piece+100:6*piece+600]) {
		t.Fatalf("cached read: %v", err)
	}
	c.Seek(-10, io.SeekEnd)
	if _, err := c.Read(got); err != engine.ErrNotCached {
		t.Fatalf("read of data not downloaded: %v, want ErrNotCached", err)
	}
	time.Sleep(300 * time.Millisecond)
	if _, after, _ := eng.FileRanges(h, 0); after[len(after)-1].End == int64(len(data)) {
		t.Fatal("a cached read made the engine download the end of the file")
	}
}

// TestTransferRates checks that a throttled download shows up as a rate.
func TestTransferRates(t *testing.T) {
	data := testutil.RandomBytes(13, 3<<20)
	seed := testutil.Seed(t, "synthetic.mp4", map[string][]byte{"synthetic.mp4": data})
	eng, err := engine.New(engine.Config{DataDir: t.TempDir(), Offline: true, DownloadRate: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	meta, err := eng.AddTorrentFile(seed.TorrentFile)
	if err != nil {
		t.Fatal(err)
	}
	seed.Connect(eng)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s, err := eng.Open(ctx, meta.InfoHash, 0, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	go io.Copy(io.Discard, s)

	var down, up bool
	for deadline := time.Now().Add(10 * time.Second); !down || !up; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("rates not seen: download %v, upload %v", down, up)
		}
		st, err := eng.TorrentStats(meta.InfoHash)
		if err != nil {
			t.Fatal(err)
		}
		if st.Name != "synthetic.mp4" || st.Size != int64(len(data)) {
			t.Fatalf("stats = %+v", st)
		}
		if st.DownloadRate > 3<<20 {
			t.Errorf("rate %d B/s is far above the 1 MiB/s limit", st.DownloadRate)
		}
		down = down || st.DownloadRate > 0
		up = up || seed.Engine.Stats()[meta.InfoHash].UploadRate > 0
	}
}

// TestSeederWiring checks what testutil and cmd/devseed rely on: a flat
// engine has its files checked as the torrent is added, it listens on a
// port, and Connect works only for a torrent the engine has loaded.
func TestSeederWiring(t *testing.T) {
	data := testutil.RandomBytes(13, 600_000)
	seed := testutil.Seed(t, "synthetic.mp4", map[string][]byte{"synthetic.mp4": data})
	if st := seed.Engine.Stats()[seed.Meta.InfoHash]; st.Completed != int64(len(data)) {
		t.Errorf("flat seeder has %d of %d bytes", st.Completed, len(data))
	}
	if seed.Engine.Port() <= 0 {
		t.Errorf("port = %d", seed.Engine.Port())
	}

	eng, err := engine.New(engine.Config{DataDir: t.TempDir(), Offline: true})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	if eng.Connect(seed.Meta.InfoHash, seed.Engine) {
		t.Error("Connect reported true for a torrent not loaded")
	}
	if _, err := eng.AddTorrentFile(seed.TorrentFile); err != nil {
		t.Fatal(err)
	}
	if !eng.Connect(seed.Meta.InfoHash, seed.Engine) {
		t.Error("Connect reported false for a loaded torrent")
	}
}
