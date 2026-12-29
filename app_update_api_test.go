package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"

	"github.com/egoist/mygo"
)

func TestAppVersionForPlatforms(t *testing.T) {
	data := appVersionData{
		WindowsVersion: "3.1.0", WindowsURL: "https://example.com/win.exe",
		MacOSVersion: "3.2.0", MacOSURL: "https://example.com/mac.dmg",
		AndroidVersion: "3.3.0", AndroidURL: "https://example.com/app.apk",
	}
	for _, c := range []struct {
		goos, version, url string
	}{
		{"windows", "3.1.0", "https://example.com/win.exe"},
		{"darwin", "3.2.0", "https://example.com/mac.dmg"},
		{"android", "3.3.0", "https://example.com/app.apk"},
		{"linux", "", ""},
	} {
		version, download := appVersionFor(data, c.goos, "amd64")
		if version != c.version || download != c.url {
			t.Errorf("%s: got %q %q, want %q %q", c.goos, version, download, c.version, c.url)
		}
	}
}

func TestAppVersionForMacArch(t *testing.T) {
	data := appVersionData{
		MacOSVersion: "3.2.0", MacOSURL: "https://example.com/mac.dmg",
		MacOSArm64Version: "3.2.0", MacOSArm64URL: "https://example.com/mac-arm64.dmg",
		MacOSAmd64Version: "3.2.0", MacOSAmd64URL: "https://example.com/mac-amd64.dmg",
	}
	for _, c := range []struct {
		goarch, version, url string
	}{
		{"arm64", "3.2.0", "https://example.com/mac-arm64.dmg"},
		{"amd64", "3.2.0", "https://example.com/mac-amd64.dmg"},
	} {
		version, download := appVersionFor(data, "darwin", c.goarch)
		if version != c.version || download != c.url {
			t.Errorf("%s: got %q %q, want %q %q", c.goarch, version, download, c.version, c.url)
		}
	}
	// Without architecture-specific fields both architectures fall back to
	// the common macOS entry (for example a single download-choice page).
	common := appVersionData{MacOSVersion: "3.2.0", MacOSURL: "https://example.com/mac"}
	for _, arch := range []string{"arm64", "amd64"} {
		if v, u := appVersionFor(common, "darwin", arch); v != "3.2.0" || u != "https://example.com/mac" {
			t.Errorf("fallback %s: got %q %q", arch, v, u)
		}
	}
}

func TestAppVersionForTailscaleEdition(t *testing.T) {
	data := appVersionData{
		WindowsVersion: "3.0.1", WindowsURL: "https://example.com/win.zip",
		WindowsTailscaleVersion: "3.0.2", WindowsTailscaleURL: "https://example.com/tailscale.zip",
	}
	if v, u := appVersionForEdition(data, "windows", "amd64", false); v != "3.0.1" || u != "https://example.com/win.zip" {
		t.Errorf("standard edition: got %q %q", v, u)
	}
	if v, u := appVersionForEdition(data, "windows", "amd64", true); v != "3.0.2" || u != "https://example.com/tailscale.zip" {
		t.Errorf("tailscale edition: got %q %q", v, u)
	}
	fallback := appVersionData{WindowsVersion: "3.0.1", WindowsURL: "https://example.com/win.zip"}
	if v, u := appVersionForEdition(fallback, "windows", "amd64", true); v != "3.0.1" || u != "https://example.com/win.zip" {
		t.Errorf("tailscale fallback: got %q %q", v, u)
	}
	if v, u := appVersionForEdition(data, "darwin", "amd64", true); v != "" || u != "" {
		t.Errorf("non-windows: got %q %q", v, u)
	}
}

func TestAppVersionForMacOSX64Alias(t *testing.T) {
	data := appVersionData{
		MacOSVersion: "3.2.0", MacOSURL: "https://example.com/mac.dmg",
		MacOSX64Version: "3.2.0", MacOSX64URL: "https://example.com/mac-x64.dmg",
	}
	if v, u := appVersionFor(data, "darwin", "amd64"); v != "3.2.0" || u != "https://example.com/mac-x64.dmg" {
		t.Errorf("x64 alias: got %q %q", v, u)
	}
	if v, u := appVersionFor(data, "darwin", "arm64"); v != "3.2.0" || u != "https://example.com/mac.dmg" {
		t.Errorf("arm64 fallback: got %q %q", v, u)
	}
}

