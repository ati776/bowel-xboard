package i18n

// The strings of manual subscription updates and the update date on the
// mode card, kept apart so that other work on the main tables merges cleanly.
func init() {
	for k, v := range jaSubscription {
		if _, ok := jaTable[k]; !ok {
			jaTable[k] = v
		}
	}
	for k, v := range hantSubscription {
		if _, ok := hantTable[k]; !ok {
			hantTable[k] = v
		}
	}
}

var jaSubscription = map[string]string{
	"%d年%d月%d日": "%d年%d月%d日",
	"更新订阅":      "サブスクリプションを更新",
	"更新中…":      "更新中…",
	"无更新":       "更新なし",
	"订阅日期：%s":   "サブスクリプション更新日：%s",
	"订阅版本：%s":   "サブスクリプションバージョン：%s",
}

var hantSubscription = map[string]string{
	"%d年%d月%d日": "%d年%d月%d日",
	"更新订阅":      "更新訂閱",
	"更新中…":      "更新中…",
	"无更新":       "無更新",
	"订阅日期：%s":   "訂閱日期：%s",
	"订阅版本：%s":   "訂閱版本：%s",
}
