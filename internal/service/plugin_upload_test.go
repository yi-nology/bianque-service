package service

// plugin_upload 单元测试（批次一百四十，G1）：zip 直传安装/升级复用原子管线、
// 超限与空体拒绝、临时 zip 清扫。
//
// 注意 pluginFixture 借自 plugin_svc_test.go；upload 通道与路径通道共用 Install/
// Upgrade，回滚/接管语义不在此重测（见 plugin_svc_test）。

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPluginInstallUpload(t *testing.T) {
	svc, root, calls := pluginFixture(t)
	src := mkBundle(t, t.TempDir(), "demo")
	zipPath := filepath.Join(t.TempDir(), "bundle.zip")
	if err := makeZip(zipPath, src); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	// operator 用 "tester"：repoGetPlugin 助手回填 UpdatedBy 硬编码 tester（见其注释性）。
	if _, err := svc.InstallUpload(context.Background(), bytes.NewReader(raw), int64(len(raw)), "tester"); err != nil {
		t.Fatalf("upload install: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "demo")); err != nil {
		t.Fatal("包目录未激活")
	}
	if row, err := repoGetPlugin(t, svc, "demo"); err != nil || row.Source != "market" || row.UpdatedBy != "tester" {
		t.Fatalf("登记错误: %+v %v", row, err)
	}
	if len(*calls) != 1 {
		t.Fatalf("应触发一次 reload: %v", *calls)
	}
	// 本通道临时 zip 清扫（defer cleanup 生效）。注：嵌套 zip 走 stagePack 展开后
	// rename 子目录、空 bundle-<ts> 父目录残留=存量行为（plugin_svc 在途面，挂账
	// 待其收口后治），此处只断言 upload-* 不残留。
	if entries, _ := os.ReadDir(filepath.Join(root, "_staging")); len(entries) > 0 {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "upload-") {
				t.Fatalf("upload 临时 zip 残留: %v", entries)
			}
		}
	}
}

func TestPluginUpgradeUpload(t *testing.T) {
	svc, _, _ := pluginFixture(t)
	src := mkBundle(t, t.TempDir(), "demo")
	zipPath := filepath.Join(t.TempDir(), "bundle.zip")
	if err := makeZip(zipPath, src); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	// 未登记先升级=报错（Upgrade 既有口径，通道不放大语义）。
	if _, err := svc.UpgradeUpload(context.Background(), "demo", bytes.NewReader(raw), int64(len(raw)), "u"); err == nil {
		t.Fatal("未登记包升级应报错")
	}
	if _, err := svc.InstallUpload(context.Background(), bytes.NewReader(raw), int64(len(raw)), "u"); err != nil {
		t.Fatal(err)
	}
	// 改版本重打包升级。
	if err := os.WriteFile(filepath.Join(src, "demo", "pack.yaml"),
		[]byte("api_version: 1\nname: demo\nversion: 2.0.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	zipPath2 := filepath.Join(t.TempDir(), "bundle2.zip")
	if err := makeZip(zipPath2, src); err != nil {
		t.Fatal(err)
	}
	raw2, _ := os.ReadFile(zipPath2)
	if _, err := svc.UpgradeUpload(context.Background(), "demo", bytes.NewReader(raw2), int64(len(raw2)), "u"); err != nil {
		t.Fatalf("upload upgrade: %v", err)
	}
	if row, err := repoGetPlugin(t, svc, "demo"); err != nil || row.Version != "2.0.0" {
		t.Fatalf("升级未生效: %+v %v", row, err)
	}
}

func TestStageUploadRejects(t *testing.T) {
	svc, root, _ := pluginFixture(t)
	// 空体。
	if _, _, err := svc.stageUpload(bytes.NewReader(nil), 0); err == nil || !strings.Contains(err.Error(), "空") {
		t.Fatalf("空体应拒绝: %v", err)
	}
	// 超上限（预检 size）。
	big := int64(installMaxUpload + 1)
	if _, _, err := svc.stageUpload(bytes.NewReader(nil), big); err == nil || !strings.Contains(err.Error(), "超上限") {
		t.Fatalf("超限应拒绝: %v", err)
	}
	// Content-Length 伪造（size 合法、实际超发）——LimitReader 兜底按落盘字节数拒。
	over := bytes.NewReader(make([]byte, installMaxUpload+1))
	if _, _, err := svc.stageUpload(over, int64(1024)); err == nil || !strings.Contains(err.Error(), "超上限") {
		t.Fatalf("伪造长度应被落盘核数拦截: %v", err)
	}
	// staging 无残留。
	if entries, _ := os.ReadDir(filepath.Join(root, "_staging")); len(entries) != 0 {
		t.Fatalf("staging 残留: %v", entries)
	}
}
