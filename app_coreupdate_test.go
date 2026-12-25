package main

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/oboo/moho/internal/core"
)

func testCoreVersions(t *testing.T, versions map[string]string) {
	t.Helper()
	saved := coreVersionOf
	t.Cleanup(func() { coreVersionOf = saved })
	coreVersionOf = func(path string) string {
		if v, ok := versions[path]; ok {
			return v
		}
		return versions["*"]
	}
}

func TestCoreVersionOrder(t *testing.T) {
	cases := []struct {
		a, b string
		new  bool
		eq   bool
	}{
		{"v1.19.35", "v1.19.34", true, false},
		{"v1.20.0", "v1.19.99", true, false},
		{"v1.19.34", "v1.19.34", false, true},
		{"1.19.34", "v1.19.34", false, true},
		{"v1.19.35-alpha.1", "v1.19.35", false, false},
		{"v1.19.35", "v1.19.35-alpha.1", true, false},
		{"v1.19.34+meta", "v1.19.34", false, true},
		{"v1.19.34", "v1.19.35", false, false},
		{"dev", "v1.19.34", false, false},
		{"v1.19.34", "latest", false, false},
	}
	for _, c := range cases {
		if got := coreVersionNewer(c.a, c.b); got != c.new {
			t.Errorf("coreVersionNewer(%q, %q) = %v, want %v", c.a, c.b, got, c.new)
		}
		if got := coreVersionEqual(c.a, c.b); got != c.eq {
			t.Errorf("coreVersionEqual(%q, %q) = %v, want %v", c.a, c.b, got, c.eq)
		}
	}
}

func TestSelectCoreAsset(t *testing.T) {
	rel := coreRelease{Tag: "v1.19.35", Assets: []coreReleaseAsset{
		{Name: "mihomo-windows-amd64-v1-v1.19.35.zip", URL: "w-v1"},
		{Name: "mihomo-windows-amd64-v1.19.35.zip", URL: "w"},
		{Name: "mihomo-darwin-amd64-v1-v1.19.35.gz", URL: "m-intel-v1"},
		{Name: "mihomo-darwin-amd64-v1.19.35.gz", URL: "m-intel"},
		{Name: "mihomo-darwin-arm64-v1.19.35.gz", URL: "m-arm"},
		{Name: "mihomo-linux-amd64-v1.19.35.gz", URL: "l"},
		{Name: "mihomo-linux-amd64-v1-v1.19.35.gz", URL: "l-v1"},
	}}
	cases := []struct {
		goos, goarch, want string
	}{
		{"windows", "amd64", "w-v1"},
		{"darwin", "amd64", "m-intel-v1"},
		{"darwin", "arm64", "m-arm"},
		{"linux", "amd64", "l"},
	}
	for _, c := range cases {
		a, err := selectCoreAsset(rel, c.goos, c.goarch)
		if err != nil {
			t.Fatalf("selectCoreAsset(%s, %s): %v", c.goos, c.goarch, err)
		}
		if a.URL != c.want {
			t.Errorf("selectCoreAsset(%s, %s) = %q, want %q", c.goos, c.goarch, a.URL, c.want)
		}
	}
	// Linux amd64 falls back to v1 when the default build is absent.
	onlyV1 := coreRelease{Tag: "v1.19.35", Assets: []coreReleaseAsset{{Name: "mihomo-linux-amd64-v1-v1.19.35.gz", URL: "l-v1"}}}
	if a, err := selectCoreAsset(onlyV1, "linux", "amd64"); err != nil || a.URL != "l-v1" {
		t.Errorf("linux fallback = %+v, %v", a, err)
	}
	if _, err := selectCoreAsset(rel, "freebsd", "riscv64"); err == nil {
		t.Error("selectCoreAsset succeeded for an unavailable platform")
	}
}

