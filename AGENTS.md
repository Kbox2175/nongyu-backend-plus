## Agent skills

### Issue tracker

Issues and specs live in this repo's GitHub Issues (via the `gh` CLI). See `docs/agents/issue-tracker.md`.

### Triage labels

The five canonical triage roles use their default label strings. See `docs/agents/triage-labels.md`.

### Domain docs

single-context: one repo-wide `GLOSSARY.md` at the root, architecture decisions in `docs/adr/`. See `docs/agents/domain.md`.

## 本地启动（强制用官方脚本，2026-12-16 维护者定）

**启动/重启/停止本地后端，一律用仓库自带的 `scripts/dev-start.*`，不要自己拼 `go run` 或手写临时脚本。**

```powershell
.\scripts\dev-start.ps1            # Windows（推荐；读 .env + 装配摘要 + 端点探测）
.\scripts\dev-start.ps1 -Stop      # 停止
.\scripts\dev-start.ps1 -ProbeOnly # 只探测
```

```bash
scripts/dev-start.sh   # macOS / Linux
scripts/dev-start.bat  # Windows cmd
```

为什么（实测踩过，2026-12-16）：

1. **手工 `go run` 会漏 `.env`**：`go run ./cmd/server` 不读 `.env`，`AUTH_KEY` 为空 →
   认证中间件不启用（日志「认证中间件未启用」）→ 所有会话 401，App 被打回登录页。
   官方脚本负责读 `.env`（53 项）并报告「已设置/未设置」。
2. **PowerShell 解析 `.env` 有坑**：`Set-Item "env:$k"` 在动态变量名 + `=` 值下会漏设
   （实测 `AUTH_KEY` 设为空）。官方脚本已处理引号/行尾/编码。
3. **schema 是 `go:embed` 进二进制的**：改了 `internal/school/secondclass/schema/*.json`
   必须重启服务才生效（旧进程 10:24 启动、11:02 改的 schema 不会自动加载）。
4. 官方脚本会打印装配摘要与端点探测，并说明「401 只代表需要登录，不代表端点已实现」。

**不要新建 `scripts/dev-run.ps1` 之类的并行启动脚本**——已有 `dev-start.{sh,ps1,bat}` 三平台版本。

## 部署后同步客户端版本（强制，2026-12-17 维护者定）

**每次部署后端服务器时，都要检查客户端（`NongyuSystem/nongyu-app-plus`）是否有新版本还没放到服务器上；有就上传登记。**

客户端每发一版都会在 GitHub Release 上传 `app-user-release.apk`（tag `v<versionName>`），
但服务器上的「应用发布」域（`app_releases` 表 + MinIO 包体）**不会自动同步**——
需要部署时手动把缺失版本登记进去，否则客户端检查更新永远拿到旧版本。

步骤（详细操作见 `deploy/README.md`「同步客户端版本」）：

1. 列出客户端全部 GitHub Release，与服务器 `app_releases`（`app_id = 'com.nongyu.appplus'`）比对；
2. 对新版本从该 Release 的 tag 里读 `app/build.gradle.kts` 的 `versionCode` / `versionName`；
3. `POST /admin/releases`（multipart：`file` + `applicationId=com.nongyu.appplus` +
   `versionCode` + `versionName` + `changelog`）把缺失版本登记进服务器；
4. 按 `versionCode` 升序上传，保证 latest 语义正确。

**上传需要 admin 会话令牌**（管理台登录 `/identity/login/admin`，或由管理员会话签发）；
不要往仓库里写任何密钥。

## 依赖策略（2026-11-11 维护者拍板，全仓生效）

**新增依赖不必逐次请示**，但**必须承担删除义务**：删功能、换实现、或某依赖已无任何代码路径使用后，**同一次变更里就要把它删掉**，不允许"留着以后可能用"。

**判定"没用了"的判据（双确认，缺一不可）**：

1. `go mod tidy` 之后 `go.mod` 里不再出现该 `require`；
2. `go list -deps ./...` 的输出里不再包含该包路径。

**执行纪律**：

- 删除依赖时，在 commit / PR 说明里写明**删了哪个依赖、为什么删**，不要静默去掉。
- 不要用 `// indirect` 状态当作"没用了"的判据——indirect 只表示不是直接 import，可能仍被自己的代码间接依赖。
- 不要手改 `go.sum`；一律走 `go mod tidy` 或 `go get` 生成。

> 本次首个适用案例：`github.com/santhosh-tekuri/jsonschema/v6` v6.0.3（Draft 2020-12、Apache-2.0、无 CGO），用于教务回传 JSON 的 schema 校验；若将来该校验被替换或移除，须按上述判据删除。
