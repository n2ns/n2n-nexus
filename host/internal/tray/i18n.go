package tray

import (
	"os"
	"strings"
)

// texts are the tray's user-facing strings.
type texts struct {
	Tooltip          string
	StatusRunning    string // %s: version; the host runs in this tray
	StatusService    string // %s: version; the host runs in the background service
	StatusServe      string // %s: version; the host runs as serve in a terminal
	StatusOtherTray  string // %s: version; the host runs in another tray
	StatusStopped    string // no host answers; the error is on the next line
	StoppedVersion   string // %s, %s: StatusStopped, version of this tray
	OnlineSessions   string // %d: agent sessions not offline
	ServiceDown      string
	HostGone         string // the host this tray controlled has ended
	ServiceNotBack   string // %d: seconds waited
	OpenLogs         string
	OpenData         string
	LAN              string
	Autostart        string
	CheckUpdates     string
	UpdateTo         string // %s: version
	UpdateAvailable  string // %s: version
	UpdateUpToDate   string // %s: version
	UpdateFailed     string // %s: error
	Restart          string
	Quit             string
	FirewallNotice   string // %d TCP port, %d UDP discovery port
	FirewallFailed   string // %d TCP port, %d UDP discovery port, %s error
	RestartNoControl string
	Error            string // %s: error
	AlreadyOpen      string // another tray runs the host for this data directory
	AlreadyRunning   string // %d: PID; another host runs for this data directory and does not answer
	PortUsed         string // %d: port, %s: details in brackets, or ""
	PortUsedByHost   string // %d: port, %s: version, %s: details, or ""
	SettingsWrong    string // %v: error
	UpdateByHand     string // %s: version
	FirewallKept     string // %d TCP port, %d UDP discovery port, %s error
	NewProgramFails  string // %s: path, %v: error
}

var english = texts{
	Tooltip:          "n2n-nexus host",
	StatusRunning:    "Running · version %s",
	StatusService:    "Running · background service · version %s",
	StatusServe:      "Running · in a terminal (serve) · version %s",
	StatusOtherTray:  "Running · another tray · version %s",
	StatusStopped:    "Not running",
	StoppedVersion:   "%s · version %s",
	OnlineSessions:   "Online sessions: %d",
	ServiceDown:      "the background service does not answer",
	HostGone:         "the host that ran here has ended; choose Restart to start it",
	ServiceNotBack:   "The background service did not answer within %d s of the restart; see the log folder.",
	OpenLogs:         "Open log folder",
	OpenData:         "Open data folder",
	LAN:              "Allow LAN access",
	Autostart:        "Start at login",
	CheckUpdates:     "Check for updates",
	UpdateTo:         "Update to %s",
	UpdateAvailable:  "Version %s is available. Update from the tray menu.",
	UpdateUpToDate:   "You are already on the latest version (%s).",
	UpdateFailed:     "Update failed: %s",
	Restart:          "Restart",
	Quit:             "Quit",
	FirewallNotice:   "LAN access is on. Allow TCP port %d and UDP port %d (discovery) in your firewall so other machines can reach this host.",
	FirewallFailed:   "LAN access is on, but the firewall rules for TCP port %d and UDP port %d were not added: %s",
	RestartNoControl: "The running host was not started by this tray or the background service; restart it where it was started.",
	Error:            "n2n-nexus host: %s",
	AlreadyOpen:      "The n2n-nexus host tray is already running; use its icon in the tray.",
	AlreadyRunning:   "a host already runs for this data directory (PID %d), but it does not answer",
	PortUsed:         "port %d is used by another program%s",
	PortUsedByHost:   "port %d is used by another host, version %s%s",
	SettingsWrong:    "the settings file is wrong; correct it: %v",
	UpdateByHand:     "Version %s is available; upgrade manually",
	FirewallKept:     "LAN access is off, but the firewall rules for TCP port %d and UDP port %d were not removed: %s",
	NewProgramFails:  "The program %s cannot be started, so the running host was not restarted: %v",
}

