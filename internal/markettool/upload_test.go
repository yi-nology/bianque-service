package markettool

// install --upload 按值通道测试（批次一百四十，G1）：multipart 体形态 + 对桩服务
// 全链（cmdInstall --upload → multipart POST → 桩解 zip 断言包内件）。

import (
	"archive/zip"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestUploadFlagRejectsDestMode(t *testing.T) {
	root := t.TempDir()
	writeExpertPack(t, filepath.Join(root, "packs"), "demo")
	err := cmdInstall([]string{"--url", root, "--pack", "demo", "--dest", t.TempDir(), "--upload"})
	if err == nil || !strings.Contains(err.Error(), "--upload 仅 --api") {
		t.Fatalf("--upload 与 --dest 同用应拒绝: %v", err)
	}
}

func TestBuildUploadBody(t *testing.T) {
	root := t.TempDir()
	packDir := writeExpertPack(t, filepath.Join(root, "packs"), "demo")
	body, ct, err := buildUploadBody(packDir, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(ct, "multipart/form-data; boundary=") {
		t.Fatalf("Content-Type 不对: %q", ct)
	}
	// 解析 multipart：file 字段内 zip 应含 demo/pack.yaml（zipDir 单层包目录形态）。
	req, _ := http.NewRequest(http.MethodPost, "http://stub", body)
	req.Header.Set("Content-Type", ct)
	if err := req.ParseMultipartForm(1 << 20); err != nil {
		t.Fatalf("multipart 解析失败: %v", err)
	}
	if got := req.FormValue("operator"); got != "bq-markettool" {
		t.Fatalf("operator 字段缺失: %q", got)
	}
	fhs := req.MultipartForm.File["file"]
	if len(fhs) != 1 {
		t.Fatalf("应有且仅有一个 file 字段: %d", len(fhs))
	}
	if fhs[0].Filename != "demo.zip" {
		t.Fatalf("filename 应为 <名>.zip: %q", fhs[0].Filename)
	}
	fh, err := fhs[0].Open()
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	size, err := fh.Seek(0, io.SeekEnd)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fh.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(fh, size)
	if err != nil {
		t.Fatalf("file 字段不是合法 zip: %v", err)
	}
	havePackYaml := false
	for _, zf := range zr.File {
		if zf.Name == "demo/pack.yaml" {
			havePackYaml = true
		}
	}
	if !havePackYaml {
		t.Fatal("zip 应含 demo/pack.yaml（root=包名单层形态）")
	}
}

// TestCmdInstallUploadRoundTrip 全链：桩服务解 multipart → zip 内找 pack.yaml →
// 200 信封；cmdInstall --upload 走通且探测登记面先行。
func TestCmdInstallUploadRoundTrip(t *testing.T) {
	root := t.TempDir()
	writeExpertPack(t, filepath.Join(root, "packs"), "demo")
	var gotZipEntry bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/plugins/admin"):
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"code":0,"data":{"plugins":[]}}`)
		case strings.Contains(r.URL.Path, "/plugins/install"):
			f, _, err := r.FormFile("file")
			if err != nil {
				http.Error(w, "no file", http.StatusBadRequest)
				return
			}
			defer f.Close()
			// multipart.File 无 Stat：Seek 到尾取长度再回头（zip.NewReader 需 ReaderAt+size）。
			size, err := f.Seek(0, io.SeekEnd)
			if err != nil {
				http.Error(w, "seek", http.StatusBadRequest)
				return
			}
			if _, err := f.Seek(0, io.SeekStart); err != nil {
				http.Error(w, "seek", http.StatusBadRequest)
				return
			}
			zr, err := zip.NewReader(f, size)
			if err != nil {
				http.Error(w, "bad zip", http.StatusBadRequest)
				return
			}
			for _, zf := range zr.File {
				if zf.Name == "demo/pack.yaml" {
					gotZipEntry = true
				}
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"code":0,"data":{"name":"demo","source":"market"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	if err := cmdInstall([]string{"--url", root, "--pack", "demo", "--upload", "--api", srv.URL}); err != nil {
		t.Fatal(err)
	}
	if !gotZipEntry {
		t.Fatal("桩服务未在 zip 里找到 demo/pack.yaml")
	}
}
