# 批次九十二 · OIDC 登录（G2a）+ 现有登录重构 实施计划

> executing-plans 内联执行；改完即提交（并行会话卷 index 前科）；CGO_ENABLED=0；
> 前端改动 console-build 与 go build 成对。

**Goal**: 企业 IdP 对接（authorization code + PKCE + RS256 JWKS 验签），本地账号可
auto-link；现有登录面顺势重构——OIDC 独立成 `internal/auth/oidc.go`，登录收编路径
（mint→touch→claimAnon→result）两态共用一个 finalize。

**Architecture**: OIDC=auth 包新文件（复用 golang-jwt/v4 直依 + stdlib；mcpclient/oauth.go
是 per-server 面，不复用）。flow state 进程内 map（TTL 10min+GC；cluster 多副本回调跨副
本为已知 Phase③ 局限，注释声明）。redirect_uri 从请求 scheme+host 推导（代理透传 Host）。
账号解析三级：sub 绑定优先 → 同名 auto_link（缺省 true）→ 建号（role=user、PwdHash 随
机串不可口令登录）；username 冲突且 auto_link=false → 拒。未配置 issuer/client_id/
client_secret 任一 → 零行为（端点 404 语义、登录页无按钮、现网形态不变）。

**Spec**: docs/PHASE4_PLAN.md 批次九十二；差距报告 G2a。

### Task 1 后端核（提交①）

- [x] conf `auth.oidc{issuer,client_id,client_secret,scopes,username_claim,auto_link,console_redirect}`
  + env `BQ_AUTH_OIDC_ISSUER/CLIENT_ID/CLIENT_SECRET`（e2e/密钥卫生）
- [x] model.User.OidcSub *string（uniqueIndex；NULL=本地账号）
- [x] internal/auth/oidc.go：discovery/JWKS 缓存、BeginLogin（state+nonce+PKCE S256）、
  CompleteLogin（state 对账→code 换 token→RS256 验签 iss/aud/exp/nonce→claims）；
  anonymousPrefixes 加 `/api/v1/auth/oidc/`
- [x] UserSvc：finalizeLogin 重构抽取 + `LoginOidc`（三级账号解析）+ 单测（link 幂等/
  auto_link/冲突拒）
- [x] oidc_test.go：httptest 假 IdP（discovery/jwks/token 内联 RSA）全链 + 坏 state/坏
  audience 负例 → 绿 → 提交

### Task 2 IDL/handler/前端（提交②）

- [x] idl/auth.thrift `OidcStatusView`；idl/bianque.thrift 三 GET（status/login/callback，
  login/callback 返回 void——handler 直写 302，沿 mcp/oauth/callback 先例）；make idl-gen
- [x] handler：status→{enabled}；login→302 IdP（带 state/nonce/PKCE，client_id 入 state）；
  callback→CompleteLogin→UserSvc.LoginOidc→302 `<console_redirect>?token=…`（错误→
  `?error=…`）；Deps.Oidc + run.go 装配
- [x] 前端：api/auth.ts `oidcStatus()`；authStore.bootstrap 截 `?token=`（入库即焚 URL）；
  LoginDialog 登录 tab 增「企业账号登录（SSO）」（enabled 才渲染，window.location 跳转）
- [x] `make console-build` + `CGO_ENABLED=0 go build ./...` 成对 → 单测绿 → 提交

### Task 3 fakeoidc + e2e A88（提交③）

- [x] cmd/fakeoidc：RSA 现场生成；/.well-known/openid-configuration、/authorize（302 回
  callback 带 code，login_hint→preferred_username）、/token（PKCE S256 校验+一次性
  code→RS256 id_token）、/jwks.json
- [x] A88 段（`-env auth` 形态独立实例 8967 + BQ_AUTH_OIDC_* env）：status enabled→
  login 302 形态→走通 authorize→callback 302 带 token→/auth/me identity=sso-user
  role=user→二次登录同账号（bq_user 仍 1 行）→坏 state 400
- [x] bash -n + 全量（闪失归属核查）→ 提交；记忆同步