var chinese = texts{
	Tooltip:          "n2n-nexus host",
	StatusRunning:    "运行中 · 版本 %s",
	StatusService:    "运行中 · 后台服务 · 版本 %s",
	StatusServe:      "运行中 · 前台运行（serve）· 版本 %s",
	StatusOtherTray:  "运行中 · 另一个托盘 · 版本 %s",
	StatusStopped:    "未运行",
	StoppedVersion:   "%s · 版本 %s",
	OnlineSessions:   "在线会话：%d",
	ServiceDown:      "后台服务无响应",
	HostGone:         "原来运行的 Host 已退出，点“重启”可重新启动",
	ServiceNotBack:   "重启后后台服务在 %d 秒内没有响应，请查看日志目录。",
	OpenLogs:         "打开日志目录",
	OpenData:         "打开数据目录",
	LAN:              "允许局域网访问",
	Autostart:        "登录后自启",
	CheckUpdates:     "检查更新",
	UpdateTo:         "更新到 %s",
	UpdateAvailable:  "发现新版本 %s，可在托盘菜单中更新。",
	UpdateUpToDate:   "当前已是最新版本（%s）。",
	UpdateFailed:     "更新失败：%s",
	Restart:          "重启",
	Quit:             "退出",
	FirewallNotice:   "已开启局域网访问。请在防火墙中放行 TCP 端口 %d 和 UDP 端口 %d（发现），其他机器才能连接本机。",
	FirewallFailed:   "已开启局域网访问，但没有添加 TCP 端口 %d 和 UDP 端口 %d 的防火墙规则：%s",
	RestartNoControl: "正在运行的 host 不是由托盘或后台服务启动的，请在启动它的地方重启。",
	Error:            "n2n-nexus host：%s",
	AlreadyOpen:      "n2n-nexus host 托盘已在运行，请使用托盘区里已有的图标。",
	AlreadyRunning:   "这个数据目录已有 Host 在运行（PID %d），但没有响应",
	PortUsed:         "端口 %d 被其他程序占用%s",
	PortUsedByHost:   "端口 %d 被另一个 Host 占用，版本 %s%s",
	SettingsWrong:    "设置文件有误，请改正：%v",
	UpdateByHand:     "有新版本 %s，需手动升级",
	FirewallKept:     "已关闭局域网访问，但没有删除 TCP 端口 %d 和 UDP 端口 %d 的防火墙规则：%s",
	NewProgramFails:  "无法启动程序 %s，正在运行的 host 没有重启：%v",
}

// SystemChinese reports whether the user's system language is Chinese.
func SystemChinese() bool { return systemChinese() }

// textsFor is the Chinese texts when zh, else the English ones.
func textsFor(zh bool) texts {
	if zh {
		return chinese
	}
	return english
}

// isChineseLocale reports whether a POSIX locale (zh_CN.UTF-8, zh_TW, zh) is Chinese.
func isChineseLocale(locale string) bool {
	return locale == "zh" || strings.HasPrefix(locale, "zh_") || strings.HasPrefix(locale, "zh-") || strings.HasPrefix(locale, "zh.")
}

// firstAppleLanguage is the first entry of `defaults read -g AppleLanguages`,
// which prints a list such as ( "zh-Hans-CN", "en-US" ) one entry per line.
func firstAppleLanguage(out string) string {
	for _, line := range strings.Split(out, "\n") {
		if v := strings.Trim(strings.TrimSpace(line), `",`); v != "" && v != "(" && v != ")" {
			return v
		}
	}
	return ""
}

// envLocale is the first set of LC_ALL, LC_MESSAGES and LANG.
func envLocale() string {
	for _, name := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(name); v != "" {
			return v
		}
	}
	return ""
}

// isChineseLangID reports whether a Windows LANGID is Chinese (primary language LANG_CHINESE, 0x04).
func isChineseLangID(id uint16) bool { return id&0x3ff == 0x04 }
