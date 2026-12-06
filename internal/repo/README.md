# repo 域化（LoopForge 对齐，渐进式）

本包 149 个文件长期是「包级函数 + `*gorm.DB` 首参」平铺形态。全量改写会触碰数千
调用点、与业务批次冲突，因此采用**组合根先落、逐域迁移**：

```go
st := repo.NewStore(db)   // Store 只持连接与域指针
st.Nodes.List(ctx, sessionID)
st.Events.Between(ctx, sessionID, start, end, after, limit)
```

## 纪律

1. **每域一个 Repo 类型**（`SessionRepo`/`SessionInputRepo`/`EventRepo`/
   `ChainNodeResultRepo`），方法只做参数装配 + 委托既有包级函数，**不写业务分支**。
2. **跨域经 Store 显式取域**，域之间不互相引用；Store 不做事务捷径——需要跨域
   事务时调用方持 `DB` 显式开 tx。
3. **新代码只经域 Repo**；未迁移面继续用包级函数。两条路径共享同一实现，
   零行为分叉，迁移可逐域推进。
4. 服务层可用 `SessionSvc.repos()` 取组合根（直构测试未装配时按 db 临时组装）。

## 已域化

| 域 | Repo | 覆盖 |
|---|---|---|
| 会话 | `SessionRepo` | Get / ReopenTerminal |
| 多轮输入/队列 | `SessionInputRepo` | Admit / AdmitGuarded / ListAdmitted / Consume / Settle / Takeover / Promote / Update / Discard |
| 事件 | `EventRepo` | Between（节点窗口）/ MaxID |
| 链节点产物 | `ChainNodeResultRepo` | List / Get / Save |
| 审批 | `ApprovalRepo` | Create / Get / Decide / Expire / CancelPending / LatestForSession / ExpireDue / ConsumeToken / List / ListBySession / Count / ExistsPlanHash |
| 知识 | `KnowledgeRepo` | ListToolEventsSince（检索观测取数面） |

已迁移调用面：`internal/service/session/session_input.go`、`session_nodes.go`、
`session_rerun.go`、`session_svc.go`、`session_rework.go`、
`internal/service/approval/approval_svc.go`、`approval_exec_token.go`、
`internal/service/overview/overview_svc.go`、`internal/service/knowledge/insights_svc.go`。

## 下一批候选

审计/自动化（AuditRepo / AutomationRepo）等域——每域先补 Repo + 委托方法，再迁移
单服务文件，禁止一次性全包改写。注意 notify 面（`ListUnnotifiedApprovalRequests`）
属通知域而非审批域，迁移时归 NotificationRepo。