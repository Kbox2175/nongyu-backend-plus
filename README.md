# nongyu-backend-plus

新农屿后端的 Go 服务。**独立于旧农屿（`nongyu-system` monorepo）的全新仓库**，不复用旧后端代码、表结构与部署链路。本仓承载**多个业务 effort**（WebVPN 能力重写、身份域/平台底座、六类常见功能），每个 effort 各自有 PRD / Spec，见 [`docs/specs/`](docs/specs/)。

## 状态

已承载身份、内容（帖子/公告/统一内容流/好友/实时聊天/活动/二维码）、消息、埋点、皮肤、教务、二课、校内网站、学工、校内状态、应用发布、新手引导、运维等多个业务域，
各域自带 handler / service / 仓储接口；`migrations/` 下的 SQL（当前 43 个）是建表形状的**唯一权威源**。
`GET /healthz` 只报进程存活，依赖状态看 `GET /status`。

### 业务域一览

| 域 | 路径 | 承载内容 |
| --- | --- | --- |
| 身份 | `internal/identity/` | 登录（学校认证/密码/邮箱验证码/身份证）、会话、账号自助（设备/邮箱/密码/冻结/注销）、用户管理端、公开农屿资料/公开字段开关、用户与群搜索、用户级匿名模式；拆分「学校的我」与「农屿的我」 |
| 内容·帖子 | `internal/content/post/` | 公告外的帖子：类型规则、匿名发布、机器审核与管理员审核/驳回原因、附件（含 text/plain）、评价、获赞/收藏汇总与明细、帖子搜索 |
| 内容·公告 | `internal/content/announcement/` | 公告发布与可见范围 |
| 内容·内容流 | `internal/content/feed/` | 帖子/公告/二课活动统一流；写侧双写、热度与用户亲和度排序、隐私边界、二课回灌配方/票据与污染防护、活动详情补全、管理端内容管理 |
| 内容·社交 | `internal/content/friend/`、`chat/`、`qr/` | 好友关系、实时聊天（WebSocket 收发/已读/同步补发）、群管理（管理员/禁言/转让/解散/改资料/加入策略）、入群申请审批、敏感词审核、2 分钟消息撤回、二维码签发/解析与扫码加群 |
| 内容·活动 | `internal/content/activity/` | 农屿活动页（dist 托管 + 动态临时表）及管理端 |
| 消息 | `internal/message/` | 站内信、通知、未读数 |
| 埋点 | `internal/extras/track/` | 用户行为事件 |
| 皮肤 | `internal/skin/` | 皮肤包上传、激活、下载 |
| 教务 | `internal/school/jiaowu/` | 课程表、成绩七范围、考试、排名、评教等（按 `dataType`）；L2 缓存持久层、出站限流、tgt 失效重登信号、缓存按参数分键 |
| 二课 | `internal/school/secondclass/` | 配方下发（主配方 `getUserSchoolActList` + `getActDetail`）、缓存回传、i川农 token 托管、历史数据回灌/导库 |
| 校内网站 | `internal/school/sites/` | 校内站点清单 + 服务端 cookie 链路 |
| 任务/学工 | `internal/school/tasks/`、`xsgz/` | 课程任务、学工档案同步 |
| 门禁/考勤 | `internal/school/presence/`、`cas/`、`schoolauth/` | 校内状态、CAS、学校认证适配 |
| 扩展 | `internal/extras/` | 关于页（发布新版本自动写 `/about/history`）、新手引导（guides）、高德密钥池、教室底图、安装包发布（整包 + 增量补丁）、**发布产物下载**、天气 |
| 运维 | `internal/ops/` | 审计查询、配置查看、运行时配置热改、**容器运维**（状态/日志/重启） |

### 2026-12 主要更新（相对上次 README 实质更新）

