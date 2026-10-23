package decisioncheck

import (
	"os"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestSweep 门槛扫描的算术：覆盖/命中/误接管/准确率/覆盖率。
//
// 判据要点：**误接管 = 达门槛但选错**（不是「选错」——选错但没达门槛时不会
// 采纳，不构成误派）。
func TestSweep(t *testing.T) {
	results := []result{
		{Case: goldenCase{WantRoute: "a"}, Chosen: "a", Conf: 0.90, HasConf: true}, // 命中
		{Case: goldenCase{WantRoute: "b"}, Chosen: "x", Conf: 0.80, HasConf: true}, // 误接管
		{Case: goldenCase{WantRoute: "c"}, Chosen: "c", Conf: 0.40, HasConf: true}, // 低置信（不覆盖）
		{Case: goldenCase{WantRoute: "d"}, Chosen: "d", HasConf: false},            // 无置信（不覆盖）
		{Case: goldenCase{WantRoute: "e"}, Err: errFake},                           // 判定失败（不计入）
	}
	stats := sweep(results, []float64{0.5, 0.3})
	if len(stats) != 2 {
		t.Fatalf("档位数 = %d, want 2", len(stats))
	}
	s50 := stats[0]
	if s50.Threshold != 0.5 {
		t.Errorf("门槛 = %v", s50.Threshold)
	}
	if s50.Covered != 2 || s50.Hit != 1 || s50.Misroute != 1 {
		t.Errorf("门槛 0.5 统计错: covered=%d hit=%d misroute=%d", s50.Covered, s50.Hit, s50.Misroute)
	}
	if s50.Evaluated != 4 {
		t.Errorf("可判定用例数 = %d, want 4（判定失败的不计）", s50.Evaluated)
	}
	if s50.Accuracy < 0.499 || s50.Accuracy > 0.501 {
		t.Errorf("准确率 = %v, want 0.5（命中/覆盖）", s50.Accuracy)
	}
	if s50.Coverage < 0.499 || s50.Coverage > 0.501 {
		t.Errorf("覆盖率 = %v, want 0.5（覆盖/可判定）", s50.Coverage)
	}
	s30 := stats[1]
	if s30.Covered != 3 || s30.Hit != 2 || s30.Misroute != 1 {
		t.Errorf("门槛 0.3 统计错: covered=%d hit=%d misroute=%d", s30.Covered, s30.Hit, s30.Misroute)
	}
}

// TestRecommend 推荐门槛 = 误接管为 0 的最高覆盖档；没有零误接管的档 ⇒ 无推荐。
func TestRecommend(t *testing.T) {
	stats := []thresholdStats{
		{Threshold: 0.3, Covered: 10, Hit: 8, Misroute: 2},
		{Threshold: 0.5, Covered: 6, Hit: 6, Misroute: 0},
		{Threshold: 0.7, Covered: 3, Hit: 3, Misroute: 0},
	}
	rec, ok := recommend(stats)
	if !ok {
		t.Fatal("应给出推荐门槛")
	}
	if rec.Threshold != 0.5 {
		t.Errorf("推荐门槛 = %v, want 0.5（零误派里的最高覆盖）", rec.Threshold)
	}
	// 全档有误接管 ⇒ 无推荐（硬挑一个会误派的门槛比不推荐更坏）。
	dirty := []thresholdStats{{Threshold: 0.3, Covered: 5, Hit: 3, Misroute: 2}}
	if _, ok := recommend(dirty); ok {
		t.Error("各档都有误接管时不应推荐门槛")
	}
	// 覆盖为 0 的档位**不是推荐值**（空推荐）：它「零误接管」是因为什么都没采纳。
	vacuous := []thresholdStats{
		{Threshold: 0.3, Covered: 0, Hit: 0, Misroute: 0},
		{Threshold: 0.9, Covered: 0, Hit: 0, Misroute: 0},
	}
	if _, ok := recommend(vacuous); ok {
		t.Error("覆盖为 0 的档位不应被推荐（空推荐比不推荐更坏）")
	}
}

// TestBestAccuracy 最高准确率档：覆盖为 0 的档位不参与（没有准确率可言）。
func TestBestAccuracy(t *testing.T) {
	stats := []thresholdStats{
		{Threshold: 0.3, Covered: 10, Hit: 7, Misroute: 3, Accuracy: 0.7},
		{Threshold: 0.6, Covered: 5, Hit: 5, Misroute: 0, Accuracy: 1.0},
		{Threshold: 0.9, Covered: 0, Hit: 0, Misroute: 0},
	}
	best, ok := bestAccuracy(stats)
	if !ok {
		t.Fatal("应给出最高准确率档")
	}
	if best.Threshold != 0.6 {
		t.Errorf("最高准确率档 = %v, want 0.6", best.Threshold)
	}
}

// TestParseThresholds 档位解析与越界拒。
func TestParseThresholds(t *testing.T) {
	ts, err := parseThresholds("0.3, 0.5 ,0.7")
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(ts) != 3 || ts[0] != 0.3 || ts[2] != 0.7 {
		t.Errorf("解析结果 = %v", ts)
	}
	for _, bad := range []string{"1.5", "-0.1", "abc", ""} {
		if _, err := parseThresholds(bad); err == nil {
			t.Errorf("档位 %q 应被拒", bad)
		}
	}
}

// TestGoldenDecisionFileLoads 仓内 golden 决策集可解析且用例齐整。
//
// 判据：want_route **不能为空**（空期望 = 无判据的用例，跑它只是耗时），
// 且用例数不为零（空集会让标定报告「零误派」而误导人）。
func TestGoldenDecisionFileLoads(t *testing.T) {
	path := filepath.Join("..", "..", "engine", "scheduler", "testdata", "golden_decision.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 golden 决策集失败: %v", err)
	}
	var gf goldenFile
	if err := yaml.Unmarshal(raw, &gf); err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(gf.Cases) == 0 {
		t.Fatal("golden 决策集为空")
	}
	for i, c := range gf.Cases {
		if c.Input == "" {
			t.Errorf("用例 %d 缺 input", i)
		}
		if c.WantRoute == "" {
			t.Errorf("用例 %d（%s）缺 want_route", i, c.Name)
		}
		if c.Name == "" {
			t.Errorf("用例 %d 缺 name", i)
		}
	}
}

// errFake 判定失败哨兵。
var errFake = errFakeType{}

type errFakeType struct{}

func (errFakeType) Error() string { return "fake" }
