// hub_export.go 单元测试（批598 A 段）：服务面导出层的三个动作——
// CatalogFromBundle / FetchHubBundle（本地路径透传）/ PreparePackFromHub。
// 假 hub=临时目录（packs/demo-pack + index.json），不触网不 clone。
package markettool

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeFakeHub 造一个最小 hub：一个包（pack.yaml + skills/a.md）+ 根 index.json。
func writeFakeHub(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	packDir := filepath.Join(root, "packs", "demo-pack")
	if err := os.MkdirAll(filepath.Join(packDir, "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := "api_version: 1\nname: demo-pack\nversion: 1.0.0\ndescription: 演示包\n"
	if err := os.WriteFile(filepath.Join(packDir, "pack.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packDir, "skills", "a.md"), []byte("# a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	index := `{"generated_at":"2026-11-18","tool":"bq-markettool index-gen","packs":[` +
		`{"name":"demo-pack","version":"1.0.0","api_version":1,"description":"演示包",` +
		`"path":"packs/demo-pack","experts":[],"skills":1,"changes":0,"chain":false}]}`
	if err := os.WriteFile(filepath.Join(root, "index.json"), []byte(index), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestCatalogFromBundleMapsEntries(t *testing.T) {
	hub := writeFakeHub(t)
	entries, err := CatalogFromBundle(hub)
	if err != nil {
		t.Fatalf("catalog: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("应 1 个包: %+v", entries)
	}
	e := entries[0]
	if e.Name != "demo-pack" || e.Version != "1.0.0" || e.APIVersion != 1 ||
		e.Description != "演示包" || e.Path != "packs/demo-pack" || e.Skills != 1 ||
		e.Changes != 0 || e.Chain {
		t.Fatalf("字段映射错误: %+v", e)
	}
	if e.Experts == nil { // 恒非 nil（JSON 面不给 null）
		t.Fatal("experts 应为空切片而非 nil")
	}
}

func TestCatalogFromBundleMissingIndexIsDiscernible(t *testing.T) {
	_, err := CatalogFromBundle(t.TempDir())
	if !errors.Is(err, ErrHubIndexUnavailable) {
		t.Fatalf("缺失索引应判别为 ErrHubIndexUnavailable: %v", err)
	}
	if !strings.Contains(err.Error(), "hub 索引不可用") {
		t.Fatalf("文案应面向人: %v", err)
	}
}

func TestFetchHubBundleLocalPathPassthrough(t *testing.T) {
	hub := writeFakeHub(t)
	dir, cleanup, err := FetchHubBundle(hub, "")
	if err != nil {
		t.Fatalf("本地路径应透传不 clone: %v", err)
	}
	if dir != hub {
		t.Fatalf("透传应返回原目录: got %s want %s", dir, hub)
	}
	cleanup() // no-op，不得删掉调用方目录
	if _, serr := os.Stat(hub); serr != nil {
		t.Fatalf("透传目录不应被清理: %v", serr)
	}
}

func TestPreparePackFromHubStagesPackWithProvenance(t *testing.T) {
	hub := writeFakeHub(t)
	staging, cleanup, err := PreparePackFromHub(hub, "", "demo-pack")
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	defer cleanup()
	if _, serr := os.Stat(filepath.Join(staging, "pack.yaml")); serr != nil {
		t.Fatalf("staging 顶层应有 pack.yaml: %v", serr)
	}
	raw, rerr := os.ReadFile(filepath.Join(staging, "provenance.json"))
	if rerr != nil {
		t.Fatalf("staging 应带 provenance.json: %v", rerr)
	}
	var prov map[string]string
	if jerr := json.Unmarshal(raw, &prov); jerr != nil {
		t.Fatalf("provenance 解析: %v", jerr)
	}
	if prov["base_url"] != hub || prov["pack"] != "demo-pack" || prov["pack_version"] != "1.0.0" {
		t.Fatalf("provenance 落账错误: %v", prov)
	}
	cleanup()
	if _, serr := os.Stat(staging); !os.IsNotExist(serr) {
		t.Fatalf("cleanup 应清掉 staging: %v", serr)
	}
}

func TestPreparePackFromHubUnknownPackIsDiscernible(t *testing.T) {
	hub := writeFakeHub(t)
	_, _, err := PreparePackFromHub(hub, "", "no-such-pack")
	if !errors.Is(err, ErrPackNotFound) {
		t.Fatalf("查不到包应判别为 ErrPackNotFound: %v", err)
	}
	if !strings.Contains(err.Error(), "hub 索引无此包") {
		t.Fatalf("文案应面向人: %v", err)
	}
}

func TestPreparePackFromHubRejectsIndexPathEscape(t *testing.T) {
	hub := writeFakeHub(t)
	// 篡改索引：path 指向 bundle 外——取件点不得被索引数据带出 bundle。
	bad := `{"generated_at":"x","tool":"t","packs":[{"name":"evil","version":"1","api_version":1,"path":"../../outside","experts":[],"skills":0,"changes":0}]}`
	if err := os.WriteFile(filepath.Join(hub, "index.json"), []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, err := PreparePackFromHub(hub, "", "evil")
	if err == nil || !strings.Contains(err.Error(), "索引路径非法") {
		t.Fatalf("越界 path 应被拦: %v", err)
	}
}
