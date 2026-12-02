// 运行时后端构造（M3-B1）：按部署形态选 containerbackend 实现（§5A.5）。
//   - docker：本地/单机形态（宿主 Docker socket 或显式端点）；
//   - k8s-job：集群原生形态（Pod/Job + ServiceAccount 最小权，不碰宿主 Docker socket）。
//
// 挂载缺省全拒（上游 MountPolicy 零值 fail-closed）——沙箱不挂宿主目录；私有工作区
// 在容器内自建。需要挂载时必须显式装配白名单（B2 起按 runbook 决策）。
package sandbox

import (
	"fmt"

	"github.com/yi-nology/goagent-runtime/containerbackend"
)

// newRuntimeBackend 按 Config.Backend 构造上游会话后端。
func newRuntimeBackend(cfg Config) (containerbackend.SessionBackend, error) {
	switch cfg.Backend {
	case "", DefaultBackend:
		opts := []containerbackend.DockerOption{}
		if cfg.DockerEndpoint != "" {
			opts = append(opts, containerbackend.WithEndpoint(cfg.DockerEndpoint))
		}
		if cfg.TTL > 0 {
			opts = append(opts, containerbackend.WithDockerSessionTTL(cfg.TTL))
		}
		return containerbackend.NewDocker(opts...), nil
	case BackendK8sJob:
		opts := []containerbackend.K8sJobOption{}
		if cfg.K8sNamespace != "" {
			opts = append(opts, containerbackend.WithK8sNamespace(cfg.K8sNamespace))
		}
		if cfg.K8sServiceAccount != "" {
			opts = append(opts, containerbackend.WithK8sServiceAccount(cfg.K8sServiceAccount))
		}
		return containerbackend.NewK8sJob(opts...), nil
	default:
		return nil, fmt.Errorf("%w: backend=%q（docker|k8s-job）", ErrInvalidConfig, cfg.Backend)
	}
}
