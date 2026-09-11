package credentials

import (
	"fmt"
	"io/fs"
	"strings"
	"sync"

	"embed"

	"gopkg.in/yaml.v3"
)

//go:embed all:defs
var DefsFS embed.FS

// Registry 凭证类型注册表（boot 装载、只读；v1 无热 reload——P3 随 pack 分发再做）。
type Registry struct {
	mu    sync.RWMutex
	types map[string]*CredentialType
}

// NewRegistry 读内嵌 defs/。
func NewRegistry() (*Registry, []error) {
	sub, err := fs.Sub(DefsFS, "defs")
	if err != nil {
		return nil, []error{err}
	}
	return NewRegistryFrom(sub)
}

// loadedDef 解析结果 + 来源文件（报错定位用）。
type loadedDef struct {
	ct   *CredentialType
	file string
}

// NewRegistryFrom 两轮加载：先全部解析（收集 ref 检查所需的名字全集），再逐个校验。
// 单类型失败收集进返回错误清单，不影响其他类型注册（spec §4.3 局部失败语义）。
func NewRegistryFrom(fsys fs.FS) (*Registry, []error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, []error{err}
	}
	var defs []loadedDef
	var errs []error
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".yaml") {
			continue
		}
		raw, err := fs.ReadFile(fsys, e.Name())
		if err != nil {
			errs = append(errs, err)
			continue
		}
		var ct CredentialType
		if err := yaml.Unmarshal(raw, &ct); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", e.Name(), err))
			continue
		}
		defs = append(defs, loadedDef{ct: &ct, file: e.Name()})
	}
	names := map[string]bool{}
	for _, d := range defs {
		names[d.ct.Metadata.Name] = true
	}
	renderers := map[string]bool{}
	for n := range builtinRenderers {
		renderers[n] = true
	}
	reg := &Registry{types: map[string]*CredentialType{}}
	for _, d := range defs {
		if vs := d.ct.Validate(names, renderers); len(vs) > 0 {
			for _, v := range vs {
				errs = append(errs, fmt.Errorf("%s: %s", d.file, v))
			}
			continue
		}
		reg.types[d.ct.Metadata.Name] = d.ct
	}
	return reg, errs
}

// Get 按名取类型。
func (r *Registry) Get(name string) (*CredentialType, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.types[name]
	return t, ok
}

// List 全部已注册类型（名字升序，控制台名册稳定展示）。
func (r *Registry) List() []*CredentialType {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*CredentialType, 0, len(r.types))
	for _, t := range r.types {
		out = append(out, t)
	}
	for i := 1; i < len(out); i++ { // 插入排序：类型个位数，简单稳定
		for j := i; j > 0 && out[j].Metadata.Name < out[j-1].Metadata.Name; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}
