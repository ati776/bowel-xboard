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

// MIUI and HyperOS add a separate "获取应用列表" permission and may prompt
// on package lookups unless the app opts out. The app never enumerates
// installed packages (it only uses <queries>); opt out and do not request
// com.android.permission.GET_INSTALLED_APPS itself.
func TestManifestDoesNotRequestInstalledApps(t *testing.T) {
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
	for _, p := range m.Permissions {
		if p.Name == "com.android.permission.GET_INSTALLED_APPS" || p.Name == "android.permission.QUERY_ALL_PACKAGES" {
			t.Errorf("manifest requests %s; package lookups should stay scoped to <queries>", p.Name)
		}
	}
	for _, d := range m.MetaData {
		if d.Name == "do_not_need_get_installed_apps" && d.Value == "true" {
			return
		}
	}
	t.Error("manifest lacks <meta-data android:name=\"do_not_need_get_installed_apps\" android:value=\"true\"/>")
}
