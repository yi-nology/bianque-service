# 凭证 OAuth2 动态授权（R8）实施规划

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:executing-plans（本会话内联执行）。
> 来源：docs/AGENT_OSS_GAP_ROADMAP_20261006.md R8。用户拍板开工（2026-10-07）。

**Goal:** credentials 平面新增 `oauth2` 泛型类型——授权码流（+PKCE）从控制台发起、token 密封落库、刷新 job 到期审计；http_query 立即可消费（bearer access_token）。长尾 SaaS 不再只能静态贴 token。

**Architecture:** 最大复用既有形态——类型=defs 纯 YAML（http_api 同构泛型）；流引擎=internal/credentials/oauthflow.go 新文件（state 单/单次/5min TTL + PKCE S256 + code 交换 + refresh grant，镜像 mcpclient OAuthManager 形态但 instance 键）；token 存储=凭证实例自身 secret 字段（AES-GCM 整体加密免费继承，secret 红线不变：token 不进 LLM 上下文/事件/日志）；回调=固定端点匿名+state 对账（MCP callback 同款自动关闭页）；刷新=background sweep（expires_at 临近→refresh_token grant→字段回写+审计事件，失败恒留痕不静默）。

**批次切分：**
- 一百九十七（本批）：引擎面全量——类型 def + oauthflow + 端点（authorize/callback）+ 刷新 sweep + http_query oauth2 分支 + 注册表计数 14→15 + 单测。
- 一百九十八（挂账）：控制台授权状态显形升级（到期倒计时列/授权态 Tag，需 IDL 扩 CredentialView）+ 沙盘全链实弹（真 IdP）。

## 治理不变量

- secret 红线：access_token/refresh_token/client_secret 恒 secret 字段（落库即密封）；不进 LLM 上下文、不进事件 payload、不进日志。
- 回调端点匿名（IdP 302 裸 GET）+ state 单次对账防 CSRF；错误细节只进日志。
- 增益件纪律：类型未注册/配置缺=404/400 明拒，不静默半授权。
- 依赖方向：flow 引擎在 internal/credentials（不依赖 service/engine）。

## Tasks

### Task 1: 类型 def（internal/credentials/defs/oauth2.yaml）
- fields: base_url/authorize_url/token_url/client_id（string，必填 client_id 前四）、client_secret（secret）、scopes（string）、access_token/refresh_token（secret，授权流回填用户不填）、expires_at（string RFC3339，刷新 job 判据）。
- test: when "access_token != ''" http "${base_url}" expect any。
- inject.env: BQ_OAUTH2_* 九件（含 ACCESS_TOKEN/REFRESH_TOKEN/EXPIRES_AT）。
- registry 计数断言 14→15（registry_test 按房式补账）。

### Task 2: flow 引擎（internal/credentials/oauthflow.go + test）
- type pending{verifier, expiry}; type Flow struct{mu, pending map[instance]*pending, now func}。
- AuthorizeURL(ctx, store, instance, redirectURI): 校验类型在册+实例存在+必备字段 → state=随机 32B hex、verifier=随机 48B → challenge=S256 → 拼 authorize_url query（response_type=code/client_id/redirect_uri/scope/state/code_challenge/method=S256）。
- CompleteExchange(ctx, db, store, key, reg, code, state, redirectURI): pop state（单次/过期=错）→ 实例字段解密（client_secret）→ POST token_url（auth_code grant+verifier）→ 解析 access_token/refresh_token/expires_in → Get→DecryptFields→merge→Store.Update（部分回写保留其余字段）。
- Refresh(ctx, ...): refresh_token grant 同端点，无 refresh_token=明拒。
- httptest token 端点全流程单测（单次 state 过期/坏 verifier/字段回写合并/秘文落库）。

### Task 3: 端点+刷新 job（handler+background+IDL 双路由）
- POST /api/v1/credentials/oauth/authorize {name}（requireAdmin）→ {auth_url}；GET /api/v1/credentials/oauth/callback（匿名，HTML 自动关闭页镜像 MCP callback）。
- IDL: credential.thrift CredOAuthAuthorizeReq/View + bianque.thrift 双路由；idl-gen/ts-gen 成对（overview/activity 壳按程序删）。
- credential_svc.SweepOAuthRefresh(ctx)（10min 临近过期扫描→Refresh→事件 credential_oauth_refreshed/failed）+ background eval-auto 同款 loopTicker 接线（credSvc 入 bgDeps）。
- http_query lookup 闭包加 oauth2 分支（bearer access_token）。

### Task 4: web 按钮 + 门禁 + 实弹
- credentials.ts oauthAuthorize(name)；CredentialsView 类型=oauth2 行加「去授权」（window.open auth_url）——零 regen（授权态=masked.access_token 有无）。
- 全量 go test/lint/archcheck/成对构建/vitest 触及面；沙盘实弹=类型在册+authorize URL 形态+假 IdP（httptest token 端点）交换全流程；真 IdP 实弹挂 215。
