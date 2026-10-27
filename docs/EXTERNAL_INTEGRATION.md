# 外部接入面（挂件 + 工作流 API）

> 批次四百四十九。形态：**右下角小气泡 → 右侧对话面板**，背后是扁鹊的工作流（诊断链）。
> 用途：把扁鹊的工作流**嵌进别的程序**——别的程序里也能「选一条工作流 → 提一个问题 →
> 基于这次工作流的结论继续追问」。

## 一句话

```html
<script src="https://bianque.kylin.me/extapi/widget.js"
        data-api="https://bianque.kylin.me/extapi"
        data-token="YOUR_TOKEN"></script>
```

挂件零构建、零依赖（一个 JS + 一份 CSS），任何宿主页面引一行即可。

> 生产（215）形态：**extapi 只监听 `127.0.0.1:8990`**，对外由 1Panel nginx 反代到
> `https://bianque.kylin.me/extapi/`（TLS 已在该站点上）⇒ **token 永不明文过网**。
> 见下文「生产暴露形态」。

## 为什么是这个形态（缺口盘点）

仓内已有三块对外形态，但都答不上「嵌入别的程序复用我的工作流」：

| 形态 | 面向 | 缺的那一块 |
|---|---|---|
| `mcpserver`（MCP 工具六件套） | AI 客户端编排（模型自己选工具） | `create_session` 只认 incident/patrol/query，**跑不了工作流**；无「工作流 → 追问」连续语义 |
| `openaicompat`（OpenAI chat） | OpenAI SDK / IDE | **无状态**：每请求新建一次性会话，没有 run 句柄 ⇒ 无法在同一工作流上下文里追问 |
| `acp`（stdio 桥） | IDE（Zed/OpenCode） | 钉死单个专家、单轮 |

引擎侧能力其实早齐了（`chain.ChainSvc.RunWith` 建 `entry=chain` 的会话、
`session.SessionSvc.InjectInput` 终态续跑/排队/接管三路准入），缺的只是**对外一层薄壳
+ 一个能看见的界面**。本面就是那层壳。

## 装配（缺省硬关）

```yaml
# etc/config-<env>.yaml
ext_api:
  enabled: true
  addr: "127.0.0.1:8990"     # 独立端口（非主服务面）
  token: "..."               # Bearer 凭据；enabled 而 token 空 = 启动即失败
  allowed_origins: []        # 跨源嵌入放行的来源；空=只同源可用
```

等价环境变量：`BQ_EXT_API_ENABLED` / `BQ_EXT_API_TOKEN` / `BQ_EXT_API_ADDR` /
`BQ_EXT_API_ALLOWED_ORIGINS`（逗号分隔）。

治理口径（与 `mcpserver`/`openaicompat` 同款，装包≠开洞）：

- **缺省硬关**：`enabled=false`（缺省）时零监听零行为；
- **token 必填**：enabled 而 token 空 ⇒ 启动失败（裸奔 = 任意内网程序可建会话烧 token）；
- **机器身份**：`creator=extapi:server` ⇒ 不进配额、不置目标反问；
- **policy 钉 plan**：外部程序**没有审批面** ⇒ confirm 类工具只出方案不执行
  （诊断照跑，改动类动作仍须人在扁鹊控制台批）；
- **CORS 缺省不放行**：跨源嵌入须显式登记 `allowed_origins`（浏览器同源策略）。
  挂件脚本与 API 同源 ⇒ 零配置即可用；跨源（宿主在别的域/端口）才需登记。

## 挂件

| 文件 | 说明 |
|---|---|
| `internal/extapi/assets/widget.js` | 挂件脚本（自包含，无第三方依赖） |
| `internal/extapi/assets/widget.css` | 挂件样式（与控制台 `octop-tokens.css` 同源：玫瑰品牌色 / 12·18px 圆角 / 明暗双套 / 线性 SVG 图标） |
| `internal/extapi/assets/demo.html` | 演示页（`GET /`）：看外观 + 抄嵌入片段 |

> ⭐ **静态件一律免鉴权，且清单从 `assets/` 目录派生**（不手写）：挂件的样式表是
> `<link>` 加载的（**不带 Authorization 头**）⇒ 样式表若不在免鉴权面，外部页上的挂件
> 就是「无样式裸奔」——不报错、不 500、只是看起来很破。仓库里有结构性守卫钉住
> （`TestAssetsHavePublicRoutes`：assets 目录里每个静态件都必须有免鉴权路由）。

