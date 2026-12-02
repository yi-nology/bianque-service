// 沙箱配置（M3-B，spec §5.2/§5A.5）：per-run 驻留沙箱。
//
// **缺省硬关**（与 console.terminal/McpServer 同纪律）：关闭时产线零变化，所有执行
// 走既有路径；启用必须显式给 image（离线环境需预热到私有 registry/本地镜像，43
// 现状禁公网拉取）。backend 按部署形态选：本地/单机=docker，k8s=集群原生 Pod/Job。
package conf

import "time"

// SandboxConfig 沙箱节（yaml: sandbox）。
type SandboxConfig struct {
	Enabled bool   `yaml:"enabled"`
	Backend string `yaml:"backend"` // docker | k8s-job（空=docker）
	// Image 启用态必填（带 digest 的引用原样携带）。
	Image string `yaml:"image"`
	// WorkDir 驻留环境缺省工作目录（空=镜像缺省）。
	WorkDir string `yaml:"work_dir"`
	// TTL 泄漏兜底（缺省 3600s、下限 60s；逐调用墙钟预算另轴）。
	TTL Duration `yaml:"ttl"`
	// DockerEndpoint 空=宿主缺省 socket；unix:///path 或 http://host:port。
	DockerEndpoint string `yaml:"docker_endpoint"`
	// K8sNamespace/K8sServiceAccount 集群原生形态（RBAC 由集群侧预先准备）。
	K8sNamespace      string `yaml:"k8s_namespace"`
	K8sServiceAccount string `yaml:"k8s_service_account"`
}

// applySandboxDefaults 缺省后端与 TTL（启用与否都归一，便于 /health 展示）。
func (c *SandboxConfig) applySandboxDefaults() {
	if c.Backend == "" {
		c.Backend = "docker"
	}
	if c.TTL == 0 {
		c.TTL = Duration(3600 * time.Second)
	}
}
