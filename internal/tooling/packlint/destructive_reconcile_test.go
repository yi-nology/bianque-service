package packlint

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/service/common"
	"git.enjoye.top/enjoydream/bianque/tools/manifest"
)

// TestDestructiveToolsMatchManifest lint 静态快照 ↔ tools 注册注解事实源对账
// （批次二百六十三 工具权限标注审计轮）：DestructiveTools 里每个 server 经
// manifest.Tools 取注册快照（serverkit 惰性进程内注册，零子进程），readOnly=false
// 集合必须与 lint 快照逐名一致（双向）——新增破坏性工具未同步快照、或快照误收
// 只读工具，都会让最小权限规则失明，本测试即红。放 internal/tooling/packlint（架构扫描面外）
// 是因为 internal/service 的 requires 白名单不含 tools/manifest（policy 单向）。
func TestDestructiveToolsMatchManifest(t *testing.T) {
	for srv, snapshot := range common.DestructiveTools {
		tools := manifest.Tools(srv)
		if len(tools) == 0 {
			t.Errorf("%s: manifest 注册面为空（catalog server 名漂移？）", srv)
			continue
		}
		live := map[string]bool{}
		for _, tm := range tools {
			if !tm.ReadOnly {
				live[tm.Name] = true
			}
		}
		for name := range snapshot {
			if !live[name] {
				t.Errorf("%s.%s: lint 快照在册但注册注解非破坏性（已改只读或已改名——同步快照）", srv, name)
			}
		}
		for name := range live {
			if !snapshot[name] {
				t.Errorf("%s.%s: 注册注解为破坏性但 lint 快照缺号（最小权限规则盲区——同步快照）", srv, name)
			}
		}
	}
}