func TestCheckCoreUpdate(t *testing.T) {
	if builtinCustomCore {
		t.Skip("builtin Tailscale edition uses only its bundled core")
	}
	t.Setenv("MOHO_CORE", "")
	ext := ".gz"
	if runtime.GOOS == "windows" {
		ext = ".zip"
	}
	variant := ""
	if (runtime.GOOS == "windows" || runtime.GOOS == "darwin") && runtime.GOARCH == "amd64" {
		variant = "-v1"
	}
	assetName := fmt.Sprintf("mihomo-%s-%s%s-%s%s", runtime.GOOS, runtime.GOARCH, variant, "v1.19.35", ext)
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		rel := coreRelease{Tag: "v1.19.35", Assets: []coreReleaseAsset{{Name: assetName, URL: "http://download.example/" + assetName, Size: 123}}}
		_ = json.NewEncoder(w).Encode(rel)
	}))
	defer srv.Close()
	savedURL := coreReleaseURL
	t.Cleanup(func() { coreReleaseURL = savedURL })
	coreReleaseURL = srv.URL

	const bundled = "/fake/bundled"
	a := &App{dataDir: t.TempDir(), http: srv.Client(), coreBin: bundled, emitQueued: true}
	testCoreVersions(t, map[string]string{bundled: "v1.19.34"})
	if err := a.checkCoreUpdate(); err != nil {
		t.Fatal(err)
	}
	v := a.coreUpdateView()
	if v == nil || v.Current != "v1.19.34" || v.Latest != "v1.19.35" || v.Updating {
		t.Fatalf("core update view = %+v", v)
	}
	u := &a.coreUpd
	if u.asset.Name != assetName || u.asset.Size != 123 {
		t.Fatalf("asset = %+v", u.asset)
	}

	// Once the bundled core is as new as the release, the reminder goes.
	saved := coreVersionOf
	coreVersionOf = func(path string) string { return "v1.19.35" }
	t.Cleanup(func() { coreVersionOf = saved })
	if err := a.checkCoreUpdate(); err != nil {
		t.Fatal(err)
	}
	if v := a.coreUpdateView(); v != nil {
		t.Fatalf("view after same version = %+v", v)
	}
	if requests.Load() != 2 {
		t.Fatalf("requests = %d", requests.Load())
	}
}

func TestPrepareCoreDownload(t *testing.T) {
	t.Setenv("MOHO_CORE", "")
	const tag = "v1.19.35"
	payload := []byte("fake mihomo binary")
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	_, _ = io.WriteString(zw, string(payload))
	_ = zw.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(gz.Bytes())
	}))
	defer srv.Close()
	a := &App{dataDir: t.TempDir(), http: srv.Client()}
	testCoreVersions(t, map[string]string{"*": tag})
	asset := coreReleaseAsset{Name: "mihomo-" + runtime.GOOS + "-" + runtime.GOARCH + "-" + tag + ".gz", URL: srv.URL + "/core.gz"}
	var percents []int
	target, err := a.prepareCoreDownload(context.Background(), tag, asset, func(done, total int64) {
		percents = append(percents, int(done*100/total))
	})
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(a.dataDir, "kernel", tag, core.BinName)
	if target != want {
		t.Fatalf("target = %q, want %q", target, want)
	}
	got, err := os.ReadFile(target)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("installed core = %q, %v", got, err)
	}
	if len(percents) == 0 || percents[len(percents)-1] != 100 {
		t.Fatalf("progress = %v", percents)
	}
	if _, err := a.prepareCoreDownload(context.Background(), "../bad", asset, nil); err == nil {
		t.Error("accepted an unsafe version tag")
	}
}

func TestExtractCoreArchive(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	// gzip
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	_, _ = zw.Write([]byte("gz core"))
	_ = zw.Close()
	p := write("core.gz", gz.Bytes())
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "out-gz")
	if err := extractCoreArchive("mihomo-linux-amd64-v1.19.35.gz", f, dst); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	if got, _ := os.ReadFile(dst); string(got) != "gz core" {
		t.Fatalf("gzip core = %q", got)
	}
	// zip
	var zb bytes.Buffer
	zz := zip.NewWriter(&zb)
	w, _ := zz.Create("nested/mihomo.exe")
	_, _ = w.Write([]byte("zip core"))
	_ = zz.Close()
	p = write("core.zip", zb.Bytes())
	f, err = os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	dst = filepath.Join(dir, "out-zip.exe")
	if err := extractCoreArchive("mihomo-windows-amd64-v1.19.35.zip", f, dst); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	if got, _ := os.ReadFile(dst); string(got) != "zip core" {
		t.Fatalf("zip core = %q", got)
	}
	if err := extractCoreArchive("core.rar", f, filepath.Join(dir, "out-rar")); err == nil {
		t.Error("accepted an unknown archive")
	}
}

