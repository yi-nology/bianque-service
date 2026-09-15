package credentials

import "strings"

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
