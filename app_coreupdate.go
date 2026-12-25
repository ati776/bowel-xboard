package main

// Updating the mihomo core alone, without replacing the app. The official
// MetaCubeX release for this platform is downloaded, checked, and kept
// under the app's data directory; the app starts it instead of its bundled
// core from then on. Only desktop builds can swap the core: Android's and
// iOS's cores are libraries built into the app or its VPN extension.

import (
	"archive/zip"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"github.com/oboo/moho/internal/core"
	"github.com/oboo/moho/internal/i18n"
	"github.com/oboo/moho/internal/tun"
)

// coreReleaseURL is the latest official mihomo release. It is a var so tests
// can point it at a local server.
var coreReleaseURL = "https://api.github.com/repos/MetaCubeX/mihomo/releases/latest"

// coreVersionOf reads a core file's version. Tests replace it.
var coreVersionOf = tun.Version

const (
	coreReleaseMax = 4 << 20          // the JSON answer
	coreArchiveMax = 256 << 20        // one decompressed core
	coreUpdateWait = 15 * time.Minute // one download
)

var (
	// The same pacing as the app's own update check: wait for the core to
	// settle, look again twice a day, and retry offline sooner.
	coreUpdateFirst = 25 * time.Second
	coreUpdateEvery = 6 * time.Hour
	coreUpdateRetry = 30 * time.Minute
)

// coreUpdateState is what the last check found, and the update under way.
type coreUpdateState struct {
	mu       sync.Mutex
	current  string
	latest   string
	asset    coreReleaseAsset
	updating bool
	percent  int
}

type coreRelease struct {
	Tag    string             `json:"tag_name"`
	Assets []coreReleaseAsset `json:"assets"`
}

type coreReleaseAsset struct {
	Name   string `json:"name"`
	URL    string `json:"browser_download_url"`
	APIURL string `json:"url"`
	Size   int64  `json:"size"`
}

// coreUpdatesSupported says whether this build can run a core downloaded
// after the app was built. $MOHO_CORE picks a core explicitly for
// development, and is left alone.
func coreUpdatesSupported() bool {
	if builtinCustomCore || os.Getenv("MOHO_CORE") != "" {
		return false
	}
	return runtime.GOOS != "android" && runtime.GOOS != "ios"
}

// coreFile is the core the app was built with, or the downloaded one that
// replaced it.
func (a *App) coreFile() string {
	a.coreMu.RLock()
	defer a.coreMu.RUnlock()
	return a.coreBin
}

func (a *App) setCoreFile(path string) {
	a.coreMu.Lock()
	a.coreBin = path
	a.coreMu.Unlock()
}

// coreUpdateLoop looks for a newer mihomo core while the app runs.
func (a *App) coreUpdateLoop() {
	if !coreUpdatesSupported() {
		return
	}
	wait := coreUpdateFirst
	for {
		time.Sleep(wait)
		wait = coreUpdateEvery
		if err := a.checkCoreUpdate(); err != nil {
			log.Println("core update:", err) // offline, most likely: no reminder
			wait = coreUpdateRetry
		}
	}
}

