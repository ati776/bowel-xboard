package i18n

// The home account card's words. Kept in a file of their own so that
// other work on the main tables merges cleanly.
func init() {
	for k, v := range jaAccount {
		if _, ok := jaTable[k]; !ok {
			jaTable[k] = v
		}
	}
	for k, v := range hantAccount {
		if _, ok := hantTable[k]; !ok {
			hantTable[k] = v
		}
	}
}

var jaAccount = map[string]string{
	"已用 / 总流量":   "使用量 / 合計",
	"流量重置":       "通信量リセット",
	"订阅到期":       "サブスクリプション期限",
	"到期 %s":      "期限 %s",
	"还有 %d 天":    "あと %d 日",
	"今天重置":       "本日リセット",
	"即将重置":       "まもなくリセット",
	"长期有效":       "無期限",
	"不限流量":       "通信量無制限",
	"%s / 不限":    "%s / 無制限",
	"面板没有返回账号信息": "パネルがアカウント情報を返しませんでした",
	"退出登录":       "ログアウト",
	"放进托盘":       "タスクトレイに格納",
}

var hantAccount = map[string]string{
	"已用 / 总流量":   "已用 / 總流量",
	"流量重置":       "流量重置",
	"订阅到期":       "訂閱到期",
	"到期 %s":      "到期 %s",
	"还有 %d 天":    "還有 %d 天",
	"今天重置":       "今天重置",
	"即将重置":       "即將重置",
	"长期有效":       "長期有效",
	"不限流量":       "不限流量",
	"%s / 不限":    "%s / 不限",
	"面板没有返回账号信息": "面板沒有回傳帳號資訊",
	"退出登录":       "登出",
	"放进托盘":       "收進系統匣",
}
