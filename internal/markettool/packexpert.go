package markettool

// packexpert.go 专家迷你包打包面（spec 2026-10-05-per-expert-install 的控制台
// 路径补齐）：deriveExpertPack 闭包合成 → 出 zip，供扁鹊控制台「插件」页上传
// 安装——与服务端 unzipPack 的两种形态（pack.yaml 在顶 / 单层包目录）兼容，
// 这里取单层包目录形态（zip 根 = <包>.<专家>/）。

import (
	"archive/zip"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"

	ekiterrors "github.com/oekit/pkg/errors"
)

func cmdPackExpert(args []string) error {
	fs := flag.NewFlagSet("pack-expert", flag.ExitOnError)
	srcURL := fs.String("url", "", "包来源：git URL 或本地路径；缺省=官方 hub")
	pack := fs.String("pack", "", "包名（须与 --expert 同用）")
	ref := fs.String("ref", "", "git 分支/标签（缺省=远端默认分支）")
	var experts expertFlags
	fs.Var(&experts, "expert", "专家目录名（可重复；每个专家各出一个 zip）")
	out := fs.String("out", "", "输出 zip 路径（单专家时必填；多专家时须为目录）")
	fs.Parse(args)

	hubURL, usedDefault := resolveHubURL(*srcURL)
	if usedDefault {
		fmt.Printf("未指定 --url：使用官方 hub 缺省来源 %s\n", hubURL)
	}
	if len(experts) == 0 {
		return ekiterrors.New("--expert 必填（专家级打包按专家寻址）")
	}
	multi := len(experts) > 1
	if *out == "" {
		return ekiterrors.New("--out 必填（输出 zip 路径；多专家时为目录）")
	}
	if multi {
		if err := os.MkdirAll(*out, 0o755); err != nil {
			return err
		}
	} else if dir := filepath.Dir(*out); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}

	bundle, cleanup, err := resolveBundle(hubURL, *ref)
	if err != nil {
		return err
	}
	defer cleanup()
	packDir, err := findPackDir(bundle, *pack)
	if err != nil {
		return err
	}

	for _, e := range experts {
		dir, name, dcleanup, err := deriveExpertPack(packDir, e, hubURL)
		if err != nil {
			return err
		}
		outPath := *out
		if multi {
			outPath = filepath.Join(*out, name+".zip")
		}
		if err := zipDir(dir, outPath, name); err != nil {
			dcleanup()
			return ekiterrors.Wrapf(err, "专家 %s 打包失败", e)
		}
		fmt.Printf("已打包：%s（自 %s 闭包派生）\n", outPath, name)
		dcleanup()
	}
	return nil
}

// zipDir 目录打 zip：zip 根 = 目录名（单层包目录形态），条目名相对 src 的父目录。
func zipDir(srcDir, outPath, rootName string) (err error) {
	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer f.Close()
	w := zip.NewWriter(f)
	defer func() {
		// zip 关闭失败=中央目录未落盘（包截断），不能静默。
		if cerr := w.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}()

	return filepath.Walk(srcDir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcDir, p)
		if err != nil {
			return err
		}
		// 条目名 = <rootName>/<包内相对路径>（单层包目录形态，控制台 unzip 语义对齐）
		name := path.Join(rootName, filepath.ToSlash(rel))
		if p == srcDir {
			return nil // 根目录本身不落条目（root 名由 rootName 承载）
		}
		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		hdr.Name = name
		if info.IsDir() {
			hdr.Name += "/"
		}
		out, err := w.CreateHeader(hdr)
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		src, err := os.Open(p)
		if err != nil {
			return err
		}
		defer src.Close()
		_, err = io.Copy(out, src)
		return err
	})
}
