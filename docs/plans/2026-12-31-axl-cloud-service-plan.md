<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# axl-cloud-service 初始规划（2026-12-31 归档）

> 本文是围绕 Project-Sundial 的官方云生态规划归档，供实现者与子代理共享上下文。
> 复选框不代表进度；进度见文末「实施记录」。
>
> **2027-01-01 变更**：用户决定**移除 Oxynote 中台**（过重）。公告编辑/审批改为沿用 AxoAdmin 公告页并扩展其表单暴露 placements、多语言、定向、`notify_on_edit` 等字段；运维文档/复盘不保留；观测看板改用 Grafana；MCP、AI 助手、变量、数据源查询、hook 提醒全部摒弃。本文件中关于 Oxynote 中台的内容仅作历史记录，当前架构以 `docs/adr/0002-drop-oxynote-axoadmin-grafana.md` 与下方实施记录为准。

## 0. 背景与已确认决策

- 目标：为 Axolotl Launcher（Project-Sundial，Rust/GPUI 重构版）及现有 v1 客户端提供统一官方云服务。
- 已确认决策：
  1. **Oxynote 中台定位 = 内容 + 运维中台**：公告、发布说明在 Oxynote 起草/审核后由同步任务写入公告服务库；Oxynote 同时承载 runbook、发布清单、Prometheus/Loki 实时看板。公共请求不经过 Oxynote。
  2. **JS 控制面 + Go 数据面**：
     - Bun + Elysia：`announcements`、`news-pipeline`
     - Go + Echo：`gateway`、`updates`、`assets`、`mirrors`、`security`、`analytics`、`news`
  3. **旧服务渐进吞并并下线**：新仓按旧 API 兼容重写，网关先代理旧服务，再逐路由切到新服务，稳定后下线 `Axolotl-Update-Server` 与 AxoAdmin 的 Supabase 公告后端；AxoAdmin 界面暂时保留。
  4. **许可证 = AGPL-3.0-or-later**；文件头带 2026 Axolotl Team 版权与许可证标识。
  5. **Minecraft News 机翻直接发布**：无人工审核门；发布时标注机器翻译（模型、提示词版本、翻译时间、免责声明）；修订以新 revision 覆盖并保留历史，可撤下。
- 默认假设（如用户后续调整再改）：
  1. 启动器新增匿名、可重置的持久化 `install_id`，随检查请求发送，仅用于分桶与限流（"换网络不重抽、扩比例保留已入选"的前提）。
  2. 本仓首期只交付带 RBAC 的管理 API 与契约，管理界面仍由 AxoAdmin 承载；AxoAdmin 服务端转发 Cloudflare Access JWT，服务端自行验签并映射角色。
  3. 安全清单采用 Ed25519 签名规则包 + 启动器本地按实例评估；本仓提供规则 DSL、语义规范、测试向量与签名管理；Project-Sundial 实现评估器与"用户同意后禁用/恢复组件"。
  4. 隐私默认值：原始 IP/UA 明细保留 14 天（可配）且需 `analytics.raw` 权限；每日独立出口用每日轮换盐的 HMAC 去重；聚合报表长期保留。
  5. 镜像来源：源站（本地盘，后续可加对象存储/CDN）+ GitHub Release 回退 + 可注册受管镜像（agent 拉取签名清单、心跳、下架确认）。
  6. GitHub 构建识别：非 prerelease 且 SemVer tag → release 草稿；prerelease 或授权 tag 规则（可配）→ beta/canary 草稿；无法识别的通知只记录。

## 1. 环境事实（2026-12-31 核对）

- 工作目录：`C:\dev\external\Axolotl-Launcher\axl-cloud-service`（git 已用 `--object-format=sha256` 初始化，默认分支 `main`，远端 `git@github.com:Axolotl-Launcher/axl-cloud-service.git`）。
- 工具链：go 1.27.5、bun 1.5.1、node v26.15.1、pnpm 12.31.0、docker 29.9.2、gh 2.108.0、git 2.56.1、task 3.55.0。
- `gh repo create --hash-algorithm sha256` 可用；org `Axolotl-Launcher` 允许成员创建公开仓库。
- Go proxy：`https://goproxy.cn,direct`；Echo v5.5.0 可用。npm：turbo 2.11.x、elysia 1.4.x、@elysiajs/openapi 1.4.x、typescript 7.x。
- C:\dev 可借用仓库：
  - `C:\dev\hataraku`（AGPL-3.0-or-later）：pnpm catalog、turbo、vite-plus(oxlint/oxfmt/vitest)、knip、`@t3-oss/env-core`、compose 本地 Postgres 18、CI + deploy-vps（先确认同 SHA CI 绿再部署）。
  - `C:\dev\CloudFlare-ImgBed`：deploy profiles / Worker+Server 双适配 / wrangler 生成 / CF 缓存策略思路。
  - `C:\dev\nonebot-plugin-fanqie-verify`：Taskfile 任务图、trace ID 贯穿、状态机/审计思路。
  - `C:\dev\viStudio-kit`：空目录。