### 嵌入参数（脚本标签的 data 属性，或 `window.BIANQUE_WIDGET_CONFIG`）

| 属性 | 缺省 | 说明 |
|---|---|---|
| `data-token` | 空 | 接入 token（必填，否则挂件只显示「未配置接入 token」） |
| `data-api` | 脚本自身来源 | API 基址（跨源时显式指定；同源时留空即可） |
| `data-workflow` | 第一个启用的工作流 | 默认选中的工作流 slug |
| `data-title` | `扁鹊助手` | 面板标题 |
| `data-position` | `right` | `left` = 贴到左侧 |
| `data-theme` | `auto` | `light` / `dark` / `auto` |
| `data-auto-open` | `false` | 挂载即展开面板 |

### 交互语义

1. 首条消息 → `POST /v1/runs`（工作流 + 输入）→ 开事件流，流式渲染正文；
2. 之后每条消息 → `POST /v1/runs/{id}/questions` → **同会话续跑** →
   问的是「基于这次工作流已有结论」的答复（链的节点历史、采集到的事实、记忆召回都在同一会话里）；
3. 切换工作流会断开当前运行（提示「下一条消息将开始新的运行」）——上下文不跨工作流。

### 安全须知

- token 出现在宿主页面里 ⇒ 页面内任何脚本都能读到它。挂件只适合挂在**可信的内部程序**；
  跨公网嵌入请在反向代理层做令牌换发/限流。
- 挂件不写宿主页面（只挂自己的 DOM），不引第三方库，不打点上报。

## REST 契约

所有 `/v1/*` 端点要求 `Authorization: Bearer <token>`。

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/v1/meta` | 探活（版本） |
| GET | `/v1/workflows` | 工作流清单（平台全局链 + 包声明链；团队私有链不外露） |
| POST | `/v1/runs` | 启动工作流运行：`{"workflow":"workflow/custom/x","input":"…","host":"","cluster":""}` |
| GET | `/v1/runs/{id}` | 运行快照（状态 / 环节 / 报告 / 用量成本） |
| GET | `/v1/runs/{id}/report` | 定稿报告全文 |
| GET | `/v1/runs/{id}/events?after=N` | 事件流（SSE；`after`=事件游标，追问时不重放上一轮正文） |
| POST | `/v1/runs/{id}/questions` | 二次提问：`{"question":"…","wait":false}` |

> ⚠️ **工作流标识放请求体，不放路径**：slug 形如 `workflow/custom/x`（**含斜杠**），
> Go 路由通配符只吃一段 ⇒ 路径形态需 `%2F` 编码。主推 `POST /v1/runs`（body 带
> `workflow`）；`POST /v1/workflows/{slug}/runs` 作为 REST 形状的别名保留。

### 二次提问的语义（钉死）

`POST /v1/runs/{id}/questions` 走的是**同会话续跑**（`session.InjectInput`）：
- 终态会话 → 重开为新一轮；
- 运行中会话 → 排队（当前轮收尾后自动续跑）。

因此答复是「**基于这次工作流的结论**」。另起会话的实现会让上下文全部丢失，
那不是「基于工作流二次提问」，是「重新问一遍」——两者不可混用。

## 程序化接入（Go）

```go
import "git.enjoye.top/enjoydream/bianque/sdk/bianque"

client := bianque.New("http://127.0.0.1:8990", os.Getenv("BQ_EXT_API_TOKEN"))

ws, _ := client.Workflows(ctx)                       // 列工作流
run, _ := client.Run(ctx, ws[0].Slug, bianque.RunOptions{
    Input: "看下这个集群的节点压力", Cluster: "106",
})
run, _ = client.Wait(ctx, run.RunID, bianque.WaitOptions{})

