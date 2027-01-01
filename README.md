# axl-cloud-service

围绕 [Project-Sundial](https://github.com/Axolotl-Launcher/Project-Sundial) 的 Axolotl Launcher 官方云生态单体多包仓库：公告、更新元数据与发布编排、二进制分发、镜像选源、安全清单、访问统计、Minecraft News 译文分发与统一请求网关。

- 许可证：[AGPL-3.0-or-later](LICENSE)
- 语言分工：**Bun + Elysia** 负责控制面（公告、新闻翻译管线），**Go + Echo** 负责数据面（网关、更新、分发、镜像、安全清单、统计、新闻只读分发）。
- 内容编辑：公告、更新管理与统计由集群内的 **AxoAdmin**（`apps/axoadmin`，Next.js）提供，不再依赖 Vercel/Supabase。
- 蓝绿切换：gateway 通过热加载的 `deploy/routing/routing.json` 按路由类在 `legacy`（旧服务）与 `new`（集群服务）间切换并逐类回滚（`deploy/scripts/route.mjs`）。
- 观测：Prometheus + Loki + Alloy + **Grafana**（`deploy/observability/`）。

## 仓库结构

```text
apps/                     可部署服务（每个目录带 package.json 供 turbo 编排）
  gateway/                Go + Echo    请求网关门禁与分类器（总路由）
  updates/                Go + Echo    版本/通道/分发计划/推荐解析/强更/撤回/发布编排
  assets/                 Go + Echo    源站 blob、staging 校验、/dist 传输、保留清理
  mirrors/                Go + Echo    镜像注册、健康、动态选源、公开下载
  security/               Go + Echo    安全清单、规则 DSL、签名
  analytics/              Go + Echo    访问事件、汇总报表、留存
  news/                   Go + Echo    Minecraft News 译文只读分发
  announcements/          Bun + Elysia 公告管理与公开 API（兼容旧客户端）
  axoadmin/               Next.js      集群内管理后台（公告/更新/统计/审计）
  news-pipeline/          Bun + Elysia 抓取 → 机翻 → 校验 → 发布
packages/
  contracts/              OpenAPI 3.1 + JSON Schema 源与生成物
  ts/service-kit/         Elysia 共享基架
  go/servicekit/          Echo 共享基架
  go/contracts/           OpenAPI 生成的 Go 类型
deploy/                   生产 compose、Dockerfile、路由切换脚本与观测配置
docs/                     架构/ADR、契约、兼容说明、切换 runbook 与规划归档
scripts/                  仓库检查与契约脚本
```

完整规划归档在 [`docs/plans/2026-12-31-axl-cloud-service-plan.md`](docs/plans/2026-12-31-axl-cloud-service-plan.md)。

生产发布、流量排障和恢复见 [Rainyun 运维手册](docs/runbooks/rainyun-operations.md)。

## 本地开发

前置：Node.js 26、pnpm 12、Bun 1.5、Go 1.27、Docker（本地 Postgres）。

```powershell
pnpm install
docker compose up -d db
pnpm check          # 契约检查 + 所有包的 check 任务
pnpm build          # 构建所有包与服务
pnpm test           # 测试
```

常用筛选：

```powershell
pnpm turbo run check --filter=@axl-cloud/service-kit
pnpm turbo run check --filter=./packages/go/servicekit
```

## 规范

- 每个文件带 SPDX 头：`SPDX-FileCopyrightText: 2026 Axolotl Team` 与 `SPDX-License-Identifier: AGPL-3.0-or-later`（无法写注释的格式在 `REUSE.toml` 标注）。
- 提交带 DCO `Signed-off-by`，带 GPG 签名；trailer 规则见 `AGENTS.md`。
- 禁止在源码、测试与文档中硬编码真实密钥；只用 `.env.example` 说明变量。
- 面向客户端的旧契约（v1 公告、`/latest`、`/api/downloads/*`、`/dist/*`）必须保持向后兼容；新能力放 `/v1/*`。