// checkCoreUpdate asks GitHub for the latest official release and keeps
// it as the reminder when it is newer than the core in use.
func (a *App) checkCoreUpdate() error {
	if !coreUpdatesSupported() {
		return nil
	}
	current := coreVersionOf(a.coreFile())
	if current == "" {
		return errors.New(i18n.T("无法读取当前内核的版本", "Couldn't read the current core's version"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	rel, err := fetchLatestCoreRelease(ctx, a.http, coreReleaseURL)
	if err != nil {
		return err
	}
	var asset coreReleaseAsset
	found := coreVersionNewer(rel.Tag, current)
	if found {
		asset, err = selectCoreAsset(rel, runtime.GOOS, runtime.GOARCH)
		if err != nil {
			return err
		}
	}
	u := &a.coreUpd
	u.mu.Lock()
	if u.updating {
		u.mu.Unlock()
		return nil
	}
	u.current = current
	if found {
		u.latest, u.asset = rel.Tag, asset
	} else {
		u.latest, u.asset = "", coreReleaseAsset{}
	}
	u.mu.Unlock()
	a.emit()
	return nil
}

func fetchLatestCoreRelease(ctx context.Context, client *http.Client, url string) (coreRelease, error) {
	var rel coreRelease
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return rel, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "bowel/"+mygo.App.Version())
	resp, err := client.Do(req)
	if err != nil {
		return rel, fmt.Errorf(i18n.T("检查内核更新失败: %w", "Checking for a core update failed: %w"), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return rel, fmt.Errorf(i18n.T("检查内核更新失败: GitHub 回答 %s", "Checking for a core update failed: GitHub answered %s"), resp.Status)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, coreReleaseMax)).Decode(&rel); err != nil {
		return rel, fmt.Errorf(i18n.T("检查内核更新失败: %w", "Checking for a core update failed: %w"), err)
	}
	if strings.TrimSpace(rel.Tag) == "" {
		return rel, errors.New(i18n.T("检查内核更新失败: 发布信息里没有版本号", "Checking for a core update failed: the release has no version"))
	}
	return rel, nil
}

// selectCoreAsset picks the official build this machine runs, matching
// scripts/fetch-core.sh: amd64 Windows and Intel Macs use the v1 build
// (the default needs AVX2), Linux amd64 prefers the default with v1 as a
// fallback.
func selectCoreAsset(rel coreRelease, goos, goarch string) (coreReleaseAsset, error) {
	ext := ".gz"
	if goos == "windows" {
		ext = ".zip"
	}
	var variants []string
	switch {
	case (goos == "windows" || goos == "darwin") && goarch == "amd64":
		variants = []string{"v1", ""}
	case goos == "linux" && goarch == "amd64":
		variants = []string{"", "v1"}
	default:
		variants = []string{""}
	}
	for _, variant := range variants {
		name := "mihomo-" + goos + "-" + goarch
		if variant != "" {
			name += "-" + variant
		}
		name += "-" + rel.Tag + ext
		for _, a := range rel.Assets {
			if a.Name == name && a.URL != "" {
				return a, nil
			}
		}
	}
	return coreReleaseAsset{}, fmt.Errorf(i18n.T("这个内核版本没有 %s/%s 的安装包", "This core release has no package for %s/%s"), goos, goarch)
}

// coreVersionNewer says whether a is a later release than b. Unparseable
// versions are never newer, so a strange tag never starts an update.
func coreVersionNewer(a, b string) bool {
	pa, oka := parseCoreVersion(a)
	pb, okb := parseCoreVersion(b)
	if !oka || !okb {
		return false
	}
	if c := compareParsedCoreVersion(pa, pb); c != 0 {
		return c > 0
	}
	return false
}

func coreVersionEqual(a, b string) bool {
	pa, oka := parseCoreVersion(a)
	pb, okb := parseCoreVersion(b)
	if !oka || !okb {
		return false
	}
	return compareParsedCoreVersion(pa, pb) == 0
}

type parsedCoreVersion struct {
	numbers []int
	pre     string
}

func parseCoreVersion(s string) (parsedCoreVersion, bool) {
	var v parsedCoreVersion
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
	if i := strings.IndexByte(s, '+'); i >= 0 {
		s = s[:i]
	}
	if i := strings.IndexByte(s, '-'); i >= 0 {
		v.pre, s = s[i+1:], s[:i]
	}
	if s == "" {
		return v, false
	}
	for _, part := range strings.Split(s, ".") {
		if part == "" {
			return v, false
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return v, false
		}
		v.numbers = append(v.numbers, n)
	}
	return v, true
}

func compareParsedCoreVersion(a, b parsedCoreVersion) int {
	n := max(len(a.numbers), len(b.numbers))
	for i := 0; i < n; i++ {
		av, bv := 0, 0
		if i < len(a.numbers) {
			av = a.numbers[i]
		}
		if i < len(b.numbers) {
			bv = b.numbers[i]
		}
		if av != bv {
			if av > bv {
				return 1
			}
			return -1
		}
	}
	// A stable release is newer than a prerelease of the same numbers.
	switch {
	case a.pre == b.pre:
		return 0
	case a.pre == "":
		return 1
	case b.pre == "":
		return -1
	case a.pre > b.pre:
		return 1
	default:
		return -1
	}
}

// coreUpdateView is the homepage's reminder, nil when there is nothing to
// say.
func (a *App) coreUpdateView() *CoreUpdateView {
	if !coreUpdatesSupported() {
		return nil
	}
	u := &a.coreUpd
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.updating {
		return &CoreUpdateView{Current: u.current, Latest: u.latest, Updating: true, Percent: u.percent}
	}
	if u.latest == "" {
		return nil
	}
	return &CoreUpdateView{Current: u.current, Latest: u.latest}
}

// updateCore downloads the newer core found by checkCoreUpdate, checks it,
// puts it in the app's data directory, and restarts the running core on
// it. The app itself is not replaced.
func (a *App) updateCore() error {
	if !coreUpdatesSupported() {
		return errors.New(i18n.T("这个平台不能单独更新内核", "The core can't be updated on its own on this platform"))
	}
	u := &a.coreUpd
	u.mu.Lock()
	if u.updating {
		u.mu.Unlock()
		return errors.New(i18n.T("内核正在更新", "The core is already being updated"))
	}
	if u.latest == "" || u.asset.URL == "" {
		u.mu.Unlock()
		return errors.New(i18n.T("内核已是最新版本", "The core is already the latest version"))
	}
	version, asset := u.latest, u.asset
	u.updating, u.percent = true, 0
	u.mu.Unlock()
	a.emit()
	defer func() {
		u.mu.Lock()
		u.updating = false
		u.percent = 0
		u.mu.Unlock()
		a.emit()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), coreUpdateWait)
	defer cancel()
	lastEmit := time.Time{}
	progress := func(done, total int64) {
		pct := 0
		if total > 0 {
			pct = int(done * 100 / total)
			if pct > 100 {
				pct = 100
			}
			if pct == 100 && done < total {
				pct = 99
			}
		}
		u.mu.Lock()
		changed := u.percent != pct
		u.percent = pct
		u.mu.Unlock()
		if changed && (time.Since(lastEmit) > 200*time.Millisecond || pct >= 99) {
			lastEmit = time.Now()
			a.emit()
		}
	}
	target, err := a.prepareCoreDownload(ctx, version, asset, progress)
	if err != nil {
		return err
	}
	if err := a.activateCore(version, target); err != nil {
		return err
	}
	u.mu.Lock()
	u.current = version
	if u.latest == version {
		u.latest, u.asset = "", coreReleaseAsset{}
	}
	u.mu.Unlock()
	return nil
}

func (a *App) prepareCoreDownload(ctx context.Context, version string, asset coreReleaseAsset, progress func(done, total int64)) (string, error) {
	if !validCoreTag(version) {
		return "", fmt.Errorf(i18n.T("内核版本号 %q 不能用", "The core version %q can't be used"), version)
	}
	kernel := filepath.Join(a.dataDir, "kernel")
	if err := os.MkdirAll(kernel, 0o700); err != nil {
		return "", err
	}
	dl, err := os.CreateTemp(kernel, "download-*")
	if err != nil {
		return "", err
	}
	dlPath := dl.Name()
	defer os.Remove(dlPath)
	defer dl.Close()
	if err := a.downloadCoreAsset(ctx, asset, dl, progress); err != nil {
		return "", err
	}
	pattern := "core-*"
	if runtime.GOOS == "windows" {
		pattern = "core-*.exe"
	}
	stage, err := os.CreateTemp(kernel, pattern)
	if err != nil {
		return "", err
	}
	stagePath := stage.Name()
	stage.Close()
	defer os.Remove(stagePath)
	if _, err := dl.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	if err := extractCoreArchive(asset.Name, dl, stagePath); err != nil {
		return "", fmt.Errorf(i18n.T("解开内核安装包失败: %w", "Unpacking the core package failed: %w"), err)
	}
	if err := signDownloadedCore(stagePath); err != nil {
		return "", err
	}
	if got := coreVersionOf(stagePath); !coreVersionEqual(got, version) {
		if got == "" {
			got = i18n.T("读不出版本", "no version")
		}
		return "", fmt.Errorf(i18n.T("新内核的版本不对：想要 %s，得到 %s", "The new core is the wrong version: wanted %s, got %s"), version, got)
	}
	dir := filepath.Join(kernel, version)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	target := filepath.Join(dir, core.BinName)
	if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
		return "", err
	}
	if err := os.Rename(stagePath, target); err != nil {
		return "", err
	}
	if err := os.Chmod(target, 0o755); err != nil {
		return "", err
	}
	return target, nil
}

