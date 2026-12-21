package main

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/oboo/moho/internal/i18n"
)

// TestBackupRemoved: 备份与恢复 is not among the settings any more, in any
// language, and its rows cannot be reached.
func TestBackupRemoved(t *testing.T) {
	defer i18n.Set("zh")
	for _, lang := range i18n.Languages {
		i18n.Set(lang)
		if sectionByID("backup").id != "" {
			t.Errorf("%s: backup is still a settings section", lang)
		}
		for _, g := range settingsGroups {
			if slices.Contains(g.ids, "backup") {
				t.Errorf("%s: group %s still lists backup", lang, g.en)
			}
		}
		u := snapUI()
		tt := ui.NewTesterWith(u.settingsView, 760, 900, ui.TesterOptions{})
		tt.Advance(time.Second)
		for _, w := range []string{i18n.T("备份与恢复", "Backup & restore"), i18n.T("导出配置", "Export configuration"), i18n.T("从 WebDAV 恢复（兼容）", "Restore from WebDAV (merge)")} {
			if tt.HasText(w) {
				t.Errorf("%s: settings still shows %q", lang, w)
			}
		}
		noUntracked(t, tt)
	}
}
