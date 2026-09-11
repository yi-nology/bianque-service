package credentials

import (
	"fmt"
	"strings"
)

// renderSSHHost 生成单个 OpenSSH Host 块（spec §5.1）。私钥/via 缺省时省略对应行。
func renderSSHHost(name string, f map[string]string, stagingDir string) (string, error) {
	address, user := strings.TrimSpace(f["address"]), strings.TrimSpace(f["username"])
	if address == "" || user == "" {
		return "", fmt.Errorf("实例 %s 缺 address/username", name)
	}
	port := f["port"]
	if port == "" {
		port = "22"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Host %s\n", name)
	fmt.Fprintf(&b, "  HostName %s\n  Port %s\n  User %s\n", address, port, user)
	if key := f["private_key"]; key != "" {
		fmt.Fprintf(&b, "  IdentityFile %s/keys/%s.pem\n  IdentitiesOnly yes\n", stagingDir, name)
	}
	b.WriteString("  StrictHostKeyChecking accept-new\n")
	if via := f["via"]; via != "" {
		fmt.Fprintf(&b, "  ProxyJump %s\n", via)
	}
	return b.String(), nil
}