func TestInstalledCoreAt(t *testing.T) {
	if builtinCustomCore {
		t.Skip("bundled-core-only rule is tested in TestBuiltinTailscaleUsesBundledCoreOnly")
	}
	t.Setenv("MOHO_CORE", "")
	data := t.TempDir()
	bundled := filepath.Join(data, "bundled-core")
	if err := os.WriteFile(bundled, []byte("bundled"), 0o700); err != nil {
		t.Fatal(err)
	}
	const savedTag = "v1.19.35"
	down := filepath.Join(data, "kernel", savedTag, core.BinName)
	if err := os.MkdirAll(filepath.Dir(down), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(down, []byte("downloaded"), 0o700); err != nil {
		t.Fatal(err)
	}
	testCoreVersions(t, map[string]string{
		bundled: "v1.19.34",
		down:    savedTag,
	})
	if err := writeCorePointer(data, savedTag); err != nil {
		t.Fatal(err)
	}
	if got := installedCoreAt(data, bundled); got != down {
		t.Fatalf("installedCoreAt = %q, want %q", got, down)
	}
	// A downloaded core as old as the bundled one is ignored after an app update.
	coreVersionOf = func(path string) string {
		if path == bundled {
			return "v1.19.35"
		}
		return savedTag
	}
	if got := installedCoreAt(data, bundled); got != bundled {
		t.Fatalf("installedCoreAt with equal versions = %q, want bundled", got)
	}
	// Missing file falls back to bundled.
	coreVersionOf = func(path string) string { return savedTag }
	_ = os.Remove(down)
	if got := installedCoreAt(data, bundled); got != bundled {
		t.Fatalf("installedCoreAt missing file = %q, want bundled", got)
	}
}

func TestCoreUpdateLineAndState(t *testing.T) {
	a := &App{emitQueued: true}
	u := newUI(a)
	u.snap.Set(Snapshot{CoreUpdate: &CoreUpdateView{Current: "v1.19.34", Latest: "v1.19.35"}})
	l := u.coreUpdateLine()
	if l == nil || !strings.Contains(l.text, "v1.19.35") || len(l.actions) != 1 || l.actions[0].key != "core-update" {
		t.Fatalf("coreUpdateLine = %+v", l)
	}
	if l.actions[0].label != "更新内核" {
		t.Errorf("action label = %q", l.actions[0].label)
	}
	var found bool
	for _, it := range u.stateItems() {
		if it.key == "core-update" && it.up != nil && len(it.up.actions) == 1 && it.up.actions[0].key == "core-update" {
			found = true
		}
	}
	if !found {
		t.Fatalf("stateItems has no core update: %+v", u.stateItems())
	}
	u.snap.Set(Snapshot{CoreUpdate: &CoreUpdateView{Current: "v1.19.34", Latest: "v1.19.35", Updating: true, Percent: 42}})
	l = u.coreUpdateLine()
	if l == nil || !l.busy || l.percent != 42 || !strings.Contains(l.text, "42%") {
		t.Fatalf("updating line = %+v", l)
	}
	u.snap.Set(Snapshot{})
	if l := u.coreUpdateLine(); l != nil {
		t.Fatalf("coreUpdateLine with no update = %+v", l)
	}
}

// The built-in Tailscale edition ships a core with the tailnet hooks and the
// client status API; an official core downloaded by the updater has neither,
// so it must never replace the bundled core or even be offered.
func TestBuiltinTailscaleUsesBundledCoreOnly(t *testing.T) {
	if !builtinCustomCore {
		t.Skip("only applies to the builtin_tailscale edition")
	}
	t.Setenv("MOHO_CORE", "")
	data := t.TempDir()
	bundled := filepath.Join(data, "bundled-core")
	down := filepath.Join(data, "kernel", "v1.19.99", core.BinName)
	if err := os.MkdirAll(filepath.Dir(down), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bundled, []byte("bundled"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(down, []byte("downloaded"), 0o700); err != nil {
		t.Fatal(err)
	}
	testCoreVersions(t, map[string]string{bundled: "v1.19.35", down: "v1.19.99"})
	if err := writeCorePointer(data, "v1.19.99"); err != nil {
		t.Fatal(err)
	}
	if got := installedCoreAt(data, bundled); got != bundled {
		t.Fatalf("installedCoreAt = %q, want bundled %q", got, bundled)
	}
	if coreUpdatesSupported() {
		t.Fatal("official core updates should be disabled in the builtin Tailscale edition")
	}
}
