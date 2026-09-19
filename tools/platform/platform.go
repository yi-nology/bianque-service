// Package platform 移植自 ask-ops：/etc/os-release 解析、包族判定与系统类型判定。
// 真相源：ask-ops/tools.py:20-57（_RPM_IDS/_DEBIAN_IDS/_FAMILY_LIKE_HINTS/_parse_platform）、
// ask-ops/common.py:376-382（_detect_system_type）；Go 侧在真相源集合之上扩充多发行版
// （SUSE 系、云厂商 Linux、Amazon Linux、NeoKylin、Kali 等），为超集。
package platform

import "strings"

// rpmIDs 已知 RPM 系发行版 ID → 包族（os-release 的 ID 统一小写后匹配）；族兜底走 ID_LIKE 子串。
var rpmIDs = map[string]bool{
	"centos": true, "rhel": true, "kylin": true, "openeuler": true, "anolis": true, "anolisos": true,
	"rocky": true, "almalinux": true, "fedora": true, "ol": true, "euleros": true,
	"suse": true, "opensuse": true, "fusionos": true, "cos": true,
	// 扩充：SUSE 系 / 云厂商 / 京东·华为·亚马逊 / 中标麒麟
	"sles": true, "opensuse-leap": true, "opensuse-tumbleweed": true,
	"alinux": true, "tlinux": true, "opencloudos": true, "amzn": true, "hce": true,
	"neokylin": true,
}

// debianIDs 已知 Debian 系发行版 ID。
var debianIDs = map[string]bool{
	"ubuntu": true, "debian": true, "uos": true, "deepin": true, "openkylin": true,
	"kali": true, "linuxmint": true, "raspbian": true,
}

// familyLikeHints ID_LIKE 子串兜底判族提示词。
var familyLikeHints = []string{"rhel", "fedora", "suse", "centos", "debian"}

// Profile /etc/os-release（KEY=VALUE）解析出的结构化平台画像
// （多发行版支持：bianque 平台适配矩阵的机器可读源；JSON 键与 Python 端 dict 键对齐）。
type Profile struct {
	DistroID   string `json:"distro_id"`
	IDLike     string `json:"id_like"`
	PrettyName string `json:"pretty_name"`
	Version    string `json:"version"`
	Variant    string `json:"variant"`
	Family     string `json:"family"`
}

// ParseOSRelease 解析 os-release 文本为平台画像，family ∈ rpm|debian|unknown
// ——未知发行版按 ID_LIKE 兜底判族，供按族选包管理/防火墙命令。
// 字段集只有 ID/ID_LIKE/PRETTY_NAME/VERSION_ID/VARIANT；值 strip 单双引号；
// 注释行/无等号行跳过；输入为空或解析不出任何字段返回 nil。
// family 判定顺序：DEBIAN_IDS → ID_LIKE 含 debian → RPM_IDS → ID_LIKE 含 hints → unknown。
func ParseOSRelease(text string) *Profile {
	fields := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, found := strings.Cut(line, "=")
		if !found {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		v = strings.Trim(v, `"`)
		v = strings.Trim(v, `'`)
		switch k {
		case "ID", "ID_LIKE", "PRETTY_NAME", "VERSION_ID", "VARIANT":
			fields[k] = v
		}
	}
	if len(fields) == 0 {
		return nil
	}
	distroID := strings.ToLower(fields["ID"])
	idLike := fields["ID_LIKE"]
	idLikeL := strings.ToLower(idLike)
	var family string
	switch {
	case debianIDs[distroID] || strings.Contains(idLikeL, "debian"):
		family = "debian"
	case rpmIDs[distroID] || containsAny(idLikeL, familyLikeHints):
		family = "rpm"
	default:
		family = "unknown"
	}
	return &Profile{
		DistroID:   distroID,
		IDLike:     idLike,
		PrettyName: fields["PRETTY_NAME"],
		Version:    fields["VERSION_ID"],
		Variant:    fields["VARIANT"],
		Family:     family,
	}
}

func containsAny(s string, hints []string) bool {
	for _, h := range hints {
		if strings.Contains(s, h) {
			return true
		}
	}
	return false
}

// DetectSystemType 从版本描述文本判系统类型：server/服务器 → "server"、desktop/桌面 → "desktop"、否则 "unknown"。
func DetectSystemType(osVersion string) string {
	low := strings.ToLower(osVersion)
	if strings.Contains(low, "server") || strings.Contains(low, "服务器") {
		return "server"
	}
	if strings.Contains(low, "desktop") || strings.Contains(low, "桌面") {
		return "desktop"
	}
	return "unknown"
}
