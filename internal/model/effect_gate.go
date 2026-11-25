package model

// 副作用闸（kernel `sideeffect.Store` 的落点，批694）。
//
// # 两级状态，两张表（不是一张）
//
//   - `bq_effect_action`：**Key 级**——这个逻辑动作做过没有（done/result）、
//     结果未知（uncertain）、有没有一次未裁决的尝试（intent_* 四列）、对账占用
//     （recon_* 两列）、动作身份（id_* 三列，首次登记后永久不可变）。
//   - `bq_effect_resource`：**资源级**——这个资源此刻归谁（holder/until）、
//     发第几代令牌（fence，单调递增）。
//
// 两级判据不同：Key 级答「这个动作做过没有」，资源级答「这个资源此刻归谁」。
// 合成才闭合「至多施加一次」的窗口。
//
// # 可空列的承载方式
//
// 意图/对账/身份组用**指针**（NULL 与零值必须可区分）：`intent_expires=0`
// 若与「未登记」同形，会被当成「已过期」⇒ 两个执行者同时认领同一资源。
// `has_result` 单独一列承载「做过但结果为空」与「没做过」的区分（同款理由）。
//
// # 时间列
//
// 到期时刻一律 **Unix 毫秒 int64**（双方言同构；读取侧用存储时钟判定，
// 见 repo.EffectStore 的 now）。不落 time.Time：SQLite/PG 的时间列格式与
// 精度不一，跨方言比较会漂。
//
// # 与 bq_effect 的区别（同名不同物，别合并）
//
// `bq_effect`（model.Effect）= 出站副作用的**队列**（notice/relay/writeback），
// 按租约认领执行。本表 = 工具调用副作用闸的**判定账**（做过没有/谁占着/
// 第几代令牌）——一个是「待办队列」，一个是「幂等与互斥的判据面」。
type EffectAction struct {
	// Tenant 租户命名空间（宿主词表；空 = 单命名空间）。
	Tenant string `gorm:"primaryKey;size:64;not null;default:''" json:"tenant"`
	// Key 幂等键（逻辑动作身份）。
	Key string `gorm:"primaryKey;size:191;not null" json:"key"`
	// Done 动作已完成（终态；结果见 Result）。
	Done bool `gorm:"not null;default:false" json:"done"`
	// HasResult 是否已记录结果（区分「做过但结果为空」与「没做过」）。
	HasResult bool `gorm:"not null;default:false" json:"has_result"`
	// Result 已记录的结果字节（HasResult=false 时无意义）。
	Result []byte `json:"result,omitempty"`
	// Uncertain 结果未知（硬阻塞：先对账，不是等一等）。
	Uncertain bool `gorm:"not null;default:false" json:"uncertain"`
	// UncertainAt 标未知的时刻（Unix 毫秒；adjudicate 静置窗的判据——给施加方
	// 留出「失败→标未知→释放」窗口，避免对账与在途动作抢判）。未标未知=NULL。
	UncertainAt *int64 `json:"uncertain_at,omitempty"`
	// Reason 标未知/放弃的原因（留痕）。
	Reason string `gorm:"type:text;not null;default:''" json:"reason"`

	// IDResource/IDSafety/IDPayloadHash/IDPayload 动作身份四元组（首次 Acquire
	// 登记，此后永久不可变；同 Key 异身份 = ErrActionConflict，不是重试）。
	//
	// IDPayload 存原文而不只是摘要：对账裁决（adjudicate → ResolveUncertain）
	// 必须用**同一个 payload** 重建 Action 才能过身份校验——只存摘要等于把
	// 对账路封死。
	IDResource    *string `gorm:"size:191" json:"id_resource,omitempty"`
	IDSafety      *int64  `json:"id_safety,omitempty"`
	IDPayloadHash *string `gorm:"size:64" json:"id_payload_hash,omitempty"`
	IDPayload     []byte  `json:"id_payload,omitempty"`

	// IntentResource/IntentFence/IntentHolder/IntentExpires 执行意图（四列
	// **同存同缺**；半写行是存储侧损坏，判定必须 fail-closed）。
	// 意图的存在本身就是判据：进程死在「施加成功、记账之前」时，只有它留在
	// 存储里——下一次同一 Key 的 Acquire 必须转未知态，不得重新授予执行权。
	IntentResource *string `gorm:"size:191" json:"intent_resource,omitempty"`
	IntentFence    *int64  `json:"intent_fence,omitempty"`
	IntentHolder   *string `gorm:"size:64" json:"intent_holder,omitempty"`
	IntentExpires  *int64  `json:"intent_expires,omitempty"`

	// ReconHolder/ReconExpires 对账占用（同一 Key 同时至多一个对账者；
	// 过期可重入——对账者死亡不永久占住这个 Key）。
	ReconHolder  *string `gorm:"size:64" json:"recon_holder,omitempty"`
	ReconExpires *int64  `json:"recon_expires,omitempty"`
}

func (EffectAction) TableName() string { return "bq_effect_action" }

// EffectResource 资源级状态（副作用闸的互斥域）。
type EffectResource struct {
	// Tenant 租户命名空间（同 EffectAction.Tenant）。
	Tenant string `gorm:"primaryKey;size:64;not null;default:''" json:"tenant"`
	// Resource 资源标识（宿主按业务语义给：会话/工具、目标主机、集群……）。
	Resource string `gorm:"primaryKey;size:191;not null" json:"resource"`
	// Fence 已发出的最大令牌（单调递增，不回退）。
	Fence int64 `gorm:"not null;default:0" json:"fence"`
	// Holder 当前持有者身份（存储侧铸造；NULL = 空闲）。
	Holder *string `gorm:"size:64" json:"holder,omitempty"`
	// Until 当前租约到期时刻（Unix 毫秒；NULL = 空闲）。
	Until *int64 `json:"until,omitempty"`
}

func (EffectResource) TableName() string { return "bq_effect_resource" }