func (a *App) downloadCoreAsset(ctx context.Context, asset coreReleaseAsset, dst *os.File, progress func(done, total int64)) error {
	try := func(url string) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Accept", "application/octet-stream")
		req.Header.Set("User-Agent", "bowel/"+mygo.App.Version())
		resp, err := a.http.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("HTTP %s", resp.Status)
		}
		total := resp.ContentLength
		if total <= 0 {
			total = asset.Size
		}
		buf := make([]byte, 64<<10)
		var done int64
		for {
			n, rerr := resp.Body.Read(buf)
			if n > 0 {
				if _, werr := dst.Write(buf[:n]); werr != nil {
					return werr
				}
				done += int64(n)
				if progress != nil {
					progress(done, total)
				}
			}
			if rerr == io.EOF {
				return nil
			}
			if rerr != nil {
				return rerr
			}
		}
	}
	if err := try(asset.URL); err != nil {
		// GitHub's download host can answer 504 while the API serves the
		// same asset, so try the API URL once before giving up.
		if asset.APIURL != "" && asset.APIURL != asset.URL {
			if rerr := dst.Truncate(0); rerr == nil {
				_, _ = dst.Seek(0, io.SeekStart)
				if aerr := try(asset.APIURL); aerr == nil {
					return nil
				} else {
					return fmt.Errorf(i18n.T("下载内核失败: %v（备用地址也失败: %v）", "Downloading the core failed: %v (the fallback also failed: %v)"), err, aerr)
				}
			}
		}
		return fmt.Errorf(i18n.T("下载内核失败: %w", "Downloading the core failed: %w"), err)
	}
	return nil
}

