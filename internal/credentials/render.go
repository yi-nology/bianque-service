package credentials

import (
	"strings"

	"gopkg.in/yaml.v3"
)

// builtinRenderers 内建渲染器注册表（类型 YAML 以名字引用；新增内建类型在此挂）。
// YAML 只声明「什么」，渲染器实现「怎么」——受控注入面的关键收窄（spec §4.2）。
var builtinRenderers = map[string]RenderFunc{
	"ssh-host":         renderSSHHost,
	"datasources-yaml": renderDatasourcesYAML,
}

// Interpolate 占位符插值：${name}/${staging_dir} 与任意 ${<字段名>}（svc 层测试插值同样使用）。
func Interpolate(tpl, name string, fields map[string]string, stagingDir string) string {
	pairs := []string{"${name}", name, "${staging_dir}", stagingDir}
	for k, v := range fields {
		pairs = append(pairs, "${"+k+"}", v)
	}
	return strings.NewReplacer(pairs...).Replace(tpl)
}

// KubeconfigServer 提取 kubeconfig YAML 的 API server 地址（current-context 指向的
// cluster 优先，回退首个 cluster；含 scheme）。凭证 HTTP 探测的 ${kubeconfig_server}
// 插值源——解析失败返回 ""。
func KubeconfigServer(kubeconfigYAML string) string {
	var cfg struct {
		CurrentContext string `yaml:"current-context"`
		Contexts       []struct {
			Name    string `yaml:"name"`
			Context struct {
				Cluster string `yaml:"cluster"`
			} `yaml:"context"`
		} `yaml:"contexts"`
		Clusters []struct {
			Name    string `yaml:"name"`
			Cluster struct {
				Server string `yaml:"server"`
			} `yaml:"cluster"`
		} `yaml:"clusters"`
	}
	if err := yaml.Unmarshal([]byte(kubeconfigYAML), &cfg); err != nil {
		return ""
	}
	want := cfg.CurrentContext
	var server string
	for _, c := range cfg.Clusters {
		if server == "" {
			server = c.Cluster.Server // 回退：首个 cluster
		}
		clusterOf := func(name string) string {
			for _, x := range cfg.Contexts {
				if x.Name == name {
					return x.Context.Cluster
				}
			}
			return ""
		}
		target := clusterOf(want)
		if target == "" {
			if len(cfg.Clusters) > 0 {
				target = cfg.Clusters[0].Name
			}
		}
		if c.Name == target {
			return c.Cluster.Server
		}
	}
	return server
}
