package agents

import (
	"strings"
	"testing"
	"testing/fstest"
)

// termFS 在最小双包布局上加 _shared/term_map.yaml（输入标准化层词表）。
func termFS(termYAML string) fstest.MapFS {
	fs := packFS()
	if termYAML != "" {
		fs["_shared/term_map.yaml"] = mf(termYAML)
	}
	return fs
}

func TestLoadTermMapHappyPath(t *testing.T) {
	reg, tbl, _, _, warns, err := LoadExperts(termFS(`term_map:
  - word: 磁盘空间不足
    dimension: disk_space
    terms: ["磁盘使用率", "inode 使用率"]
  - word: 负载
    dimension: system_load
    terms: ["系统负载 load average", "CPU 利用率"]
    vague: true
    clarify:
      question: 负载高具体指哪类资源紧张？
      options: ["CPU", "内存"]
      fallback: 不清楚，全面查
`), 5)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(warns) != 0 {
		t.Fatalf("意外警告: %v", warns)
	}
	if len(tbl.TermMap) != 2 {
		t.Fatalf("TermMap=%v", tbl.TermMap)
	}
	e := tbl.TermMap[1]
	if e.Word != "负载" || e.Dimension != "system_load" || !e.Vague || e.Clarify == nil ||
		len(e.Clarify.Options) != 2 || e.Clarify.Fallback != "不清楚，全面查" {
		t.Fatalf("词条解析错误: %+v", e)
	}
	got := tbl.TermDimensions()
	want := "disk_space,system_load"
	if strings.Join(got, ",") != want {
		t.Fatalf("TermDimensions=%v want %s", got, want)
	}
	_ = reg
}

func TestLoadTermMapMissing(t *testing.T) {
	// 缺文件 = 可选语义：TermMap 为 nil，加载成功（零词表零行为变化）。
	_, tbl, _, _, warns, err := LoadExperts(packFS(), 5)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(warns) != 0 {
		t.Fatalf("意外警告: %v", warns)
	}
	if tbl.TermMap != nil {
		t.Fatalf("TermMap 应为 nil: %v", tbl.TermMap)
	}
}

func TestLoadTermMapValidation(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{"word 重复", "term_map:\n  - {word: 负载, dimension: system_load}\n  - {word: 负载, dimension: memory}\n", "重复"},
		{"dimension 非法", "term_map:\n  - {word: 负载, dimension: System-Load}\n", "维度键"},
		{"dimension 为空", "term_map:\n  - {word: 负载, dimension: \"\"}\n", "维度键"},
		{"vague 缺 clarify", "term_map:\n  - {word: 负载, dimension: system_load, vague: true}\n", "clarify"},
		{"vague 选项为空", "term_map:\n  - {word: 负载, dimension: system_load, vague: true, clarify: {question: q, options: [], fallback: f}}\n", "clarify"},
		{"vague 缺 fallback", "term_map:\n  - {word: 负载, dimension: system_load, vague: true, clarify: {question: q, options: [CPU]}}\n", "clarify"},
		{"非 vague 带 clarify", "term_map:\n  - {word: 负载, dimension: system_load, clarify: {question: q, options: [CPU], fallback: f}}\n", "clarify"},
		{"domain 悬空", "term_map:\n  - {word: 负载, dimension: system_load, domain: specialists/ghost}\n", "domain"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, _, _, _, _, err := LoadExperts(termFS(c.yaml), 5)
			if err == nil {
				t.Fatalf("应失败")
			}
			if !strings.Contains(err.Error(), "term_map") || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("错误信息不符: %v", err)
			}
		})
	}
}

func TestLoadTermMapRouteKeywordWarn(t *testing.T) {
	// vague 词条与专家 route_keywords 同词：路由语义会被反问劫持——警告不阻塞。
	_, _, _, _, warns, err := LoadExperts(termFS("term_map:\n  - word: 全身体检\n    dimension: performance\n    vague: true\n    clarify: {question: q, options: [CPU], fallback: f}\n"), 5)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	found := false
	for _, w := range warns {
		if strings.Contains(w, "全身体检") && strings.Contains(w, "term_map") {
			found = true
		}
	}
	if !found {
		t.Fatalf("应告警 route_keywords 撞词: %v", warns)
	}
}