// extractCoreArchive writes the core binary inside the release package at
// dst, executable. Windows releases are a zip holding mihomo.exe; the
// others are a gzip of the binary.
func extractCoreArchive(assetName string, archive *os.File, dst string) error {
	lower := strings.ToLower(assetName)
	if strings.HasSuffix(lower, ".zip") {
		fi, err := archive.Stat()
		if err != nil {
			return err
		}
		zr, err := zip.NewReader(archive, fi.Size())
		if err != nil {
			return err
		}
		for _, f := range zr.File {
			if f.FileInfo().IsDir() || !strings.EqualFold(filepath.Ext(f.Name), ".exe") {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				return err
			}
			err = writeCoreFile(dst, rc)
			rc.Close()
			return err
		}
		return errors.New(i18n.T("压缩包里没有 .exe 内核", "The zip has no .exe core"))
	}
	if strings.HasSuffix(lower, ".gz") {
		gz, err := gzip.NewReader(archive)
		if err != nil {
			return err
		}
		defer gz.Close()
		return writeCoreFile(dst, gz)
	}
	return fmt.Errorf(i18n.T("不认识的安装包 %s", "Unknown package %s"), assetName)
}

func writeCoreFile(dst string, r io.Reader) error {
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o700)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(r, coreArchiveMax+1))
	cerr := f.Close()
	if err != nil {
		return err
	}
	if cerr != nil {
		return cerr
	}
	if n > coreArchiveMax {
		_ = os.Remove(dst)
		return errors.New(i18n.T("内核文件过大", "The core file is too big"))
	}
	if n == 0 {
		return errors.New(i18n.T("安装包里的内核是空的", "The package's core is empty"))
	}
	return os.Chmod(dst, 0o755)
}