- 组织旧仓库（已核对，只读克隆在 `C:\Users\admin\AppData\Local\Temp\opencode\inspect\`）：
  - `Axolotl-Update-Server`：Go + Gin + GORM + goose；`/latest`、`/api/versions*`、`/api/downloads/*`、`/dist/*`、GitHub Webhook 发布、管理 API、统计 API；文档 `docs/API.md`、`DISTRIBUTION.md`、`ANALYTICS.md`、`STATS_API.md`、`VALIDATION.md`；Go 测试用例是兼容验收基线。许可证版权保留（组织自有）。
  - `AxoAdmin`：Next.js + Supabase；公告 schema 在 `lib/announcements/schema.ts`，公开 route `app/api/public/announcements/route.ts`；更新管理代理白名单 `lib/api/update-server.ts`。
  - `Axolotl`（v1）：`apps/app-frontend/src/helpers/remote-announcements.ts` 的 `RemoteAnnouncement` 与 `parseAnnouncements` 约束；`RemoteAnnouncements.vue` 请求 `https://admin.axlmc.org/api/public/announcements?version=<v>&channel=stable|beta`（release→stable，beta→beta）。
  - `Project-Sundial`：`backend/owners/content/catalog/src/news.rs` + `news/body.rs` 新闻抓取与正文解析；`config/parameters.toml` 的 `NEWS ENDPOINT`（`https://net-secondary.web.minecraft-services.net/api/v1.0/en-us/search?pageSize=24&sortType=Recent&category=News&newsOnly=true&geography=USA`）与 `SITE`（`https://www.minecraft.net/en-us/articles`）；REUSE/SPDX/typos/editorconfig 规范；GPL-3.0-only（客户端仓库，与本仓 AGPL 独立）。
  - `oxynote/oxynote`：Apache-2.0；Go + chi + Postgres + better-auth + web(Nuxt)；文档/草稿/审批/MCP(`/api/mcp` OAuth bearer)/hooks/变量/数据源(Prometheus/Loki/SQL)；部署见其 `docker/prod`、`helm`。

## 2. 仓库布局

```text
axl-cloud-service/
├─ apps/
│  ├─ gateway/            Go + Echo    请求网关门禁与分类器（总路由）
│  ├─ updates/            Go + Echo    版本/制品/通道/分发计划/推荐解析/强更/撤回/发布编排 + legacy 更新 API
│  ├─ assets/             Go + Echo    源站 blob、清单、staging 校验、/dist 传输、保留清理、下架
│  ├─ mirrors/            Go + Echo    镜像注册/健康/动态选源/公开下载/故障换源/下架通知
│  ├─ security/           Go + Echo    安全清单/规则 DSL/签名/修订
│  ├─ analytics/          Go + Echo    访问事件摄入、汇总、报表、留存
│  ├─ news/               Go + Echo    Minecraft News 译文只读分发（公共数据源）
│  ├─ announcements/      Bun + Elysia 公告管理 + 公开 API（含旧客户端兼容）
│  └─ news-pipeline/      Bun + Elysia + worker：抓取 → 机翻 → 校验 → 发布
├─ packages/
│  ├─ contracts/          OpenAPI 3.1 + JSON Schema 源；TS 生成物
│  ├─ ts/service-kit/     Elysia 共享基架（@axl-cloud/service-kit）
│  ├─ ts/config/          tsconfig / oxlint / oxfmt / vitest 基线
│  ├─ go/servicekit/      Echo 共享基架（Go module）
│  └─ go/contracts/       OpenAPI 生成的 Go 类型
├─ deploy/                compose.prod、Dockerfile、Caddyfile、Oxynote 部署覆盖、观测配置
├─ docs/                  架构、ADR、兼容说明、Oxynote 约定、公共 API 文档、plans/
├─ scripts/               契约生成/漂移校验、提交检查
├─ compose.yaml           本地：Postgres 18 + 各服务
├─ go.work  turbo.json  pnpm-workspace.yaml  package.json  tsconfig.json
```

- 每个 Go/Bun 应用带最小 `package.json` 以便 Turbo 编排与缓存；根 `go.work` 统一 Go module。
- Go module 命名：`github.com/Axolotl-Launcher/axl-cloud-service/apps/<name>`、`.../packages/go/servicekit`、`.../packages/go/contracts`。
- 包名：`@axl-cloud/<name>`（TS）。
- 工具链锁定：node >= 26、pnpm 12、bun 1.5、go 1.27；`minimumReleaseAge: 2880`。
- Turbo 任务：`build / test / lint / typecheck / check / dev / db:migrate / contracts:check`。Go 应用在 `turbo.json` 的 inputs 显式包含 `$TURBO_ROOT$/packages/go/**` 等共享输入，`GO*`/`CGO_*` 走 `passThroughEnv`，`DATABASE_URL` 等走 `env`。
- 仓库规范：AGPL-3.0-or-later；SPDX 头；REUSE；`_typos.toml`；`.editorconfig`（4 空格 TS/Go 风格按语言、2 空格 json/yaml/toml）；提交 DCO `Signed-off-by`、GPG 签名、trailers 规范；AGENTS.md 英文。
- 提交用户名/签名沿用全局 git 配置，禁止编造 trailer。

## 3. 基础设施借用清单

| 来源                                  | 借用内容                                                                                                                                      | 落点                                        |
| ------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------- |
| `C:\dev\hataraku`                     | pnpm catalog、turbo 配置、vite-plus（oxlint/oxfmt/vitest）、knip、`@t3-oss/env-core`、compose Postgres 18、CI/deploy-vps 模式（同 SHA CI 绿） | 根配置、CI、部署、`ts/service-kit`          |
| `C:\dev\CloudFlare-ImgBed`            | deploy profiles、Worker+Server 适配、wrangler 生成、CF 缓存头思路                                                                             | `deploy/` 与缓存文档（按需启用边缘层）      |
| `C:\dev\nonebot-plugin-fanqie-verify` | Taskfile 任务图、trace ID 贯穿、状态机/审计思路                                                                                               | 任务脚本、news 管线与公告设计参考           |
| `Axolotl-Update-Server`               | 更新领域模型、`/latest` 规则、下载目录、`/dist` 分发保留、CF 校验、Webhook、统计口径、测试用例与文档                                          | `apps/updates`、`apps/assets`、契约与验收   |
| `AxoAdmin`                            | 公告 schema、公开接口过滤/排序/缓存头、审计、更新管理代理白名单                                                                               | `apps/announcements`、契约、RBAC 对接       |
| `Project-Sundial`                     | 新闻契约（`news.rs`/`body.rs`）、参数约定、REUSE/SPDX/typos/editorconfig、pnpm 冷却期                                                         | `apps/news`、`apps/news-pipeline`、仓库规范 |
| `Axolotl` v1                          | `RemoteAnnouncement` + `parseAnnouncements` 规则、旧公告请求方式                                                                              | 公告兼容层与黄金测试                        |
| `oxynote`                             | 中台部署清单（docker/helm）、审批/MCP/数据源能力                                                                                              | `deploy/oxynote`、`docs/oxynote.md`         |

## 4. 共享基架

### 4.1 TS `@axl-cloud/service-kit`（Elysia / Bun）

- `createService()`：`X-Request-ID` 透传/生成、结构化 JSON 日志（脱敏）、统一错误包 `{"error":{"code","message","request_id"}}`、`/healthz`、`/readyz`、`/metrics`（Prometheus 文本）、`/openapi`（`@elysiajs/openapi`）、安全头、按路由类 CORS/缓存/ETag 助手、优雅退出。
- 环境校验、Postgres + Drizzle + 内嵌迁移（后续阶段使用）、管理 Bearer（常量时间）、GitHub Webhook HMAC-SHA256（原始 body + 时间窗）、OIDC JWT 验签（后续阶段）。

### 4.2 Go `servicekit`（Echo v5）

- `servicekit.New(cfg)`：Echo 实例 + RequestID、Recover、slog JSON 访问日志（route class/upstream/status/耗时/字节）、超时、body 上限、可信代理真实 IP（CIDR 配置）、Cloudflare 回源门禁、管理 Bearer、Webhook HMAC 校验、统一错误包与错误处理、健康检查、独立内部端口 `/metrics`、优雅退出。
- 子包：`config`、`pgx`（后续）、`httpx`、`etag`/`range`、`ratelimit`、`testkit`。
- 统一错误包：`{"error":{"code": "...","message": "...","request_id": "..."}}`；请求 ID 头 `X-Request-ID`。

## 5. 契约与兼容性

- `packages/contracts` 为唯一事实源：OpenAPI 3.1 + JSON Schema；`openapi-typescript` 生成 TS，`oapi-codegen -generate types` 生成 Go；CI `contracts:check` 防漂移；测试用 kin-openapi 校验响应。
- 兼容基线：
  - 公告：`parseAnnouncements` 约束（≤200 条、id ≤100 唯一、title ≤120 非空、content ≤20000、summary ≤300、`modal|notification`、`low|normal|high|critical`、可解析 ISO 时间、`action_url` http/https 无凭据）；旧公开接口过滤/排序/缓存头与 AxoAdmin 一致；旧 channel 别名 `stable→release`。
  - 更新：`docs/API.md` 的 `/latest` 头/查询参数优先级、204、ETag/304、`Vary`、缓存、平台兼容（含 Windows x64/ARM64 回退）、下载目录排序与 `include_updater/include_revoked`；旧测试用例转验收。
  - 新闻：现有 `news.rs` 搜索响应与 `body.rs` 正文解析规则。

## 6. 服务设计

### 6.1 gateway（Go/Echo）

- 唯一公网入口，只做分类/门禁/转发，不做业务、不缓存响应体。
- 路由类（声明式表 + 单测）：
  - `announcements.public`：`/api/public/announcements`（旧）、`/v1/announcements`；GET/HEAD/OPTIONS；无鉴权、CORS `*`。
  - `announcements.admin`：`/v1/admin/announcements*`；管理类（JWT/角色）。
  - `updates.public`：`/latest`、`/api/versions*`、`/api/downloads/*`、`/api/health`、`/v1/updates/check`、`/v1/updates/recheck` 等；GET/POST 按契约；需要客户端声明头（服务校验）。
  - `updates.admin`：`/api/admin/*`、`/v1/admin/*`（updates）。
  - `updates.webhook`：`POST /api/webhooks/github`；限流 + 服务内 HMAC。
  - `assets.download`：`/dist/*`；GET/HEAD/OPTIONS；Cloudflare 回源门禁。
  - `downloads.public`：`/dl/{artifact}`、`/v1/downloads/resolve`；GET/HEAD；无鉴权、无客户端声明头。
  - `mirrors.agent`：`/v1/mirror-agent/*`；镜像 agent 令牌。
  - `security.public`：`/v1/security/feed`；GET/HEAD；仅要求来源 + 启动器版本声明。
  - `news.public`：`/v1/news/*`；GET/HEAD；CORS `*`。
  - 默认 404 JSON 错误包；方法不允许 405 + `Allow`。
- 中间件顺序：RequestID → Recover → 访问日志 → 真实 IP → 回源门禁 → body 上限 → 超时 → 分路由限流（429 + `Retry-After`）→ 鉴权 → 反向代理（去 hop-by-hop 头、`X-Request-ID` 透传、不盲重试）。
- 上游地址环境变量配置，启动/周期健康检查；不可达 502/503 错误包；指标按 `route_class/upstream/status` 打标。
- 域名：保留 `update.axlmc.org`、`dist.axlmc.org` 兼容旧客户端；规范入口 `api.axlmc.org`（可改）；`admin.axlmc.org` 仍为 AxoAdmin。

### 6.2 updates（Go/Echo）

- 版本生命周期：`draft → pending → published → revoked`（revoked 终态）；仅从未公开草稿可删；已公开版本保留历史，标题/说明可编辑（revision 递增，已获推荐用户下次检查可见，无需重下），制品不可替换（要求发新版本）。
- 通道：`release`、`beta`、`canary` 预置且可配置（`allows_prerelease`、别名 `stable→release`）；正式通道排除预发布；SemVer 2.0.0 比较忽略构建元数据，同通道不允许仅构建元数据不同的两个候选。
- 制品 `artifact`：version、platform、target_platforms、architecture、kind、variant、display_name、sort_order、is_public、filename、relative_path、size、sha256、signature、signature_filename、content_type、roles（updater/full/repair）、install_method（in_app_updater/external_installer/system_managed + 说明）。
- 分发计划 `plan`：版本 × 通道 × 平台 × 包型（+架构）；`normal_rate_bp`、`priority_rate_bp`、`paused`、不可变 `salt`；写时校验 `priority_rate_bp >= normal_rate_bp`；10000 = 全量，无等待期。
- 分桶：`bucket = HMAC-SHA256(plan.salt, install_id) mod 10000`；`bucket < rate_bp` 入选；比例扩大只增不减、缩小只减不增；暂停/未入选时解析器继续向下寻找适用全量版本。
- 客户端声明（`X-Axl-*` 或查询参数）：来源 `source`（auto/manual/…）、已安装版本、当前通道、OS、架构、包型、`install_id`、优先组 `priority`、语言 `lang`；缺失/非法 → 400 结构化错误（`missing_fields`/`invalid_fields`），不返回“已是最新”。
- 检查 `/v1/updates/check`：校验 → 候选（同通道、严格更高、制品就绪）→ 逐级分批资格 → 唯一最高适用版本；切通道不降级；系统管理包返回升级方式；响应含目标版本、标题/说明、大小、`force_update`、`upgrade_method`、制品及校验、`revision`、当前版本撤回提示、`repair` 帮助块。
- 安装前复核 `/v1/updates/recheck`：上下文 + 目标版本 + 制品哈希 → `installable` + 原因（`revoked`/`recommendation_changed`/`artifact_unavailable`/`unverifiable`）；失败或无法确认时客户端暂缓自动安装。
- 最低支持版本 `min_supported`（通道 × 安装目标）：当前 < 下限且目标存在健康全量修复包时 `force=true`；修复包失效则 `force=false` 并保留帮助/手动修复入口。
- 撤回：版本级全局（所有通道 plan 禁用、本站停推荐与下载、通知镜像下架、依赖它的强更暂停）；已安装用户收到风险提示（影响范围/修复建议）；只推荐更高修复版；撤回终态，后到任务不能使版本重新上线。
- 发布编排 worker：GitHub Release Webhook（HMAC、按 release_id 去重、稳定/授权测试构建规则）→ pending 草稿；就绪检查（包齐全、校验、必需任务、镜像可用）；插件任务表（`artifact.verify`、`mirror.publish`、`mirror.verify` 等，required/optional、日志、重试）；状态迁移前检查未撤回。
- legacy 兼容：`/latest`（`X-Axolotl-*` 头/查询参数）、`/api/versions*`、`/api/downloads/*`、`/api/admin/*` 白名单、`/api/health`；统计 API 在 M6 移植前可由网关代理旧服务。

### 6.3 assets（Go/Echo）

- 拥有 blob 目录 `DIST_ROOT` 与 `assets` schema，是二进制制品唯一写入者。
- 内部接口：`POST /internal/releases/{version}/stage`（按 updates 清单流式下载至 `.staging/`、校验大小/SHA-256、原子移动、已存在文件必须一致、失败回滚）；清理/保留（Release/Beta 各留最近 3 个 published 版本的本地文件，不删元数据、不删未知文件、revoked 不参与自动清理）；显式删除/下架。
- 公开 `/dist/:version/:filename`：CF 回源门禁 → 清单校验（published/revoked 且公开制品或签名）→ 本地文件（GET/HEAD/OPTIONS、强 ETag 基于 SHA-256、Range/If-Range、416、`immutable` 长缓存）→ 缺失且已发布已知制品 302 GitHub Release（不透传查询参数）→ 其余 404；路径穿越防护、流式发送。

### 6.4 mirrors（Go/Echo）

- 镜像注册表：受管镜像（agent）与静态镜像；地区/运营商(ASN)/权重/容量/状态；健康探测与镜像上报；每制品同步状态 `mirror_artifact`（pending/available/failed/purged）。
- 公开下载：`/dl/{artifact}` 或版本化永久链接，无登录/预检/启动器声明头；浏览器 302 到最佳源或流式；`/v1/downloads/resolve` 返回候选源列表（按 GeoIP/ASN/健康/权重排序）供启动器故障切换；全部不可用 → 503 `download_sources_unavailable` + `Retry-After`。
- 推荐与下载解耦：分批/暂停只影响推荐；published 且未撤回的公开制品均可手动下载；撤回则本站停止分发并通知受管镜像下架、跟踪确认。
- 镜像 agent 协议：拉取签名清单、心跳/健康、同步进度、下架指令/确认。

### 6.5 security（Go/Echo）

- `GET /v1/security/feed`：只需来源 + 启动器版本声明（`X-Axl-Source` + `X-Axl-Launcher-Version` 或查询参数）；不依赖更新检查/自动更新；Ed25519 签名规则包（`key_id`、`rules_revision`、`issued_at`）。
- 规则 DSL：组件（minecraft、loader{type,version}、mod{id,version}）精确版本/范围/组合（allOf/anyOf/not + 例外）；动作 `warn`/`block_install`/`block_launch`；安全公告（标题、影响范围、修复建议、引用）+ 推荐修复版本；规则可修订/撤销（误报纠正）。
- 修复提示结构化：需禁用组件 id、恢复信息、整合包锁定升级提示；客户端在用户同意后备份/禁用/恢复。
- 本仓交付规则 Schema、语义规范、共享测试向量、签名密钥管理；管理 API 需 `security` 角色 + 审计。

### 6.6 announcements（Bun/Elysia）

- 旧兼容：`GET /api/public/announcements?version=&channel=stable|beta` → `{"announcements":[...]}`，字段 `id,title,summary,content,type,priority,starts_at,ends_at,target_version,target_channel,action_label,action_url,published_at,updated_at`；过滤/排序/≤200/缓存头/CORS 与 AxoAdmin 一致。
- 规范面 `/v1/announcements`：ETag/304、较短缓存（`s-maxage=300`）；`channel` 接受 `release|stable` 归一化；返回 `revision`、`notify_revision`、`available_languages` 等。
- 内容：Markdown 子集 + 内嵌图片 + 多链接/动作（服务端清洗，链接仅 http/https 无凭据）；旧字段继续输出。
- 定向：通道、当前版本范围、平台、包型、实际推荐版本、或全体；推荐版本通过 updates 内部解析接口按同一 `install_id` 计算（带缓存；解析不可用时依赖推荐版本的公告不展示，其余照常）。
- 排期/状态：立即/定时生效、到期隐藏、修改正文、提前下架；位置 `banner`/`list`。
- 多语言：`announcement_translation`（lang、title、summary、content、actions），按语言偏好回退默认。
- 已读稳定：`revision` 每次编辑递增，`notify_revision` 仅“需提醒修改”递增；客户端按 `(id, notify_revision)` 记已读。
- 管理 API `/v1/admin/announcements`：CRUD、发布/归档、排期、审计、乐观锁 `If-Match`。
- Oxynote 同步 worker：公告在 Oxynote 按模板起草/评审/批准，worker 周期拉取（MCP/HTTP API，OAuth 服务账号）按文档 ID 幂等映射 `source=oxynote`；非法文档记录拒绝原因；`source=native` 记录只由管理 API 管。
- 迁移：Supabase `announcements` 导出幂等导入；AxoAdmin 公开 route 改为代理新服务。

### 6.7 analytics（Go/Echo）

- 事件由各服务经 servicekit 异步批量发送到 analytics 内部摄入接口；字段白名单：时间、服务、路由类（`update_check`/`download_resolve`/`download_fetch`/`security_fetch`/`announcement_fetch`/other）、结果与失败原因、状态、耗时、字节、调用来源、启动器版本、通道、平台、架构、包型、UA、客户端标识哈希、每日轮换盐 IP 哈希、`inconsistent` 标记、request_id；不存完整 URL/查询串/请求体/凭据。
- 报表 API：分路由类访问趋势与失败；客户端分布；每日独立出口 IP（明确区分出口数/检查次数/用户数）；维度筛选。
- 原始 IP/UA 明文短保留（默认 14 天，可配）且需 `analytics.raw` 权限并审计；聚合长期保留。
- 限流（网关按路由类）：更新检查按 `install_id` 限流 + 每 IP/网段宽松突发额度适配 NAT/校园网；超限只对检查路由 429 + `Retry-After`；下载解析/下载与安全清单独立额度。
- RBAC：`release`、`announcement`、`security`、`analytics`、`analytics.raw`、`admin`；OIDC/Access JWT 验签 + 角色映射；审计追加写（操作者、角色、时间、资源、前后差异、request_id）；`revision` + `If-Match` 不匹配 409 冲突提示。

### 6.8 news + news-pipeline

- `news-pipeline`（Bun/Elysia + 定时 worker）：抓取上游新闻搜索与文章页（条件请求、带联系方式 UA），按 `body.rs` 规则归一化，保存 `source_hash`；provider 抽象翻译（OpenAI 兼容/Anthropic 适配器），提示词版本化，zh-CN 术语表 `glossary/zh-CN.json`；块级翻译保持结构；校验链接/图片 URL 集合、代码块、长度比、残留英文比例，异常有限重试后跳过并告警。
- 机翻直接发布，标注机器翻译（模型、提示词版本、时间、免责声明）；上游变化以新 revision 覆盖并保留旧版可回滚；内部管理接口人工修订/撤下；成本护栏（每轮文章数、token 预算、未变块缓存）。
- 调度约 15–30 分钟；CLI `sync`/`backfill`/`retranslate <id>`/`dry-run`；只通过 news 内部发布接口写入。
- `news`（Go/Echo，公共只读）：`/v1/news/feed`（分页 cursor）、`/v1/news/articles/{id}?lang=zh-CN`（正文+来源署名+原文链接+翻译声明+revision）、`/v1/news/changes?since=`（增量变更流）；ETag + `Cache-Control: public, max-age=300, s-maxage=3600, stale-while-revalidate=86400`、CORS `*`、无鉴权；保留原文链接/作者/原图 URL，不转存原图，附非官方翻译声明。
- 可选上游形状兼容层（feed 搜索 JSON + 原文 HTML 入口），让 Project-Sundial 先只改参数即可切译文源。

### 6.9 Oxynote 中台

- 自托管（docker/helm，锁定版本/digest），内部域名 + Cloudflare Access/OIDC；独立 Postgres 库与 S3 兼容存储；不接入公共网关。
- 用途：公告/发布说明起草审批（同步进公告服务）；runbook、发布清单、故障复盘与 Prometheus/Loki 实时看板；术语表/翻译规范/管线运维文档；MCP 供 agent 协助。
- 集成契约 `docs/oxynote.md`：模板、标签、审批状态、文档 ID 映射、同步审计；M2 先 spike 验证已批准内容读取方式与鉴权；不可用则定时同步 + 手动触发，管理 API 兜底。

## 7. 里程碑

| 阶段                        | 交付                                                                                                                          | 退出标准                                                                                            |
| --------------------------- | ----------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------- |
| M0 仓库与骨架               | SHA-256 仓库创建与推送、治理文件、turbo/pnpm/go.work、Elysia/Echo service-kit、contracts 骨架、CI、本地 compose               | 本地与 CI `turbo run check` 全绿；远程对象 ID 为 SHA-256                                            |
| M1 网关 + 客户端契约 + 限流 | 网关分类表/门禁/错误包/请求 ID/指标/分路由限流；客户端声明头契约；旧服务代理兼容                                              | 旧端点经网关行为不变；声明头与限流测试通过                                                          |
| M2 公告完整版 + Oxynote     | 公告富文本/定向/排期/位置/多语言/revision/旧兼容/迁移；Oxynote 部署+模板+同步 worker+指标日志接入                             | 旧客户端解析器黄金测试通过；Oxynote 审批后自动可见；新旧字段对比无回归                              |
| M3 更新核心                 | 版本/制品/通道/plan/稳定分桶/推荐解析/强更与修复包门控/撤回/复核/legacy `/latest`；推荐版本谓词接入公告                       | 分桶单调与稳定性测试、SemVer 与平台兼容验收、旧 `/latest` 对比测试通过                              |
| M4 发布编排 + 下载与镜像    | GitHub Webhook 草稿与去重、就绪检查、插件任务与重试、撤回保护；assets 源站；mirrors 注册/健康/选源/公开下载/故障换源/下架通知 | 发布→就绪→任务→撤回全链路集成测试；镜像故障切换与 Range/302 黄金测试；影子对比后切换 `/dist` 与下载 |
| M5 安全清单                 | security 规则 DSL/签名/公开 feed/管理 API/修订撤销/测试向量                                                                   | 规则评估共享向量全过；签名校验；误报撤销用例通过                                                    |
| M6 统计与权限               | analytics 采集/汇总/报表/留存与原始权限；RBAC 角色映射；审计差异；If-Match 冲突；NAT 限流验证                                 | 三类访问与失败分开统计；独立出口计数口径正确；越权/冲突/审计用例通过                                |
| M7 MC News + 生产切换下线   | news-pipeline 机翻直发与 news 只读服务、兼容适配；Cloudflare/DNS/备份/告警/runbook；下线旧更新服务与 Supabase 公告库          | 新闻 API 契约与社区文档就绪；生产观察期无回归；旧服务无调用方后下线                                 |

## 8. 验证

- 单元/表驱动测试 + Postgres 集成测试；Go `-race`；Bun 测试。
- 契约测试：真实响应按 OpenAPI 校验，`contracts:check` 防漂移；旧客户端约束与旧更新服务测试用例为黄金基线；`/dist` 路径穿越模糊、HMAC/鉴权绕过测试。
- 端到端：compose 起全栈，经 gateway 走通公告、`/latest`、下载目录、`/dist` Range/302、news feed/article；迁移数量与校验和核对；切换前影子/对比请求。
- 分桶单调性测试：同一 `install_id` 扩比例必保留、缩小只减不增、与 IP/UA 无关；规则评估共享向量；签名与验签测试。

## 9. 风险与待用户提供的输入

- Supabase 导出凭据或 CSV、现有生产公告/版本快照、Cloudflare/DNS 权限、VPS 部署访问与现有服务 env（Webhook secret 等）、规范域名是否 `api.axlmc.org`、翻译模型 provider 与 API key/预算。
- Oxynote 已批准内容读取方式需 M2 spike 验证；失败用轮询 + 手动触发兜底。
- Minecraft News 译文标注非官方机器翻译、保留原文链接/署名、不转存原图、准备撤下流程。
- AxoAdmin 界面、赞助商/遥测模块、Project-Sundial 客户端改动不在本仓首期实现内（只提供契约、兼容端点与配置说明）。
- 重新授权旧更新服务代码前核对贡献者记录。

## 10. 实施记录

- 2026-12-31：完成规划归档；完成 **M0**（提交 `1d6d3271`）：SHA-256 仓库创建并推送、治理/SPDX/REUSE/typos/CI、pnpm+Turbo+go.work 工作区、本地 Postgres compose、Go Echo `servicekit`、TS Elysia `service-kit`、OpenAPI 3.1 契约（announcements/updates/downloads/security/news/analytics）与 TS/Go 代码生成、旧服务兼容契约 `docs/compat/legacy-contracts.md`。
- 2026-12-31：并行推进 M1–M3 首轮：`apps/gateway`（路由分类/门禁/限流/反向代理）、`apps/announcements`（公告服务核心：旧兼容 + v1 定向/多语言/修订/管理 API/存储）、`apps/updates`（更新核心：通道/版本/制品/分发计划/稳定分桶/推荐解析/强更与修复包门控/撤回/复核/legacy 更新 API/管理 API）。
- 2027-01-01：完成 **M1** `apps/gateway`（分类/门禁/按路由类限流与超时/反向代理，173 项测试）、**M2 核心** `apps/announcements`（旧接口兼容、v1 定向/多语言/修订、安全 Markdown、管理 API If-Match/审计、内存+Postgres 仓储，80 项测试）、**M3 核心** `apps/updates`（通道/版本/制品/分发计划/稳定分桶/推荐解析/强更与修复包门控/撤回/复核/legacy `/latest` 与下载目录/管理 API，92 项测试）。Webhook/发布编排、stats API 为 501 桩，留待 M4/M6。
- 2027-01-01：完成 M4–M7 服务实现：`apps/assets`（staging 校验回滚、`/dist/*` Range/ETag/302/Cloudflare 门禁、保留/撤回/恢复/删除）、`apps/mirrors`（镜像注册与令牌、心跳/清单/下架确认、Ed25519 清单签名、地区/ASN/权重选源、`/v1/downloads/resolve`、`/dl/{id}`）、`apps/security`（Ed25519 规范化签名 feed、规则 DSL 与 29 条共享评估向量、管理 API/误报撤销）、`apps/analytics`（事件摄入、日汇总、每日轮换盐 IP 哈希、原始明细短保留与审计、报表 API）、`apps/news`（内部发布/撤下/回滚、公开 feed/article/changes、ETag/缓存/CORS）、`apps/news-pipeline`（抓取→机翻→结构校验→直接发布，OpenAI 兼容/Mock provider、预算护栏、运维 API/CLI/调度）、`updates` 发布编排/Webhook/任务/内部接口、网关统计埋点。补齐 `deploy/`（Go/Bun Dockerfile、compose、Postgres 分角色初始化、Caddy、Prometheus/Loki/Alloy、Oxynote 接入说明）。
- 2027-01-01：全量 `pnpm check` 通过（announcements 80、gateway 215、updates 128、security 188、analytics 131、news-pipeline 95、service-kit 77、contracts 46 等）；REUSE/typos/SPDX/格式检查通过。Postgres 集成测试因本机无 Docker 守护进程跳过（`TEST_POSTGRES_URL` 未设置）。
- 2027-01-01：网关新增 `mirrors.admin` 路由类；部署配置改为每服务独立管理令牌（公告/更新/镜像/安全/统计分权）与独立 `ANALYTICS_RAW_TOKEN`。
- 2027-01-01：本地内存存储全栈冒烟通过（gateway + 8 个服务同机启动，经网关走通公告创建/发布/旧兼容与 v1 定向、更新检查与旧 `/latest`、安全公告/规则/签名 feed、新闻发布/读取、镜像创建、`/dist` 404、405 + Allow、统计事件聚合与 raw 权限；全部断言通过）。
- 2027-01-01：Docker 就绪后启用真实 Postgres 18 集成测试，修复暴露的问题：Go 各服务 goose 版本表按 schema 隔离（`<schema>.goose_db_version`）并预建 schema；`security` 的 `references` 保留字列改为 `reference_urls`；`news` advisory lock key 去除 NUL 字节、可空字段改用显式 NULL 参数；`announcements` Postgres 仓库 JSONB 参数改用 `tx.json(...)` 避免双重编码。6 个 Go 服务 + announcements 的 Postgres 集成测试全部通过；CI 增加 Postgres 18 service 并在 `TEST_DATABASE_URL` 下运行测试。
- 2027-01-01：完成 Oxynote 中台接入：启动开发实例（`oxynote-dev`，端口 8080，复用 `oxynote_data` 卷，`OXYNOTE_PUBLIC_URL=http://localhost:8080` 启用 MCP，默认账密）；实测 MCP OAuth（native 动态客户端 + PKCE + 同意 + token）与 `list_documents`/`get_document`；`announcements` 新增 Oxynote 同步 worker（MCP SSE 客户端、XML→Markdown、`<pre language="axl-announcement">` 元数据、默认分支=审批发布、创建/更新/撤回、通知修订语义、内部触发/状态端点与 CLI）；`docs/oxynote.md` 记录完整约定。
- 2027-01-01：Docker 部署验证：修复 `deploy/compose.yaml` 的 Postgres 18 数据卷挂载路径（`/var/lib/postgresql`）；因 Docker Hub 基础镜像拉取极慢，使用本机交叉编译的 Linux Go 二进制 + 本地 `alpine` 构建本地镜像，配合 compose 覆盖文件跑通容器栈（Postgres 18 分角色初始化脚本、各服务独立 schema 与 `<schema>.goose_db_version`、网关经容器网络访问各服务、announcements 进程连容器内 Postgres 并完成 Oxynote 同步状态检查），25 项 compose 冒烟断言全部通过；`axl-cloud` 栈已清理，`oxynote-dev` 开发实例保留运行。
- 2027-01-01：按用户决定移除 Oxynote：删除 announcements 的 Oxynote 同步 worker/MCP 客户端/XML 转换/CLI/`/internal/oxynote/*`/配置/测试，移除 `announcements` 迁移中的 `source`/`source_ref`；删除 `docs/oxynote.md`、`deploy/oxynote/`、`OXYNOTE_*` 环境变量与 `oxynote-dev` 容器/卷/镜像；新增 ADR 0002。观测 overlay 新增 Grafana（provisioned Prometheus/Loki 数据源 + `Axolotl Cloud Overview` 起始看板，loopback 端口 + 管理员口令）；AxoAdmin 仓库改造公告页：后端从 Supabase 切到 announcements 管理 API，并扩展表单暴露 placements、多语言、版本区间/平台/包型定向、`notify_on_edit`。
- 2027-01-01：Grafana 镜像切换到持续维护的 `grafana/grafana`（`grafana/grafana-oss` 自 12.4.0 起停止更新）；用仓库 provisioning 实测通过（主机二进制与 Docker `grafana/grafana:latest` 13.4.1 两种方式各 12 项检查全过：数据源健康、Prometheus 抓取 7 个 Go 服务、网关请求/时延面板查询、Loki 日志查询、`Axolotl Cloud Overview` 看板加载）。
- 2027-01-01：完成 OIDC/Access JWT 角色分权：Go servicekit 新增 `RequireRoles`（RS/ES/EdDSA JWT、JWKS/发现缓存、角色声明映射/默认角色、`admin` 通配）并接入 updates(`release`)/security(`security`)/analytics(`analytics`/`analytics.raw`)/mirrors(`mirrors`)；TS service-kit 用 `jose` 实现同等能力并接入 announcements(`announcement`)；静态 `ADMIN_TOKEN` 保留为兜底，OIDC 身份作为审计操作者；deploy compose/.env.example 增加 OIDC 变量。AxoAdmin PR #1 按 Qodo 审查修复 7 项问题（公开接口 304、筛选竞态、迁移脚本码点长度/严格 SemVer/跳过计数/完整预览/幂等状态与对账、恢复 Supabase 迁移；提交 `8022c76`）。
- 2027-01-01：镜像仓库网络恢复后完成真实镜像构建与 Docker 全栈验证：补齐 7 个 Go 服务 Linux 交叉构建所需 `go.sum`；修复 `Dockerfile.bun`（Node 26 无 corepack→`npm i -g pnpm`、始终创建 `/out/glossary`、`/data` 属主）与 `Dockerfile.go`（`/data/dist` 属主供 dist 卷、GOPROXY 多源管道回退与模块/构建缓存挂载）；修复 observability overlay 的项目名/网络合并、单文件 bind mount 改为目录挂载（`deploy/caddy/Caddyfile`、`deploy/observability/prometheus/`、`deploy/observability/alloy/`）、OIDC 环境变量默认空值不再误启用 OIDC、Caddyfile 去掉空 email 必填、Alloy Docker 发现 relabel 与仅运行容器过滤。全栈 15 容器（含 Caddy/observability）拉起后 25 项冒烟全部通过，Grafana 12 项验证（含 Alloy 日志入库）全部通过；验证栈已清理。
- 待办/下一步：合并 AxoAdmin PR #1 并在 Vercel 配置 `ANNOUNCEMENTS_ORIGIN`/`ANNOUNCEMENTS_ADMIN_TOKEN`、按 README 迁移 Supabase 公告；生产环境配置 OIDC 或继续使用每服务静态令牌；按 `docs/runbooks/production-cutover.md` 执行切换演练。

### 交付现状（供后续子代理定位）

- 契约源：`packages/contracts/spec/*.yaml`；生成物：`packages/contracts/src/generated/*.ts`、`packages/go/contracts/gen/*.gen.go`；生成脚本 `packages/contracts/scripts/generate.ts`（`--check` 防漂移）。
- 共享基架：`packages/go/servicekit`（Echo v5，含 `ratelimit`/`etag`/`httprange` 子包）；`packages/ts/service-kit`（Elysia，`createService`、错误包、ETag/CORS/鉴权/限流/指标/OpenAPI）。
- 根命令：`pnpm check`（契约检查 + 全部包 check）、`pnpm build`、`pnpm test`、`pnpm run repo:spdx`、`pnpm run fmt:check`、`pnpm run repo:lint`；`reuse lint` 与 `typos` 已通过。
