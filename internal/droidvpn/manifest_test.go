package droidvpn

import (
	"encoding/xml"
	"os"
	"regexp"
	"slices"
	"testing"
)

// The VPN leaves out the system's Wi-Fi sign-in app by the intent the
// system opens it with (captivePortalApps in Droidvpn.kt, #529). From
// Android 11 the lookup finds it only when <queries> names that intent:
// without it the lookup is empty and only the fallback names are left out.
func TestManifestQueriesCaptivePortal(t *testing.T) {
	b, err := os.ReadFile("kotlin/src/main/AndroidManifest.xml")
	if err != nil {
		t.Fatal(err)
	}
	type intent struct {
		Actions []struct {
			Name string `xml:"http://schemas.android.com/apk/res/android name,attr"`
		} `xml:"action"`
	}
	var m struct {
		Intents []intent `xml:"queries>intent"`
	}
	if err := xml.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile("kotlin/src/main/kotlin/com/github/oboo/moho/internal/droidvpn/Droidvpn.kt")
	if err != nil {
		t.Fatal(err)
	}
	got := regexp.MustCompile(`ACTION_CAPTIVE_PORTAL_SIGN_IN = "([^"]+)"`).FindSubmatch(src)
	if got == nil {
		t.Fatal("Droidvpn.kt has no ACTION_CAPTIVE_PORTAL_SIGN_IN")
	}
	action := string(got[1])
	if action != "android.net.conn.CAPTIVE_PORTAL" { // ConnectivityManager.ACTION_CAPTIVE_PORTAL_SIGN_IN
		t.Errorf("Droidvpn.kt looks up %q, not the system's sign-in intent", action)
	}
	if !slices.ContainsFunc(m.Intents, func(i intent) bool {
		return len(i.Actions) == 1 && i.Actions[0].Name == action
	}) {
		t.Errorf("the manifest's <queries> doesn't name %s, so the sign-in app can't be seen", action)
	}
}

// MIUI and HyperOS add a separate "获取应用列表" runtime permission, and the
// app asks the system for it at startup where the phone defines it. It does
// not ask for QUERY_ALL_PACKAGES: launcher apps still come from <queries>.
func TestManifestRequestsInstalledApps(t *testing.T) {
	b, err := os.ReadFile("kotlin/src/main/AndroidManifest.xml")
	if err != nil {
		t.Fatal(err)
	}
	type named struct {
		Name  string `xml:"http://schemas.android.com/apk/res/android name,attr"`
		Value string `xml:"http://schemas.android.com/apk/res/android value,attr"`
	}
	var m struct {
		Permissions []named `xml:"uses-permission"`
		MetaData    []named `xml:"application>meta-data"`
	}
	if err := xml.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	requested := false
	for _, p := range m.Permissions {
		if p.Name == "com.android.permission.GET_INSTALLED_APPS" {
			requested = true
		}
		if p.Name == "android.permission.QUERY_ALL_PACKAGES" {
			t.Error("manifest requests android.permission.QUERY_ALL_PACKAGES; package lookups should stay scoped to <queries>")
		}
	}
	if !requested {
		t.Error("manifest lacks uses-permission com.android.permission.GET_INSTALLED_APPS")
	}
	for _, d := range m.MetaData {
		if d.Name == "do_not_need_get_installed_apps" && d.Value == "true" {
			t.Error("manifest still opts out of the installed apps permission")
		}
	}
	src, err := os.ReadFile("kotlin/src/main/kotlin/com/github/oboo/moho/internal/droidvpn/Droidvpn.kt")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`INSTALLED_APPS_PERMISSION\s*=\s*"com\.android\.permission\.GET_INSTALLED_APPS"`).Match(src) {
		t.Error("Droidvpn.kt does not name com.android.permission.GET_INSTALLED_APPS")
	}
	if !regexp.MustCompile(`requestPermissions\(arrayOf\(perm\), 0x6d7a\)`).Match(src) {
		t.Error("Droidvpn.kt does not request the installed apps permission")
	}
}