- 新增好友/实时聊天域：WebSocket 发消息与已读、群管理与入群审批、敏感词审核、消息撤回、二维码加群。
- 新增统一内容流（feed）：帖子/公告/二课活动双写进流，热度与用户画像亲和度排序、隐私边界、回灌票据与污染防护、活动详情补全。
- 帖子能力扩展：类型规则、匿名发布、机器审核转待审、管理端审核/驳回原因、编辑重审、评价、获赞/收藏、搜索、附件白名单。
- 新增农屿活动域（dist 托管 + 动态临时表）、新手引导配置域（`/guides/:key`）。
- 身份与社交资料：学校/农屿双接口、公开资料与公开字段开关、用户/群搜索与可被搜索开关、完全匿名模式、多设备在线。
- 教务：L2 缓存持久层（Redis 丢失不必重取）、按用户/全局出站限流、换票被拒标记 tgt 失效并提示重登、缓存键带请求参数；二课主配方升级并修复整数 id 回传。
- 应用发布：`/releases/android/latest` 支持 `currentVersionCode` 命中直达增量补丁；服务器侧发布为最近 K=10 个旧版本生成 hdiffpatch 补丁（补丁 ≥65% 整包跳过，客户端失败回退全量），提供管理端补丁上传/删除。


## 技术选型

| 项 | 值 |
| --- | --- |
| 语言 | Go 1.26 |
| HTTP 框架 | Gin |
| 架构 | **模块化单体**（一个仓库 / 一个 module / 一个进程，内部按业务域分包 + 域内 `store/` 分层） |
| 配置 | 环境变量（见 `.env.example`） |
| 存储 | 按 `DATABASE_URL` / `REDIS_ADDR` 等配置切换：配了走 Postgres / Redis 实现，未配退化为进程内存（**显式告警**，不静默降级）；切换点集中在 `internal/app/repos.go` |

## 目录结构

```
nongyu-backend-plus/
├── cmd/server/            # 唯一入口：装配 + 启动 + 优雅关停
├── internal/
│   ├── app/               # 装配层（composition root）：依赖注入只在这里
│   │   ├── notify/        # 跨域编排单元（通知派生）
│   │   ├── bridge/        # 跨域适配器：把 A 域接口接成 B 域要求的形状
│   │   ├── httpserver/    # HTTP 外壳：超时配置、/status 观测、请求签名接线
│   │   ├── clickdedup/    # 互动计数防刷
│   │   ├── profilecache/  # 用户画像短缓存
│   │   └── purger/        # 后台清理任务
│   ├── config/            # 环境变量读取与校验（见 .env.example，53 变量）
│   ├── server/            # Gin 适配层：路由、中间件、/healthz、/status、请求签名
│   ├── apperr/            # 统一业务错误码与 HTTP 映射（apperr.Errorf / WriteGin）
│   ├── pagination/        # 游标分页（afterId 风格）公共实现
│   ├── platform/          # 最底层通用能力，零业务域依赖
│   │   ├── model/         # 零依赖叶子包：共享值类型（User/Session/TicketRef）+ 哨兵错误
│   │   ├── biztime/       # 业务时区/时间处理
│   │   ├── pg/            # Postgres：迁移、测试 schema、身份仓储、DDL 工具、学工档案落库
│   │   ├── redis/         # Redis：票据存储、会话热副本、连接选项
│   │   ├── cache/         # 通用缓存：穿透/雪崩/击穿/降级 + 熔断 + 幂等锁
│   │   ├── mail/          # 邮件投递、验证码存储、审计落库与查询
│   │   ├── objectstore/   # 对象存储（MinIO）实现
│   │   └── （根）         # 契约接口、类型别名转发、AES/时钟/HTTPDoer/Mock 替身
│   ├── identity/          # 身份域（flow 编排、login、session、user + store/）
│   ├── content/           # 内容域：post / announcement / feed / friend / chat / activity / qr
│   ├── message/           # 消息域（含 store/）
│   ├── skin/              # 皮肤包域（含 store/）
│   ├── ops/               # 运维域：审计、配置、运行时配置（rtconfig/）、容器运维（dockerops/）
│   ├── extras/            # 扩展域：about / apikey / classroom / guides / publish / release / track / weather
│   └── school/            # 校内能力：jiaowu / secondclass / sites / tasks / xsgz / presence / cas / schoolauth
├── migrations/            # schema 变更（单向有序；启动时幂等执行；当前 43 个 SQL）
│   └── migrations.go      # //go:embed *.sql，权威 DDL 的唯一来源
├── deploy/                # 部署流水线与服务器脚本（Gitee Go / Dockerfile / compose / registry 兜底）
├── tools/                 # 端到端验证脚本（//go:build ignore，go run 手动执行）
├── docs/
│   ├── specs/             # 规格文档（SDD：PRD → Spec → 编码）
│   ├── tech/              # 技术方案、契约与决策记录
│   ├── adr/               # 架构决策记录
│   ├── research/          # 调研记录
│   └── plans/             # 实施计划（需要时）
├── go.mod / go.sum
├── Makefile / scripts/dev-start.{sh,ps1,bat}   # 常用命令；本机启动脚本（读 .env + 探测）
├── .env.example           # 配置模板（53 变量全量，真实值不入库）
└── README.md
```

