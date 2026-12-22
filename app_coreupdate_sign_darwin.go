//go:build darwin && !ios

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/oboo/moho/internal/i18n"
)

// coreEntitlements is what mihomo's EasyTier (WebAssembly) needs under
// macOS's hardened runtime; it is shipped with the bundled core as
// core.entitlements.plist. Signed here with an identifier carrying a dot,
// so macOS also shows the core who opened a connection.
const coreEntitlements = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>com.apple.security.cs.allow-unsigned-executable-memory</key>
	<true/>
</dict>
</plist>
`

func signDownloadedCore(path string) error {
	dir := filepath.Dir(path)
	ent, err := os.CreateTemp(dir, "entitlements-*.plist")
	if err != nil {
		return err
	}
	entPath := ent.Name()
	defer os.Remove(entPath)
	if _, err := ent.WriteString(coreEntitlements); err != nil {
		ent.Close()
		return err
	}
	if err := ent.Close(); err != nil {
		return err
	}
	out, err := exec.Command("/usr/bin/codesign", "--force", "--sign", "-",
		"--identifier", "dev.moho.app.core", "--entitlements", entPath, path).CombinedOutput()
	if err != nil {
		return fmt.Errorf(i18n.T("签名新内核失败: %v\n%s", "Signing the new core failed: %v\n%s"), err, out)
	}
	return nil
}
