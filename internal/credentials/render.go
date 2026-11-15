package credentials

import (
	"github.com/yi-nology/gopkg/credstage"
)

// builtinRenderers 内建渲染器注册表（类型 YAML 以名字引用）：实现单源 =
// gopkg/credstage（批次五百七十五收编）。本表只保留**名字面**——schema 校验
// （Validate 的 renderers 参数）与文档需要「有哪些内建渲染器」，实现不在此重复。
var builtinRenderers = map[string]RenderFunc{
	credstage.RendererSSHHost:         credstage.RenderSSHHost,
	credstage.RendererDatasourcesYAML: credstage.RenderDatasourcesYAML,
}

// Interpolate 占位符插值（实现单源 credstage.Interpolate）：${name}/${staging_dir}
// 与任意 ${<字段名>}。
func Interpolate(tpl, name string, fields map[string]string, stagingDir string) string {
	return credstage.Interpolate(tpl, name, fields, stagingDir)
}

// KubeconfigServer 提取 kubeconfig YAML 的 API server 地址（实现单源
// credstage.KubeconfigServer：current-context 指向的 cluster 优先，回退首个；
// 解析失败返回 ""）。
func KubeconfigServer(kubeconfigYAML string) string {
	return credstage.KubeconfigServer(kubeconfigYAML)
}