// activateCore starts the app's core on the downloaded file. With TUN in
// use, the root copy it runs from is replaced first; a running core is
// stopped and the config made again, which starts the new core. If that
// fails, the old core is put back.
func (a *App) activateCore(version, target string) error {
	oldPath := a.coreFile()
	oldRun := a.core.BinPath()
	oldStale := a.tunStale.Load()
	kernel := filepath.Join(a.dataDir, "kernel")
	pointer := filepath.Join(kernel, "current")
	prevPointer, prevErr := os.ReadFile(pointer)
	s := a.settings.Get()
	tunOn := a.tunWanted(s)
	// On Linux as root the core is already the app's own root child: no
	// copy is made, and startBin uses the target directly.
	rootCore := tun.RootCore()
	needCopy := tunOn && !rootCore && runtime.GOOS != "windows" && a.tunBin != "" && a.tunBin != target
	if needCopy {
		if err := osTun.install(target, a.tunBin); err != nil {
			return err
		}
	}
	if err := writeCorePointer(a.dataDir, version); err != nil {
		if needCopy {
			_ = osTun.install(oldPath, a.tunBin)
		}
		return err
	}
	a.setCoreFile(target)
	var newRun string
	switch {
	case rootCore:
		newRun = target
		a.tunStale.Store(false)
	case tunOn && a.tunBin != "" && a.tunBin != target && osTun.installed(a.tunBin):
		newRun = a.tunBin
		a.tunStale.Store(false)
	default:
		newRun = target
		stale := false
		if !tun.AsksEachStart && a.tunBin != "" && a.tunBin != target && osTun.installed(a.tunBin) {
			stale = tun.Stale(target, a.tunBin)
		}
		a.tunStale.Store(stale)
	}
	a.core.Stop()
	a.core.SetBin(newRun)
	if err := a.afterTakeover(); err != nil {
		if prevErr == nil {
			_ = os.WriteFile(pointer, prevPointer, 0o600)
		} else {
			_ = os.Remove(pointer)
		}
		a.setCoreFile(oldPath)
		a.tunStale.Store(oldStale)
		if needCopy {
			_ = osTun.install(oldPath, a.tunBin) // put the old core back if we can
		}
		a.core.Stop()
		a.core.SetBin(oldRun)
		if rerr := a.afterTakeover(); rerr != nil {
			log.Printf("core update: rollback also failed: %v", rerr)
			return errors.Join(err, rerr)
		}
		return err
	}
	return nil
}

func corePointerPath(data string) string { return filepath.Join(data, "kernel", "current") }

func validCoreTag(tag string) bool {
	if tag == "" || tag == "." || tag == ".." || strings.ContainsAny(tag, `/\`) || strings.Contains(tag, ":") {
		return false
	}
	for _, r := range tag {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_', r == '+':
		default:
			return false
		}
	}
	return true
}

func readCorePointer(data string) string {
	b, err := os.ReadFile(corePointerPath(data))
	if err != nil {
		return ""
	}
	tag := strings.TrimSpace(string(b))
	if !validCoreTag(tag) {
		return ""
	}
	return tag
}

func writeCorePointer(data, version string) error {
	if !validCoreTag(version) {
		return fmt.Errorf(i18n.T("内核版本号 %q 不能用", "The core version %q can't be used"), version)
	}
	dir := filepath.Join(data, "kernel")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "current-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(name)
		}
	}()
	if _, err := io.WriteString(tmp, version+"\n"); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, filepath.Join(dir, "current")); err != nil {
		return err
	}
	ok = true
	return nil
}

// installedCoreAt is the core newApp runs: a downloaded newer core kept
// under data/kernel, or the bundled one. A downloaded core older than the
// bundled one (after an app update) is ignored, and so is a pointer whose
// file is gone.
func installedCoreAt(data, bundled string) string {
	if builtinCustomCore || os.Getenv("MOHO_CORE") != "" || runtime.GOOS == "android" || runtime.GOOS == "ios" {
		return bundled
	}
	tag := readCorePointer(data)
	if tag == "" {
		return bundled
	}
	p := filepath.Join(data, "kernel", tag, core.BinName)
	fi, err := os.Stat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return bundled
	}
	saved := coreVersionOf(p)
	if saved == "" {
		log.Printf("core: downloaded core at %s does not run; using the bundled one", p)
		return bundled
	}
	if bundledVersion := coreVersionOf(bundled); bundledVersion != "" && !coreVersionNewer(saved, bundledVersion) {
		return bundled
	}
	return p
}
