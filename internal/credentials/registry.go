package credentials

import (
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

//go:embed all:defs
var DefsFS embed.FS

// Registry 凭证类型注册表：内建类型（defs/，boot 固定）+ pack 分发类型（<pack>/credentials/*.yaml，
// P3 随 experts reload 热替换）。Get/List 读合并视图；ReloadPacks 原子换 pack 面。
type Registry struct {
	mu        sync.RWMutex
	builtin   map[string]*CredentialType
	pack      map[string]*CredentialType
	packTypes map[string][]string // 包名 → 该包分发的类型名（插件总览归属；reload 维护）
}

// NewRegistry 读内嵌 defs/。
func NewRegistry() (*Registry, []error) {
	sub, err := fs.Sub(DefsFS, "defs")
	if err != nil {
		return nil, []error{err}
	}
	builtin, errs := parseDir(sub)
	reg := &Registry{builtin: map[string]*CredentialType{}, pack: map[string]*CredentialType{}}
	renderers := renderersNames()
	for _, d := range builtin {
		if vs := d.ct.Validate(nil, renderers); len(vs) > 0 {
			for _, v := range vs {
				errs = append(errs, fmt.Errorf("%s: %s", d.file, v))
			}
			continue
		}
		reg.builtin[d.ct.Metadata.Name] = d.ct
	}
	return reg, errs
}

// loadedDef 解析结果 + 来源（报错定位与跨包冲突判定用）。
type loadedDef struct {
	ct       *CredentialType
	file     string // 来源描述（包名/文件名）
	packName string
}

// parseDir 扁平目录解析（内嵌 defs 用）。
func parseDir(fsys fs.FS) ([]loadedDef, []error) {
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
	return defs, errs
}

// parseSubDir 子目录解析（<pack>/credentials/ 用；目录不存在=零值非错误）。
func parseSubDir(root fs.FS, dir string) ([]loadedDef, []error) {
	entries, err := fs.ReadDir(root, dir)
	if err != nil {
		return nil, nil
	}
	var defs []loadedDef
	var errs []error
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".yaml") {
			continue
		}
		raw, err := fs.ReadFile(root, path.Join(dir, e.Name()))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		var ct CredentialType
		if err := yaml.Unmarshal(raw, &ct); err != nil {
			errs = append(errs, fmt.Errorf("%s/%s: %w", dir, e.Name(), err))
			continue
		}
		defs = append(defs, loadedDef{ct: &ct, file: dir + "/" + e.Name()})
	}
	return defs, errs
}

func renderersNames() map[string]bool {
	out := map[string]bool{}
	for n := range builtinRenderers {
		out[n] = true
	}
	return out
}

// ReloadPacks 重扫 experts 根下各包 credentials/ 目录（P3 随包分发）并原子热替换 pack 面。
// 规则：与内建同名 → 拒绝覆盖（注入引擎安全面不随包变更）；跨包同名 → 字典序首个包生效；
// 校验失败单类型跳过不拖垮其他。返回人类可读 warnings（并入 reload 警告清单）。
func (r *Registry) ReloadPacks(expertsDir string) []string {
	root := os.DirFS(expertsDir)
	packEntries, err := fs.ReadDir(root, ".")
	if err != nil {
		return []string{"凭证 pack 类型扫描失败: " + err.Error()}
	}
	var packOrder []string
	for _, e := range packEntries {
		if e.IsDir() {
			packOrder = append(packOrder, e.Name())
		}
	}
	sort.Strings(packOrder)

	candidates := map[string]loadedDef{} // 类型名 → 生效来源
	var warns []string
	for _, packName := range packOrder {
		defs, errs := parseSubDir(root, path.Join(packName, "credentials"))
		for _, e := range errs {
			warns = append(warns, e.Error())
		}
		for _, d := range defs {
			d.packName = packName
			if _, clash := r.snapshotBuiltin()[d.ct.Metadata.Name]; clash {
				warns = append(warns, fmt.Sprintf("凭证类型 %s（%s）与内建同名，拒绝覆盖", d.ct.Metadata.Name, d.file))
				continue
			}
			if prev, dup := candidates[d.ct.Metadata.Name]; dup {
				warns = append(warns, fmt.Sprintf("凭证类型 %s 跨包同名：%s（包 %s）生效，%s 被忽略",
					d.ct.Metadata.Name, prev.file, prev.packName, d.file))
				continue
			}
			candidates[d.ct.Metadata.Name] = d
		}
	}
	// 两轮校验（ref 引用全集=内建+pack 候选），失败单类型剔除
	names := map[string]bool{}
	for n := range r.snapshotBuiltin() {
		names[n] = true
	}
	for n := range candidates {
		names[n] = true
	}
	final := map[string]*CredentialType{}
	for n, d := range candidates {
		if vs := d.ct.Validate(names, renderersNames()); len(vs) > 0 {
			for _, v := range vs {
				warns = append(warns, v)
			}
			continue
		}
		final[n] = d.ct
	}
	packTypes := map[string][]string{}
	for n, d := range candidates {
		if _, ok := final[n]; ok {
			packTypes[d.packName] = append(packTypes[d.packName], n)
		}
	}
	r.mu.Lock()
	r.pack = final
	r.packTypes = packTypes
	r.mu.Unlock()
	return warns
}

// PackTypes 包名 → 该包分发的凭证类型名（拷贝；未分发返回空表）。
func (r *Registry) PackTypes() map[string][]string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[string][]string, len(r.packTypes))
	for p, ts := range r.packTypes {
		out[p] = append([]string(nil), ts...)
	}
	return out
}

// NewRegistryFrom 两轮加载：先全部解析（收集 ref 检查所需的名字全集），再逐个校验。
// 单类型失败收集进返回错误清单，不影响其他类型注册（spec §4.3 局部失败语义）。
// 仅供测试构造「纯 pack 面」注册表——运行时走 NewRegistry + ReloadPacks。
func NewRegistryFrom(fsys fs.FS) (*Registry, []error) {
	defs, errs := parseDir(fsys)
	names := map[string]bool{}
	for _, d := range defs {
		names[d.ct.Metadata.Name] = true
	}
	reg := &Registry{builtin: map[string]*CredentialType{}, pack: map[string]*CredentialType{}}
	renderers := renderersNames()
	for _, d := range defs {
		if vs := d.ct.Validate(names, renderers); len(vs) > 0 {
			for _, v := range vs {
				errs = append(errs, fmt.Errorf("%s: %s", d.file, v))
			}
			continue
		}
		reg.pack[d.ct.Metadata.Name] = d.ct
	}
	return reg, errs
}

// Get 按名取类型（合并视图：pack 优先级仅在内建未命中时生效——内建不可被覆盖）。
func (r *Registry) Get(name string) (*CredentialType, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if t, ok := r.builtin[name]; ok {
		return t, true
	}
	t, ok := r.pack[name]
	return t, ok
}

// List 全部已注册类型（名字升序，控制台名册稳定展示）。
func (r *Registry) List() []*CredentialType {
	merged := r.snapshotBuiltin()
	r.mu.RLock()
	defer r.mu.RUnlock()
	for n, t := range r.pack {
		merged[n] = t
	}
	out := make([]*CredentialType, 0, len(merged))
	for _, t := range merged {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Metadata.Name < out[j].Metadata.Name })
	return out
}

// snapshotBuiltin 内建面拷贝（ReloadPacks 校验阶段无锁读用；启动后内建面不变）。
func (r *Registry) snapshotBuiltin() map[string]*CredentialType {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[string]*CredentialType, len(r.builtin))
	for n, t := range r.builtin {
		out[n] = t
	}
	return out
}
