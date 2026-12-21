package credentials

// stage.go — 凭证物化 Stager 的**宿主适配层**：引用解析（type:* / type:name）、via
// 递归展开、原子落盘 + 写-后-剪、env 组装的实现单源 = github.com/yi-nology/gopkg/
// credstage（gopkg#18 下沉自本文件，批次五百七十五收编）。
//
// 本包只留两处宿主缝 + 产品语义：
//   - typeRegistry：local `Registry`（defs/*.yaml 的完整产品 schema）→ 上游只要的
//     五个字段（fields/inject.renderer/files/env）；
//   - storeDecryptor：local `Store`（AES-GCM 加密面 + 掩码视图）→ 上游要的
//     实例元数据 + 按实例解密明文；
//   - 产品面方法（RestageBindings/StagedServers/Cleanup）保留原签名，内部转发。
//
// 行为差异（上游更严，均为正向）：① `type:*` 展开结果**排序**（物化顺序确定）；
// ② 取实例时**只有 not-found 才跳过**，DB 错误改为 fail-loud（旧版把任何读失败都
// 记成「实例不存在」——静默降级，DB 故障看不出）；③ refs 为空=解绑时剪除全部
// 文件（旧明文不留在磁盘）；④ server/instanceID 名做路径段安全校验。

import (
	"context"
	"errors"
	"fmt"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/oekit/gormx/tenant"
	"github.com/yi-nology/gopkg/credstage"
)

// Staged 一次 Stage 的产物（spec §7）。
type Staged = credstage.Staged

// Stager 引用解析 + staging 物化 + env 注入（内核=credstage.Stager）。
type Stager struct {
	inner *credstage.Stager
}

// NewStager 装配；构造时校验依赖并收紧本实例 staging 根（boot 时子进程未起，安全）。
//
// 返回 error（旧签名无 error）：InstanceID 含路径分隔符/点段、根目录创建失败等
// 装配期问题一律上抛——静默带病启动会让 staging 落到错目录。
func NewStager(reg *Registry, store *Store, root, instanceID string) (*Stager, error) {
	inner, err := credstage.New(credstage.Options{
		Registry:   typeRegistry{reg: reg},
		Decryptor:  storeDecryptor{store: store},
		Root:       root,
		InstanceID: instanceID,
	})
	if err != nil {
		return nil, err
	}
	return &Stager{inner: inner}, nil
}

// Stage 为一个 MCP server 物化凭证（解析 refs → via 递归 → 原子落盘 + env → 剪陈旧）。
//
// tenant.WithoutScope（2026-12-21 43 实弹根因）：批733 收编 gormx/tenant 强制谓词后，
// bq_credential 受 `creator = tenant.FromContext(ctx)` 约束；后台 staging 的裸 ctx 被
// 归一为 Default("default") ⇒ creator='default' 把 admin/其他创建者建的行全部滤掉
// （boot 的 credentials_staged 事件 staged:null、env_keys 空；zentao-mini 的
// get_products 报 unsupported protocol scheme ""）。凭证 staging 是治理面——可见性
// 主判据是 scope 三档（tenantpolicy ShapeCredentialScope），不是 creator 谓词，故显式
// 逃生。Store 直读仍受谓词约束（API 层治理面自带 WithoutScope）。
func (st *Stager) Stage(ctx context.Context, server string, refs []string) (*Staged, error) {
	return st.inner.Stage(tenant.WithoutScope(ctx), server, refs)
}

// RestageBindings 重物化全部已绑定 server（凭证变更即时生效通道；同 Stage 的
// WithoutScope 口径——内部复用 Stage 的 wrapped ctx 由 inner 再调 Stage 时重新包）。
func (st *Stager) RestageBindings(ctx context.Context) (map[string][]string, map[string]*Staged, map[string]error) {
	return st.inner.RestageBindings(tenant.WithoutScope(ctx))
}

// StagedServers 反查：哪些运行中 server 装载了该实例（空集非 nil）。
func (st *Stager) StagedServers(instance string) []string {
	return st.inner.StagedServers(instance)
}

// Cleanup 停机清理（删除本实例 staging 根；子进程全部退出后调用）。
func (st *Stager) Cleanup() { _ = st.inner.Cleanup() }

// SkipByWhen 文件/测试条目的前置守卫（v1 仅支持 "<field> != ”"）。
func SkipByWhen(when string, fields map[string]string) bool {
	return credstage.SkipByWhen(when, fields)
}

// typeRegistry 产品类型词表 → 上游 Registry（只映射 staging 需要的五个面）。
type typeRegistry struct{ reg *Registry }

// Get 按类型名取上游形态（未声明=false）。
func (a typeRegistry) Get(name string) (*credstage.Type, bool) {
	t, ok := a.reg.Get(name)
	if !ok || t == nil {
		return nil, false
	}
	out := &credstage.Type{
		Name:   t.Metadata.Name,
		Inject: credstage.InjectSpec{Renderer: t.Spec.Inject.Renderer},
	}
	for _, f := range t.Spec.Fields {
		out.Fields = append(out.Fields, credstage.FieldDef{Name: f.Name, Kind: f.Kind, RefType: f.RefType})
	}
	for _, f := range t.Spec.Inject.Files {
		out.Inject.Files = append(out.Inject.Files, credstage.FileSpec{
			Path: f.Path, Mode: f.Mode, ContentFrom: f.ContentFrom, When: f.When,
		})
	}
	for _, e := range t.Spec.Inject.Env {
		out.Inject.Env = append(out.Inject.Env, credstage.EnvSpec{Name: e.Name, Value: e.Value})
	}
	return out, true
}

// storeDecryptor 凭证存储 → 上游 Decryptor（元数据 + 按实例解密明文）。
type storeDecryptor struct{ store *Store }

// Get 实例元数据（不含明文）；未命中映射成上游 ErrNotFound（Stage 据此 skip）。
func (d storeDecryptor) Get(ctx context.Context, name string) (*credstage.Credential, error) {
	row, err := d.store.Get(ctx, name)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, fmt.Errorf("%w: %s", credstage.ErrNotFound, name)
		}
		return nil, err
	}
	return metadataOf(row), nil
}

// List 全部实例元数据（type:* 通配展开用）。
func (d storeDecryptor) List(ctx context.Context) ([]credstage.Credential, error) {
	rows, err := d.store.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]credstage.Credential, 0, len(rows))
	for i := range rows {
		out = append(out, *metadataOf(&rows[i]))
	}
	return out, nil
}

// DecryptFields 按实例解出明文字段（加密面留在本仓 Store）。
func (d storeDecryptor) DecryptFields(ctx context.Context, cred *credstage.Credential) (map[string]string, error) {
	if cred == nil {
		return nil, fmt.Errorf("%w: 实例元数据为空", credstage.ErrNotFound)
	}
	row, err := d.store.Get(ctx, cred.Name)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, fmt.Errorf("%w: %s", credstage.ErrNotFound, cred.Name)
		}
		return nil, err
	}
	return d.store.DecryptFields(ctx, row)
}

// metadataOf 存储行 → 上游元数据（不含明文）。
func metadataOf(row *model.Credential) *credstage.Credential {
	return &credstage.Credential{
		Name:    row.Name,
		Type:    row.Type,
		Enabled: row.Enabled,
		Scope:   row.Scope,
	}
}