> 目录分层判据（2026-11 结构整改后）：
> - **域根**：实体 + 仓储接口 + 业务规则，不含 SQL、不含 `gin`；
> - **`<域>/store/`**：该域的 Postgres / 内存实现，可 import 域根，域根不能反向 import 它；
> - **`app/`**：只做「构造具体实现 → 注入接口」的接线，不写业务判断。

## 架构约束（长期不可破）

1. **业务域之间不互相 import**，协作统一走 `internal/app` 装配层编排。
2. **业务域只依赖 `internal/platform` 定义的接口**，不直接 import 数据库驱动、S3 SDK 等具体实现。
3. **进程无状态**：状态全部外置（DB / 缓存 / 对象存储），以便水平扩副本。
4. `internal/<业务域>` 内部自带 handler / service / repo 接口；**存储实现放该域的 `store/` 子包**，
   不得放在 `internal/platform` 下——platform 是最底层，不能反向依赖业务域。
   （历史上曾放 `platform/pgstore`，已按域拆走；`internal/architecture/` 有守卫测试锁住这条。）
5. 不提前建 `pkg/utils`、`common` 这类垃圾场包；确有跨项目复用需求时再开 `pkg/`。

## 本地运行

```bash
# 依赖
go mod tidy
```

**必须用官方脚本启动**（读 `.env` → 起进程 → 装配摘要 → 探测端点，Windows/macOS/Linux 都有）：

```bash
scripts/dev-start.sh      # macOS / Linux
scripts/dev-start.ps1     # Windows PowerShell
scripts/dev-start.bat     # Windows cmd
```

> **不要自己拼 `go run ./cmd/server` 或另写启动脚本**：`go run` 不读 `.env`，
> 漏掉 `AUTH_KEY` 会让认证中间件不启用（日志「认证中间件未启用」），
> 所有会话变 401、App 被打回登录页。端口也由 `.env` 的 `ADDR` 决定
> （本仓库开发环境是 `ADDR=:3000`，脚本会读它）。
> 改了 `internal/school/secondclass/schema/*.json` 后必须**重启**服务——
> schema 是 `go:embed` 进二进制的，运行中的进程不会热加载。

脚本会打印装配摘要与端点探测结果，并明确提示
**401 只代表「需要登录」，不代表端点已实现**——要确认端点真的注册了，
看启动日志里的 `GIN-debug` 路由表。

```bash
# 验证（端口以 ADDR 为准，下例是 :3000）
curl http://127.0.0.1:3000/healthz
# 期望：{"status":"ok"}
```