func TestFetchAppRelease(t *testing.T) {
	const versionPath = "/api/v1/guest/app/getVersion"
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.URL.Path != versionPath || r.Method != http.MethodGet {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Accept") != "application/json" {
			t.Errorf("Accept = %q", r.Header.Get("Accept"))
		}
		if got := r.Header.Get("User-Agent"); !strings.HasPrefix(got, "DaShuiNiuPro/") {
			t.Errorf("User-Agent = %q", got)
		}
		_, _ = w.Write([]byte(`{
			"status":"success","message":"操作成功","error":null,
			"data":{
				"windows_version":"v3.1.0","windows_download_url":"https://example.com/dashuiniu-pro-win.exe",
				"macos_version":"3.2.0","macos_download_url":"https://example.com/dashuiniu-pro-mac.dmg",
				"android_version":"3.3.0","android_download_url":"https://example.com/dashuiniu-pro.apk"
			}
		}`))
	}))
	defer srv.Close()

	ctx := context.Background()
	for _, c := range []struct {
		goos, version, download string
	}{
		{"windows", "3.1.0", "https://example.com/dashuiniu-pro-win.exe"},
		{"darwin", "3.2.0", "https://example.com/dashuiniu-pro-mac.dmg"},
		{"android", "3.3.0", "https://example.com/dashuiniu-pro.apk"},
	} {
		got, err := fetchAppRelease(ctx, srv.Client(), srv.URL+versionPath, c.goos, "3.0.0")
		if err != nil || got == nil || got.Version != c.version || got.URL != c.download {
			t.Errorf("%s: got %+v, err %v", c.goos, got, err)
		}
		if got, err := fetchAppRelease(ctx, srv.Client(), srv.URL+versionPath, c.goos, "v4.0.0"); err != nil || got != nil {
			t.Errorf("%s newer current: got %+v, err %v", c.goos, got, err)
		}
	}
	if hits != 6 {
		t.Errorf("server hit %d times, want 6", hits)
	}
}

func TestFetchAppReleaseIgnoresMissingOrOld(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name, body string
	}{
		{"null data", `{"status":"success","message":"ok","data":null}`},
		{"null versions", `{"status":"success","data":{"windows_version":null,"windows_download_url":null}}`},
		{"empty fields", `{"status":"success","data":{}}`},
		{"version without url", `{"status":"success","data":{"windows_version":"9.9.9"}}`},
		{"url without version", `{"status":"success","data":{"windows_download_url":"https://example.com/a.exe"}}`},
		{"same version", `{"status":"success","data":{"windows_version":"3.0.0","windows_download_url":"https://example.com/a.exe"}}`},
		{"older version", `{"status":"success","data":{"windows_version":"2.9.9","windows_download_url":"https://example.com/a.exe"}}`},
		{"prerelease", `{"status":"success","data":{"windows_version":"3.1.0-beta.1","windows_download_url":"https://example.com/a.exe"}}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(c.body))
			}))
			defer srv.Close()
			got, err := fetchAppRelease(ctx, srv.Client(), srv.URL, "windows", "3.0.0")
			if err != nil || got != nil {
				t.Fatalf("got %+v, err %v", got, err)
			}
		})
	}
}

func TestFetchAppReleaseErrors(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name string
		code int
		body string
	}{
		{"server error", http.StatusBadGateway, `upstream`},
		{"bad json", http.StatusOK, `{`},
		{"status failure", http.StatusOK, `{"status":"error","message":"维护中","data":null}`},
		{"bad url", http.StatusOK, `{"status":"success","data":{"windows_version":"4.0.0","windows_download_url":"javascript:alert(1)"}}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(c.code)
				_, _ = w.Write([]byte(c.body))
			}))
			defer srv.Close()
			got, err := fetchAppRelease(ctx, srv.Client(), srv.URL, "windows", "3.0.0")
			if err == nil || got != nil {
				t.Fatalf("got %+v, err %v", got, err)
			}
			if c.name == "status failure" && !strings.Contains(err.Error(), "维护中") {
				t.Fatalf("error %q does not carry the panel's message", err)
			}
		})
	}
}

func TestUseAPKUpdatesChecksPanel(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "darwin" && runtime.GOOS != "android" {
		t.Skip("panel API is for Windows, macOS and Android")
	}
	platform := runtime.GOOS
	if platform == "darwin" {
		platform = "macos"
	}
	data := map[string]any{platform + "_version": "9.9.9", platform + "_download_url": "https://example.com/download"}
	body, err := json.Marshal(map[string]any{"status": "success", "message": "操作成功", "data": data, "error": nil})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("User-Agent"); got != "DaShuiNiuPro/3.0.0" {
			t.Errorf("User-Agent = %q", got)
		}
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	savedOS := osUpdate
	savedUpdateURL := appUpdateURL
	savedVersion := mygo.App.Version()
	apkState.mu.Lock()
	savedChecked, savedFound, savedDismissed := apkState.checked, apkState.found, apkState.dismissed
	apkState.mu.Unlock()
	t.Cleanup(func() {
		osUpdate = savedOS
		appUpdateURL = savedUpdateURL
		mygo.App.SetVersion(savedVersion)
		apkState.mu.Lock()
		apkState.checked, apkState.found, apkState.dismissed = savedChecked, savedFound, savedDismissed
		apkState.mu.Unlock()
		apkState.opening.Store(false)
	})

	mygo.App.SetVersion("3.0.0")
	appUpdateURL = srv.URL
	a := &App{dataDir: t.TempDir()}
	a.useAPKUpdates()
	if !osUpdate.enabled() {
		t.Fatal("signed release build cannot check for updates")
	}
	if err := a.checkUpdate(); err != nil {
		t.Fatal(err)
	}
	v := a.updateView()
	if v == nil || v.Status != updateAvailable || v.Version != "9.9.9" {
		t.Fatalf("view = %+v", v)
	}
	if a.upd.found == nil || a.upd.found.open == nil {
		t.Fatal("panel update should open its download instead of installing a signed package")
	}
	if runtime.GOOS == "android" {
		if pkg := updatePackage(v); pkg == "" {
			t.Error("Android update has no package line")
		}
	}
}
