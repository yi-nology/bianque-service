// ls -la 输出解析（批次四百五十五，工作区面）。
//
// ⭐ 为什么不复用 securityx 的 ParseLSLong：它在 tools/servers/securityx/parsers 下
// （service→tools 是**反向链**，门禁看不见的隐性债），且返回 securityx 专用的
// `*KV` 键值袋。本域要的是**结构化条目**（前端直接渲染），故自解析。
//
// ⭐ 切分口径：前 8 个字段是固定部分（权限/链接数/属主/属组/大小/日期×3），
// **其余整段是文件名**（可能含空格）——不能用 strings.Fields 整体切（那会把
// "my file.txt" 切成两半）。
package workspace

import (
	"strings"
)

// parseLSLong 解析 `ls -la` 输出为条目列表。
//
// basePath 用于拼出条目的绝对路径；行首 "total N" 汇总行跳过。
func parseLSLong(output, basePath string) []Entry {
	var out []Entry
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimRight(raw, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		if strings.HasPrefix(line, "total ") {
			continue
		}
		fields, name := splitLSFields(line)
		if len(fields) < 8 || name == "" {
			continue
		}
		perms := fields[0]
		if perms == "" || !strings.ContainsRune("d-lbcps", rune(perms[0])) {
			continue
		}
		e := Entry{
			Name:       name,
			Path:       joinRemotePath(basePath, name),
			Type:       lsTypeOf(perms),
			Size:       atoiSafe(fields[4]),
			Mode:       perms,
			Owner:      fields[2],
			Group:      fields[3],
			ModifiedAt: strings.Join(fields[5:8], " "),
			Hidden:     strings.HasPrefix(name, "."),
		}
		out = append(out, e)
	}
	return out
}

// splitLSFields 切出前 8 个空白分隔字段 + 余下整段（文件名，可含空格）。
func splitLSFields(line string) ([]string, string) {
	var fields []string
	i, n := 0, len(line)
	for f := 0; f < 8; f++ {
		for i < n && line[i] == ' ' {
			i++
		}
		if i >= n {
			return fields, ""
		}
		j := i
		for j < n && line[j] != ' ' {
			j++
		}
		fields = append(fields, line[i:j])
		i = j
	}
	for i < n && line[i] == ' ' {
		i++
	}
	return fields, line[i:]
}

// lsTypeOf 由权限位首字符判类型。
func lsTypeOf(perms string) string {
	if perms == "" {
		return "other"
	}
	switch perms[0] {
	case 'd':
		return "dir"
	case 'l':
		return "link"
	case '-':
		return "file"
	default:
		return "other"
	}
}

// joinRemotePath 拼远端绝对路径。
func joinRemotePath(base, name string) string {
	if base == "" || base == "/" {
		return "/" + name
	}
	return strings.TrimRight(base, "/") + "/" + name
}
