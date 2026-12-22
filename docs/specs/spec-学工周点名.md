# Spec：学工周点名（考勤签到 /signTask）接入

> 更新：2026-12-22。实现落点：`internal/school/xsgz/signin.go`、
> `signin_service.go`、`signin_handler.go`、`internal/app/bridge/xsgz_token.go`、
> `internal/app/assemble_domains.go`。前端对接文档见客户端仓库
> `docs/后端已就绪-学工周点名对接.md`。

## 1. 背景与范围

学校「周点名」在学工系统移动端页面 `https://xsgz.sicau.edu.cn/mobile/signTask`
（子应用「考勤签到管理」）。该页面是普通 H5 SPA，电脑浏览器也能打开；微信公众号
菜单只是链接到它，不是微信专属。

**本期范围**：
- **只读**：我的签到任务列表、任务详情 + 签到地点。
- **转发客户端现场签到/签退**：客户端把现场数据（GPS 坐标、照片、扫码结果）交上来，
  后端校验形状后转发给学工 `task-record/my-sign-in`。
- **转发照片上传**：客户端拍的照片经后端转发到学工学工文件接口，得到 `groupId`
  （即签到提交时的 `attachmentUuid` / `attachmentBackUuid`）。

**不在本期**：教师/辅导员侧统计、管理端批量任务、签到记录分页列表
（`task-record/page-list` 等管理接口）。与本功能无关的学工其他子应用不碰。

## 2. 凭据与上游（2026-12-22 实测）

- **取数 token**：复用 `internal/school/schoolauth` 的 `TGTManager`（保管的
  `go-admin-tgt`）+ `xsgz.FetchToken`（`/gateway/xg-agg-pc/cas/login`）。
  **实测该 token 可以直接调移动端 sign-in 子应用，无需再 EnterHall。**
- **移动端 sign-in 子应用请求头**（写错会 401/403）：

  | 头 | 值 |
  | --- | --- |
  | `H-Zove-Token` | 换出来的 access token（约 608 字符） |
  | `H-Zove-Source` | `30100` |
  | `H-Zove-ClientType` | `1` |
  | `H-Zove-TenantId` | `XG` |
  | `H-Zove-AppKey` | `zovecenter-saip-xg-app-sign-in` |
  | `H-Zove-UserLevel` | `XS`（学生） |

- **上传口**走移动聚合网关 `/gateway/xg-agg-mob/biz-common/protected-file-upload`，
  头用 `H-Zove-AppKey: zovecenter-saip-xg-agg-mob`、`H-Zove-TenantId: xg`，
  multipart 字段 `files` + `groupId`。
- **上游接口**：
  - `GET /gateway/zovecenter-saip-xg-app-sign-in/mob/task-rule/my-task`
  - `GET /gateway/zovecenter-saip-xg-app-sign-in/mob/task-rule/my-task?uuid=`
  - `GET /gateway/zovecenter-saip-xg-app-sign-in/mob/task-location/list/{uuid}`
  - `POST /gateway/zovecenter-saip-xg-app-sign-in/mob/task-record/my-sign-in`
  - `POST /gateway/xg-agg-mob/biz-common/protected-file-upload`
- 上游响应统一 `{code, message, data}`，`code == "0"` 成功；HTTP 401 或业务码 401
  表示 token 失效。

## 3. 对外接口

全部要求 App 会话（`Authorization: Bearer`）+ NY1 签名；身份只来自会话上下文。

| 方法与路径 | 用途 |
| --- | --- |
| `GET /school/xsgz/sign-task/my-tasks` | 我的签到任务列表 → `{"tasks":[...]}` |
| `GET /school/xsgz/sign-task/detail?uuid=<taskUuid>` | 任务详情 + 地点 → `{"task":{...},"locations":[...]}` |
| `POST /school/xsgz/sign-task/sign-in` | 转发签到/签退（JSON 体同上游 `task-record/my-sign-in`）→ `{"ok":true,"message":"操作成功"}` |
| `POST /school/xsgz/sign-task/attachment` | 照片上传代理（multipart：`file`、可选 `groupId`）→ `{"ok":true,"groupId":"..."}` |

