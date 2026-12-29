package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"strings"
)

// appUpdateURL is the panel's guest endpoint for the latest app version and
// download URLs. It is a variable so tests can point at an httptest server.
var appUpdateURL = "https://xin.137531.xyz/api/v1/guest/app/getVersion"

const appUpdateMaxBody = 1 << 20

// appVersionResponse is the panel's envelope:
// {"status":"success","message":"...","data":{...},"error":null}.
type appVersionResponse struct {
	Status  string          `json:"status"`
	Message string          `json:"message"`
	Data    *appVersionData `json:"data"`
}

type appVersionData struct {
	WindowsVersion string `json:"windows_version"`
	WindowsURL     string `json:"windows_download_url"`
	// WindowsTailscaleVersion and WindowsTailscaleURL describe the separate
	// built-in Tailscale edition. The standard Windows build ignores them;
	// the Tailscale edition prefers them and falls back to the standard
	// Windows fields when the panel has not configured them yet.
	WindowsTailscaleVersion string `json:"windows_tailscale_version"`
	WindowsTailscaleURL     string `json:"windows_tailscale_download_url"`
	MacOSVersion            string `json:"macos_version"`
	MacOSURL       string `json:"macos_download_url"`
	// Optional per-architecture macOS downloads. When absent, the common
	// macOS fields are used (which may point at a page to choose from).
	MacOSArm64Version string `json:"macos_arm64_version"`
	MacOSArm64URL     string `json:"macos_arm64_download_url"`
	MacOSAmd64Version string `json:"macos_amd64_version"`
	MacOSAmd64URL     string `json:"macos_amd64_download_url"`
	// The panel uses macos_x64_* for the Intel build; accept both that and
	// the macos_amd64_* spelling.
	MacOSX64Version string `json:"macos_x64_version"`
	MacOSX64URL     string `json:"macos_x64_download_url"`
	AndroidVersion  string `json:"android_version"`
	AndroidURL        string `json:"android_download_url"`
}

// appRelease is what the panel says is the newest version for one platform,
// when it is newer than the version running.
type appRelease struct {
	Version string
	URL     string
}

func versionWithoutPrefix(v string) string {
	v = strings.TrimSpace(v)
	if len(v) > 0 && (v[0] == 'v' || v[0] == 'V') {
		return v[1:]
	}
	return v
}

// appVersionFor picks the fields for goos/goarch from the panel's response.
// macOS prefers an architecture-specific entry when the panel provides one.
func appVersionFor(data appVersionData, goos, goarch string) (version, download string) {
	return appVersionForEdition(data, goos, goarch, builtinTailscaleEdition)
}

// appVersionForEdition is appVersionFor with the Tailscale-edition choice made
// explicit, so both editions can be tested on any platform.
func appVersionForEdition(data appVersionData, goos, goarch string, tailscaleEdition bool) (version, download string) {
	switch goos {
	case "windows":
		if tailscaleEdition && (data.WindowsTailscaleVersion != "" || data.WindowsTailscaleURL != "") {
			return data.WindowsTailscaleVersion, data.WindowsTailscaleURL
		}
		return data.WindowsVersion, data.WindowsURL
	case "darwin":
		if goarch == "arm64" && (data.MacOSArm64Version != "" || data.MacOSArm64URL != "") {
			return data.MacOSArm64Version, data.MacOSArm64URL
		}
		if goarch == "amd64" {
			if data.MacOSAmd64Version != "" || data.MacOSAmd64URL != "" {
				return data.MacOSAmd64Version, data.MacOSAmd64URL
			}
			if data.MacOSX64Version != "" || data.MacOSX64URL != "" {
				return data.MacOSX64Version, data.MacOSX64URL
			}
		}
		return data.MacOSVersion, data.MacOSURL
	case "android":
		return data.AndroidVersion, data.AndroidURL
	}
	return "", ""
}

// fetchAppRelease asks the panel's update endpoint for the version for goos.
// It returns nil, nil when the panel has no valid newer download for this
// platform, so the caller treats that as the latest version.
func fetchAppRelease(ctx context.Context, c *http.Client, endpoint, goos, current string) (*appRelease, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if v := versionWithoutPrefix(current); v != "" {
		req.Header.Set("User-Agent", "DaShuiNiuPro/"+v)
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("get version: %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, appUpdateMaxBody+1))
	if err != nil {
		return nil, err
	}
	if len(body) > appUpdateMaxBody {
		return nil, fmt.Errorf("get version: response too large")
	}
	var env appVersionResponse
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, fmt.Errorf("get version: %w", err)
	}
	if env.Status != "success" {
		msg := strings.TrimSpace(env.Message)
		if msg == "" {
			msg = "status " + env.Status
		}
		return nil, fmt.Errorf("get version: %s", msg)
	}
	if env.Data == nil {
		return nil, nil
	}
	version, download := appVersionFor(*env.Data, goos, runtime.GOARCH)
	version = versionWithoutPrefix(version)
	download = strings.TrimSpace(download)
	if version == "" || download == "" || !newerVersion(version, versionWithoutPrefix(current)) {
		return nil, nil
	}
	u, err := url.Parse(download)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("get version: invalid download URL %q", download)
	}
	return &appRelease{Version: version, URL: download}, nil
}