> `GET /healthz` 不校验依赖，也不要求会话；其余端点都要求请求签名
> （`X-Nongyu-Key-Id` / `Timestamp` / `Nonce` / `Signature`，见 `docs/adr/0003-安卓请求签名.md`），
> 业务端点还需 `Authorization: Bearer <会话>`。

## 常用命令

```bash
make build      # 编译到 bin/server
make test       # 单元测试
make vet        # 静态检查
make fmt        # gofmt 并写回
make check      # CI 跑的就是这条 = vet + fmt-check + test
make tidy       # 整理依赖
make clean      # 清理产物
```

> ⚠️ `make fmt-check` 是 **`gofmt -l .`（全仓库）**。提交前请用它自查，
> 只检查 `internal/` 会漏掉 `tools/` 下的脚本——CI 会因此变红。

## 开发流程（SDD）

本仓库遵循规格驱动开发：**PRD → Spec → 技术方案（按需）→ 实施计划 → 编码 → 人工 Review**。
新增业务接口前须先补 PRD 与 `docs/specs/` 下的规格，禁止无规格直接写业务代码。`docs/specs/` 下按 effort 分文件；本仓当前并行承载多个 effort，各自有 PRD。

结构调整（重构、拆包、改分层）不需要新规格，但**必须**：改动同一次提交里同步注释与 README 目录说明，
并运行 `make check` 保证静态检查、格式与全部测试全绿。

## 部署

CI/CD 分工：

- **GitHub Actions**（`.github/workflows/ci.yml`）：`main` push/PR 跑 `make check`（静态检查、格式、全部测试）验证编译与错误。通过后等 Gitee `main` 同步到本次提交，再向 Gitee 推送 `deploy-<sha>-<run>` 标签（GitHub→Gitee 镜像同步本身不会触发 Gitee Go）。
- **Gitee Go 后端部署**（`.workflow/deploy.yml`）：监听 `deploy-*` 标签，在主机组 `nongyu-prod` 的生产服务器上以 `shell@agent` 执行：拉 Gitee `main` 源码 → 编译 Linux 二进制 → 服务器本地 `docker build` → 重建 `server` 容器 → 探活失败自动回滚。构建和生产操作都在服务器侧完成，不走 Gitee 云端构建。
- **Gitee Go 客户端发布**（`.workflow/app-release.yml`）：监听 `deploy-app-<versionName>-<run>` 标签，从客户端仓库的 `release-assets` 分支取 APK，登记到应用发布域（`POST /admin/releases`），并用服务器上的 `hdiffz` 为最近 K=10 个旧版本生成增量补丁上传（`hpatchz` 回放校验，补丁 ≥65% 整包时跳过）。客户端发版由客户端仓库 GitHub Actions 在推送 `v<versionName>` 标签时触发（普通 push `master` 只跑 CI，不发布）。

服务器前置：Go 1.26（`/usr/local/go`）、HDiffPatch 命令行工具（`/usr/local/bin/hdiffz`、`/usr/local/bin/hpatchz`）、Docker + Compose、Gitee Go agent；两条 Gitee Go 流水线脚本开头共用 `/var/lock/nongyu-server-job.lock` 的 `flock`，避免并发操作 `/opt/nongyu/src`。

流程、密钥/签名与首次接入步骤见 [`deploy/README.md`](deploy/README.md)。
旧的「本地构建 → 私有 registry → 服务器拉取」流程（`deploy/push.sh`）保留为应急兜底。
- 数据容器（Postgres / Redis / MinIO）在服务器上是 **bind mount** 到 `/var/lib/nongyu/*`，
  容器重建不丢数据；本地开发用的可能是匿名卷，两者不一样，别拿本地行为推断线上。
- 迁移在启动时幂等执行（`migrations/`），新增 SQL 必须按序号追加、不可改历史文件。

## 与旧农屿的关系

新农屿基本不复用以前的后端实现。`apps/nongyu-go-track-server` 是旧农屿已下线的 Go 埋点服务，仅作历史对照，**不是本仓库的现行源码或依赖来源**。
