package llm

// 并发治理单测（批次四十四）：ekitsyncx.KeyedGate 限在飞/按键隔离/ctx 排队取消；GovernorModel
// 在飞封顶（带在飞计数的仪器化 mock）。e2e 回归由主套件覆盖（缺省 0=不限零行为差异）。

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	ekitsyncx "github.com/oekit/concurrency/syncx"
)

func TestKeyedGateCap(t *testing.T) {
	g := ekitsyncx.NewKeyedGate(2)
	var inFlight, maxInFlight atomic.Int64
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			release, err := g.Acquire(context.Background(), "m1")
			if err != nil {
				t.Errorf("Acquire: %v", err)
				return
			}
			n := inFlight.Add(1)
			for {
				old := maxInFlight.Load()
				if n <= old || maxInFlight.CompareAndSwap(old, n) {
					break
				}
			}
			time.Sleep(10 * time.Millisecond)
			inFlight.Add(-1)
			release()
		})
	}
	wg.Wait()
	if maxInFlight.Load() > 2 {
		t.Fatalf("在飞数超上限: %d", maxInFlight.Load())
	}
}

func TestKeyedGatePerKeyIsolation(t *testing.T) {
	g := ekitsyncx.NewKeyedGate(1)
	r1, err := g.Acquire(context.Background(), "m1")
	if err != nil {
		t.Fatal(err)
	}
	defer r1()
	// 不同键互不影响（m2 与 m1 各自独立名额）
	r2, err := g.Acquire(context.Background(), "m2")
	if err != nil {
		t.Fatal(err)
	}
	r2()
}

func TestKeyedGateCtxCancelWhileQueued(t *testing.T) {
	g := ekitsyncx.NewKeyedGate(1)
	r1, err := g.Acquire(context.Background(), "k")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err = g.Acquire(ctx, "k"); err == nil {
		r1()
		t.Fatal("排队中被取消应返回 ctx.Err()")
	}
	r1()
	// 取消者不占名额：随后可正常获取
	if r2, err := g.Acquire(context.Background(), "k"); err != nil {
		t.Fatalf("取消后应可获取: %v", err)
	} else {
		r2()
	}
}

func TestUnlimitedGatePassThrough(t *testing.T) {
	g := ekitsyncx.NewKeyedGate(0)
	for range 100 {
		r, err := g.Acquire(context.Background(), "k")
		if err != nil {
			t.Fatal(err)
		}
		r()
	}
}

// --- GovernorModel：在飞封顶经装饰器生效 ---

// inflightMock 记录峰值在飞的模型桩（Generate 慢速 20ms）。
type inflightMock struct {
	inFlight, maxInFlight atomic.Int64
}

func (m *inflightMock) Generate(ctx context.Context, input []*schema.Message, opts ...einomodel.Option) (*schema.Message, error) {
	n := m.inFlight.Add(1)
	for {
		old := m.maxInFlight.Load()
		if n <= old || m.maxInFlight.CompareAndSwap(old, n) {
			break
		}
	}
	time.Sleep(20 * time.Millisecond)
	m.inFlight.Add(-1)
	return &schema.Message{Content: "ok"}, nil
}

func (m *inflightMock) Stream(ctx context.Context, input []*schema.Message, opts ...einomodel.Option) (*schema.StreamReader[*schema.Message], error) {
	if _, err := m.Generate(ctx, input, opts...); err != nil {
		return nil, err
	}
	return &schema.StreamReader[*schema.Message]{}, nil
}

func (m *inflightMock) WithTools(tools []*schema.ToolInfo) (einomodel.ToolCallingChatModel, error) {
	return m, nil
}

func TestGovernorModelCapsInFlight(t *testing.T) {
	mock := &inflightMock{}
	sut := NewGovernorModel(mock, "m1", ekitsyncx.NewKeyedGate(2))
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := sut.Generate(context.Background(), []*schema.Message{{Content: "q"}}); err != nil {
				t.Errorf("Generate: %v", err)
			}
		})
	}
	wg.Wait()
	if mock.maxInFlight.Load() > 2 {
		t.Fatalf("装饰器未限在飞: %d", mock.maxInFlight.Load())
	}
}