**任务对象字段**照学工原样透出，不裁剪：`uuid`、`taskBatchUuid`、`taskName`、
`signInTimeDescription`、`signInType`（数组，如 `["LOCATION"]`）、`signInTypeName`、
`remark`、`state`、`stateName`、`listBatch`、`isBackSign`、`backState`、
`backStateName`、`taskBackBeginDate/EndDate`、`signInBackBeginTime/EndTime`、
`signInBackTimeDescription`、`isOutSign`、`signTimeInterval`、`signInTime`。

**地点对象字段**：`taskLocationUuid`、`locationName`、`longitude`、`latitude`、
`rangeDistance`（米）。

**签到/签退提交字段**（按学工移动端前端）：
- 必填：`taskUuid`；`signInType`（签到）或 `signInBackType`（签退），取值
  `PHOTO` / `LOCATION` / `PHOTO_LOCATION` / `SCAN`。
- 可选：`taskBatchUuid`。
- 定位类：`latitude` / `longitude`、`taskLocationUuid`、`signInOutRange`、`signInAddress`；
  签退用 `latitudeBack` / `longitudeBack`、`taskLocationBackUuidBack`。
- 拍照类：`attachmentUuid`（签到）/ `attachmentBackUuid`（签退），值为上传接口返回的 `groupId`。

## 4. 错误码

| HTTP | code | 含义 |
| --- | --- | --- |
| 401 | `unauthorized` | 没有 App 会话 |
| 401 | `school_auth_required` | 没有可用学校 tgt / tgt 被学校拒绝 / 学工 token 连续 401 → 客户端引导用户重新完成学校登录 |
| 400 | `invalid_params` | 缺必填参数 / uuid 非法 / 签到方式非法 / 请求体非 JSON / multipart 非法 |
| 404 | `task_not_found` | 任务详情查无此任务 |
| 400 | `sign_rejected` | 学工业务拒绝（如「不在签到范围内」「任务已结束」）；`message` 取上游可读文案（截断到 200 字，不透堆栈） |
| 413 | `payload_too_large` | 请求体或照片过大（照片上限 10 MiB） |
| 502 | `upstream_error` | 学工不可达 / 响应异常 |
| 500 | `internal_error` | 内部错误 |

## 5. 安全与边界

- 只操作**本人**数据：userID 只来自身份上下文，不接受 query/body 的 userID。
- 签到/签退依赖现场 GPS、拍照、扫码，**后端不生成、不伪造**任何现场事实；
  位置由客户端提供并在 `signInOutRange` 里如实标注是否在范围内（学工自己也接受
  `isOutSign=true` 的任务在范围外签到，标 1）。
- 照片经后端转发但**不落库**，只在本次请求内上传给学工；后端不保留副本。
- 不缓存在线数据（每次查学工），只在本进程内存缓存 access token 10 分钟；
  上游 401 时自动丢弃缓存、换新 token 重试一次；再 401 则回 `school_auth_required`。
- 出站受统一白名单/Doer 约束：只打 `auth.sicau.edu.cn` 与 `xsgz.sicau.edu.cn`。

## 6. 验收

- 单测：`go test ./internal/school/xsgz/` 覆盖请求头/路径/请求体、非法 uuid 不出站、
  401 重试、业务码错误、handler 参数校验、multipart 上传。
- 本地真实验证（2026-12-22，用户 570 的本地保管 tgt）：
  `GET /school/xsgz/sign-task/my-tasks` 200、`detail` 200（3 个校区地点）、
  缺 uuid / 非法 taskUuid / 缺签到方式均 400 且不出站。
- 未实测：真实提交签到/签退与照片上传（写学校数据，联调阶段默认不调）；字段形状
  来自学工移动端前端 JS 与只读接口响应。