// 基于这次工作流的结论继续追问（同会话）
ans, _ := client.Ask(ctx, run.RunID, "哪个节点的内存最紧张？", bianque.AskOptions{Wait: true})
fmt.Println(ans.Answer)
```

SDK 零第三方依赖（只用标准库），可整包拷走；事件流用 `client.Events(ctx, runID, after)`
拿增量帧。

## 生产暴露形态（215）

extapi 是**独立端口的独立服务**，默认只听本机；对外由 1Panel nginx 反代到既有域名的
子路径（不新开端口、不另购证书）：

```nginx
# /opt/1panel/www/sites/bianque.kylin.me/proxy/10-extapi.conf
location ^~ /extapi/ {
    proxy_pass http://10.44.129.215:8990/;   # 尾斜杠 = 剥掉 /extapi 前缀
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_http_version 1.1;

    # ⭐ SSE 必须关缓冲：事件流是**增量正文**（报告正文边产出边推），
    # nginx 默认缓冲响应 ⇒ 前端要等缓冲满/超时才看到内容 ⇒ 「流式退化成一次性」。
    proxy_buffering off;
    proxy_cache off;
    proxy_read_timeout 3600s;   # 长链运行可达数分钟
}
```

> 为什么上游写 **宿主 IP + 已发布端口**（而不是容器 IP 或 `127.0.0.1`）：
> ① 1Panel nginx 跑在**另一个** docker 网络里 ⇒ 到本机的路径就是「宿主 IP + 已发布端口」
> （既有 `root.conf` 反代 `10.44.129.215:8900` 正是这条）；
> ② 容器 IP 随 recreate 变，不能写进配置文件；
> ③ `127.0.0.1:8990` 指的是 **nginx 容器自己的**回环，宿主的回环它够不着。
>
> ⇒ 配套：compose 的 `bianque` 服务发布 `8990:8990`，且 `ext_api.addr` 要绑
> `0.0.0.0:8990`（容器内绑回环则 docker 的端口转发进不去）。
> 暴露面本身可控：数据面 `/v1/*` 全部要 Bearer token，公开的只有挂件静态件。
>
> **要更紧的形态**：把 `/extapi/` 反代到**主服务面**（Go 侧加一段反代到
> `127.0.0.1:8990`）⇒ 零新增宿主端口、且挂件与控制台同源；代价是主服务面的鉴权
> 白名单要放行 `/extapi` 前缀（那条路径由 extapi 自己的 token 鉴权）。

三个要点：

1. **`proxy_pass` 的尾斜杠**：`/extapi/` 前缀被剥掉 ⇒ 上游看到的仍是 `/widget.js`、
   `/v1/...`（extapi 自己的路由不变）。
2. **SSE 三件套**：`proxy_buffering off` + `proxy_cache off` + 长 `proxy_read_timeout`。
   少了 buffering 这条，挂件会「能发消息但正文一次性蹦出来」。
3. **同源优先**：挂件与 API 同在 `bianque.kylin.me` 下 ⇒ 宿主页面只要引这一个域，
   浏览器侧无跨域问题；**只有宿主页面在别的域名**时，才需要在
   `ext_api.allowed_origins` 登记它的 origin。

### 两个引导页（谁看哪个）

| 页面 | 给谁 | 地址 | 内容 |
|---|---|---|---|
| **接入演示页** | 接入方（拿到 token 的人） | `https://bianque.kylin.me/extapi/` | 填 token ⇒ 看挂件长什么样 ⇒ 点选工作流 ⇒ 复制**绝对 URL** 的嵌入片段 |
| **控制台「外部接入」页** | 管理员（我们自己） | 控制台 → 设置 → 集成 → 外部接入 | 探活（这个面开没开）+ 三步向导 + 可复制的 conf 片段 / 嵌入片段 + 治理红线 |

演示页的片段是**绝对地址**且随页面位置推导（挂在任意路径前缀下都成立），
`data-api` 一并给出 ⇒ 接入方复制即用，不需要自己猜 API 基址。

## 边界与已知取舍

- **工作流可见面**：机器身份只看得到平台全局链 + 包声明链；团队私有链不在清单里
  （外部接入面是平台级能力面，不按调用方团队过滤，也不泄露他人团队的工作流）。
- **跨副本事件流**：`eventbus.Hub` 是进程内广播 ⇒ 本副本之外的编排事件收不到；
  **终态一律以会话状态对账为准**（`GET /v1/runs/{id}` / `Ask(wait=true)` 轮询），
  事件流只负责正文增量。
- **无审批面**：外部调用拿不到审批按钮 ⇒ policy 钉 plan。需要执行改动类动作时，
  让人在扁鹊控制台批。
