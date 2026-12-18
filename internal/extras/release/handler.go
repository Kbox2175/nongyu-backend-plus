package release

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"nongyu-backend-plus/internal/apperr"
)

// UserIDFunc 从请求上下文取当前会话用户标识（由装配层注入，业务域不 import server）。
//
// 上传只把它当「操作者」记进 CreatedBy，不据此判权限——权限由装配层挂的
// admin scope + AdminOnly 中间件保证。
type UserIDFunc func(c *gin.Context) (string, bool)

// ---------- 路由注册 ----------

// RegisterSession 挂载 App 侧只读路由。
//
// 这些路由挂在 engine 上，受全局「请求签名 + 认证」中间件约束：
//   - 请求签名：由装配层的 installAppSigning 挂，客户端必须带 NY1 头；
//   - **用户会话必需**：本域路径不进 publicReadablePaths。
//
// 为什么查版本也要会话（而不是像「公开信息」那样免登录）：见 Spec #80 的
// 「已知边界」——维护者决定基本所有业务都要认证，未登录设备无法升级是
// 明确接受的后果，不是遗漏。
func RegisterSession(r gin.IRouter, svc *Service) {
	r.GET(LatestBasePath, latestHandler(svc))
	r.GET(LatestBasePath+"/pack", latestPackHandler(svc))
	r.GET(LatestBasePath+"/patch", latestPatchHandler(svc))
	r.GET(platformBasePath+"/:versionCode/pack", packHandler(svc))
	r.GET(platformBasePath+"/:versionCode/patches/:fromVersionCode", patchHandler(svc))
}

// RegisterAdmin 挂载 B 端（管理台）路由。装配层负责 admin scope + 角色门槛。
//
// 上传放 /admin/* 而非 App 侧的原因与皮肤包域相同：NY1 请求签名中间件会把
// 整个 body 读进内存且上限仅 1 MiB，而安装包可达数百 MB；管理台由浏览器
// 调用、走 admin 会话 + role 三档，正是既有 /admin/* 的形态。
func RegisterAdmin(r gin.IRouter, svc *Service, userIDOf UserIDFunc) {
	if userIDOf == nil {
		userIDOf = func(*gin.Context) (string, bool) { return "", false }
	}
	r.POST("/admin/releases", uploadHandler(svc, userIDOf))
	r.DELETE("/admin/releases/:versionCode", deleteReleaseHandler(svc))
	r.POST("/admin/releases/:versionCode/patches", uploadPatchHandler(svc))
	r.DELETE("/admin/releases/:versionCode/patches/:fromVersionCode", deletePatchHandler(svc))
}

// ---------- 响应形状已移 to view.go ----------

// ---------- App 侧 handler ----------

// appIDParam 是查询/下载端点里 applicationId 的 query 参数名。
//
// 为什么用 query 而不是路径段：`applicationId` 含点号（com.nongyu.app），
// 而本仓路由用 gin 的路径参数，点号在路径段里会与「文件扩展名」类路由
// 语义混淆；同时路径里已经有 :versionCode 这个数字段，再塞一个带点号的段
// 会让 URL 形状变得难读。query 参数对两者都安全。
const (
	appIDParam          = "applicationId"
	currentVersionParam = "currentVersionCode"
	fromVersionParam    = "fromVersionCode"
)

// latestHandler 返回最新版本的元数据；若传入 currentVersionCode 且命中有效补丁，
// 一并返回可选的 patch 对象，未命中则省略 patch 走全量兜底。
//
// 没有已发布版本时返回 200 + {"hasRelease": false}，不返回 404：
// 「尚无版本」是正常态（新应用第一次发布之前），404 会被很多 HTTP 客户端
// 当成异常处理，逼客户端把「正常」写成 `if err == NotFound`。
func latestHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		appID := c.Query(appIDParam)
		var currentCode int64
		if raw := strings.TrimSpace(c.Query(currentVersionParam)); raw != "" {
			if parsed, perr := strconv.ParseInt(raw, 10, 64); perr == nil && parsed > 0 {
				currentCode = parsed
			}
		}
		rec, patch, err := svc.LatestWithPatch(c.Request.Context(), appID, currentCode)
		if err != nil {
			if errors.Is(err, ErrNoRelease) {
				c.JSON(http.StatusOK, latestView{HasRelease: false})
				return
			}
			apperr.WriteGin(c, err)
			return
		}
		c.JSON(http.StatusOK, toLatestViewWithPatch(rec, patch))
	}
}

// latestPackHandler 下载最新版本的安装包。
func latestPackHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		rec, err := svc.Latest(c.Request.Context(), c.Query(appIDParam))
		if err != nil {
			if errors.Is(err, ErrNoRelease) {
				apperr.WriteGin(c, apperr.Errorf(apperr.CodeNotFound, "该应用还没有任何已发布版本"))
				return
			}
			apperr.WriteGin(c, err)
			return
		}
		writePack(c, svc, rec)
	}
}

// latestPatchHandler 下载从 fromVersionCode 升级到最新版本的增量补丁。
func latestPatchHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		fromRaw := strings.TrimSpace(c.Query(fromVersionParam))
		fromCode, perr := strconv.ParseInt(fromRaw, 10, 64)
		if perr != nil || fromCode <= 0 {
			apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed,
				"fromVersionCode 必须是正整数，得到 %q", fromRaw))
			return
		}
		appID := c.Query(appIDParam)
		latest, err := svc.Latest(c.Request.Context(), appID)
		if err != nil {
			if errors.Is(err, ErrNoRelease) {
				apperr.WriteGin(c, apperr.Errorf(apperr.CodeNotFound, "该应用还没有任何已发布版本"))
				return
			}
			apperr.WriteGin(c, err)
			return
		}
		p, err := svc.GetPatch(c.Request.Context(), appID, fromCode, latest.VersionCode)
		if err != nil {
			if errors.Is(err, ErrPatchNotFound) {
				apperr.WriteGin(c, apperr.Errorf(apperr.CodeNotFound,
					"应用 %s 从 %d 到 %d 的增量补丁不存在", appID, fromCode, latest.VersionCode))
				return
			}
			apperr.WriteGin(c, err)
			return
		}
		writePatch(c, svc, p)
	}
}

// patchHandler 下载指定版本对 (fromVersionCode -> versionCode) 的增量补丁。
func patchHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		toCode, ok := parsePositiveVersionParam(c, "versionCode")
		if !ok {
			return
		}
		fromCode, ok := parsePositiveVersionParam(c, "fromVersionCode")
		if !ok {
			return
		}
		appID := c.Query(appIDParam)
		p, err := svc.GetPatch(c.Request.Context(), appID, fromCode, toCode)
		if err != nil {
			if errors.Is(err, ErrPatchNotFound) {
				apperr.WriteGin(c, apperr.Errorf(apperr.CodeNotFound,
					"应用 %s 从 %d 到 %d 的增量补丁不存在", appID, fromCode, toCode))
				return
			}
			apperr.WriteGin(c, err)
			return
		}
		writePatch(c, svc, p)
	}
}

func parsePositiveVersionParam(c *gin.Context, name string) (int64, bool) {
	raw := c.Param(name)
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || v <= 0 {
		apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed,
			"%s 必须是正整数，得到 %q", name, raw))
		return 0, false
	}
	return v, true
}

// packHandler 下载指定 versionCode 的安装包。
func packHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		raw := c.Param("versionCode")
		code, perr := strconv.ParseInt(raw, 10, 64)
		if perr != nil {
			apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed,
				"versionCode 必须是整数，得到 %q", raw))
			return
		}
		rec, err := svc.Get(c.Request.Context(), c.Query(appIDParam), code)
		if err != nil {
			if errors.Is(err, ErrReleaseNotFound) {
				apperr.WriteGin(c, apperr.Errorf(apperr.CodeNotFound,
					"应用 %s 的版本 %d 不存在", c.Query(appIDParam), code))
				return
			}
			apperr.WriteGin(c, err)
			return
		}
		writePack(c, svc, rec)
	}
}

// writePack 把安装包以流式方式写进响应。
//
// 流式是硬要求：安装包可达数百 MB，读进内存会让并发下载变成内存放大。
// 头里带整包 sha256 与长度，客户端下完即可校验字节完整性（本域不校验
// 包内容，但「你下到的和服务器存的是不是同一份」必须可证）。
//
// ## 断点续传（契约 §3.1.1）
//
// 移动网络下大包易断，支持 RFC 7233 **单区间** Range：
//   - 无 Range / 语法非法 / 多区间 → 200 整包（规范允许忽略，比 400 更稳）；
//   - 合法且起点 < size → 206 + Content-Range + 该段字节；
//   - 起点 ≥ size → 416 + `Content-Range: bytes */size`，无 body。
//
// 所有响应都带 `Accept-Ranges: bytes`；206 同样带**整包** sha256
// （客户端须拼接完再校验，不是逐段校验）。
//
// 实现上不给 `ObjectStore` 加带 offset 的方法：它的 `Get` 返回
// `io.ReadCloser` 且被皮肤包等域共用，扩接口面代价大于收益。
// 这里用「跳过 N 字节 + io.CopyN 限长」，对 MinIO 与内存实现都成立。
func writePack(c *gin.Context, svc *Service, rec *Release) {
	writeObjectStream(c, rec.Size, ApkContentType,
		map[string]string{SHA256Header: rec.SHA256},
		func() (io.ReadCloser, error) { return svc.OpenPack(c.Request.Context(), rec) })
}

func writePatch(c *gin.Context, svc *Service, p *ReleasePatch) {
	writeObjectStream(c, p.PatchSize, PatchContentType,
		map[string]string{
			PatchSHA256Header:     p.PatchSHA256,
			TargetAPKSHA256Header: p.TargetAPKSHA256,
		},
		func() (io.ReadCloser, error) { return svc.OpenPatch(c.Request.Context(), p) })
}

func writeObjectStream(
	c *gin.Context, size int64, contentType string,
	headers map[string]string, open func() (io.ReadCloser, error),
) {
	start, end, partial, satisfiable := parseSingleRange(c.GetHeader("Range"), size)

	c.Header("Accept-Ranges", "bytes")

	if !satisfiable {
		// 起点越界：按规范回 416 并告知总长，客户端据此重判残片。
		c.Header("Content-Range", "bytes */"+strconv.FormatInt(size, 10))
		c.Status(http.StatusRequestedRangeNotSatisfiable)
		return
	}

	rc, err := open()
	if err != nil {
		apperr.WriteGin(c, err)
		return
	}
	defer func() { _ = rc.Close() }()

	c.Header("Content-Type", contentType)
	c.Header("Content-Disposition", "attachment")
	for k, v := range headers {
		c.Header(k, v)
	}

	if !partial {
		c.Header("Content-Length", strconv.FormatInt(size, 10))
		c.Status(http.StatusOK)
		if _, err := io.Copy(c.Writer, rc); err != nil {
			// 头已发出，无法改成错误响应；只记录（客户端会因长度不符 + sha256
			// 不匹配而发现截断，这正是 SHA256Header 存在的意义之一）。
			_ = c.Error(err)
		}
		return
	}

	// 跳过前缀：Range 请求会先读到这里才返回，量级对续传可接受。
	if start > 0 {
		if _, err := io.CopyN(io.Discard, rc, start); err != nil {
			// 尚未写响应体，可以改状态码。
			if !c.Writer.Written() {
				apperr.WriteGin(c, err)
			} else {
				_ = c.Error(err)
			}
			return
		}
	}
	length := end - start + 1
	c.Header("Content-Range", "bytes "+strconv.FormatInt(start, 10)+"-"+
		strconv.FormatInt(end, 10)+"/"+strconv.FormatInt(size, 10))
	c.Header("Content-Length", strconv.FormatInt(length, 10))
	c.Status(http.StatusPartialContent)
	if _, err := io.CopyN(c.Writer, rc, length); err != nil {
		_ = c.Error(err)
	}
}

// parseSingleRange 解析单区间 Range 头（契约 §3.1.1）。
//
// 返回 (start, end) 为闭区间；partial 表示是否命中区间（false = 回整包）；
// satisfiable=false 表示请求区间整体越界，调用方应回 416。
//
// 容错口径：头为空、单位不是 bytes、缺 `-`、数字非法、`end < start`、
// 以及**多区间（含逗号）**一律当作「没有可用的 Range」→ 回整包 200。
// 这是 RFC 7233 允许的服务端行为，也比 400 更不容易让客户端卡死。
func parseSingleRange(header string, size int64) (start, end int64, partial, satisfiable bool) {
	header = strings.TrimSpace(header)
	if header == "" || strings.Contains(header, ",") {
		return 0, 0, false, true
	}
	const unit = "bytes="
	if !strings.HasPrefix(header, unit) {
		return 0, 0, false, true
	}
	spec := strings.TrimPrefix(header, unit)
	dash := strings.IndexByte(spec, '-')
	if dash < 0 {
		return 0, 0, false, true
	}
	startStr := strings.TrimSpace(spec[:dash])
	endStr := strings.TrimSpace(spec[dash+1:])

	// size 为 0 的对象无法满足任何区间（也没有可回的字节）。
	if size <= 0 {
		return 0, 0, false, false
	}

	if startStr == "" {
		// `bytes=-n`：末尾 n 字节
		n, err := strconv.ParseInt(endStr, 10, 64)
		if err != nil || n <= 0 {
			return 0, 0, false, true
		}
		if n > size {
			n = size
		}
		return size - n, size - 1, true, true
	}

	s, err := strconv.ParseInt(startStr, 10, 64)
	if err != nil || s < 0 {
		return 0, 0, false, true
	}
	if s >= size {
		return 0, 0, false, false
	}
	if endStr == "" {
		// `bytes=a-`：从 a 到末尾
		return s, size - 1, true, true
	}
	e, err := strconv.ParseInt(endStr, 10, 64)
	if err != nil || e < s {
		return 0, 0, false, true
	}
	if e >= size {
		e = size - 1
	}
	return s, e, true, true
}

// ---------- 管理端 handler ----------

// uploadHandler 处理 multipart 上传。
//
// 字段：applicationId / versionCode / versionName / minSupportedVersionCode /
// changelog（可选）/ minSdk（可选）/ file（必填）。
func uploadHandler(svc *Service, userIDOf UserIDFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		operator, _ := userIDOf(c)

		// 整体请求上限：包体上限 + 给其他字段留的余量。先在这里挡住
		// 「上传一个几 GB 的文件把内存打满」。
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, MaxPackBytes+(1<<20))

		var (
			packBytes    []byte
			appID        string
			versionName  string
			changelog    string
			versionCode  int64
			minSupported int64
			minSdk       int
			haveCode     bool
		)

		mr, err := c.Request.MultipartReader()
		if err != nil {
			apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed,
				"请求必须是 multipart/form-data：%v", err))
			return
		}
		for {
			part, perr := mr.NextPart()
			if perr != nil {
				if errors.Is(perr, io.EOF) {
					break
				}
				apperr.WriteGin(c, tooLargeOrValidation(perr))
				return
			}
			switch part.FormName() {
			case "file":
				limited := http.MaxBytesReader(c.Writer, part, MaxPackBytes)
				b, rerr := io.ReadAll(limited)
				_ = part.Close()
				if rerr != nil {
					apperr.WriteGin(c, tooLargeOrValidation(rerr))
					return
				}
				packBytes = b
			case "applicationId":
				appID = readPartString(part)
			case "versionName":
				versionName = readPartString(part)
			case "changelog":
				changelog = readPartString(part)
			case "versionCode":
				v := readPartString(part)
				n, cerr := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
				if cerr != nil {
					_ = part.Close()
					apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed,
						"versionCode 必须是整数，得到 %q", v))
					return
				}
				versionCode, haveCode = n, true
			case "minSupportedVersionCode":
				v := readPartString(part)
				if strings.TrimSpace(v) == "" {
					break
				}
				n, cerr := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
				if cerr != nil {
					apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed,
						"minSupportedVersionCode 必须是整数，得到 %q", v))
					return
				}
				minSupported = n
			case "minSdk":
				v := readPartString(part)
				if strings.TrimSpace(v) == "" {
					break
				}
				n, cerr := strconv.Atoi(strings.TrimSpace(v))
				if cerr != nil {
					apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed,
						"minSdk 必须是整数，得到 %q", v))
					return
				}
				minSdk = n
			default:
				_ = part.Close()
			}
		}

		if len(packBytes) == 0 {
			apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed, "缺少 file 字段或文件为空"))
			return
		}
		if !haveCode {
			apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed, "缺少 versionCode 字段"))
			return
		}

		rec, uerr := svc.Upload(c.Request.Context(), UploadInput{
			PackBytes:               packBytes,
			AppID:                   appID,
			VersionCode:             versionCode,
			VersionName:             versionName,
			MinSdk:                  minSdk,
			MinSupportedVersionCode: minSupported,
			Changelog:               changelog,
			CreatedBy:               operator,
		})
		if uerr != nil {
			apperr.WriteGin(c, uerr)
			return
		}
		c.JSON(http.StatusCreated, toReleaseView(rec))
	}
}

// readPartString 读完一个文本 part 并返回内容（失败返回空串）。
func readPartString(part interface {
	Read([]byte) (int, error)
	Close() error
}) string {
	b, err := io.ReadAll(io.LimitReader(part, 1<<20))
	_ = part.Close()
	if err != nil {
		return ""
	}
	return string(b)
}

// tooLargeOrValidation 把 *http.MaxBytesError 映射成 payload_too_large（413），
// 其余 multipart 读取错误映射成 validation_failed（400）。
func tooLargeOrValidation(err error) error {
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		return apperr.Errorf(apperr.CodePayloadTooLarge, "安装包超过 %d 字节", MaxPackBytes)
	}
	return apperr.Errorf(apperr.CodeValidationFailed, "multipart 读取失败：%v", err)
}

// deleteReleaseHandler 管理端删除一个已发布版本。
//
// applicationId 走 query（与既有下载端点一致），versionCode 走路径。
func deleteReleaseHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		code, err := strconv.ParseInt(c.Param("versionCode"), 10, 64)
		if err != nil || code <= 0 {
			apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed, "versionCode 必须是正整数"))
			return
		}
		if err := svc.Delete(c.Request.Context(), c.Query(appIDParam), code); err != nil {
			apperr.WriteGin(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true, "versionCode": code})
	}
}

// uploadPatchHandler 管理端上传预生成的增量补丁（multipart：applicationId / fromVersionCode / algorithm / file）。
func uploadPatchHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		toCode, ok := parsePositiveVersionParam(c, "versionCode")
		if !ok {
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, MaxPackBytes+(1<<20))

		var (
			patchBytes []byte
			appID      string
			algo       string
			fromCode   int64
			haveFrom   bool
		)
		mr, err := c.Request.MultipartReader()
		if err != nil {
			apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed,
				"请求必须是 multipart/form-data：%v", err))
			return
		}
		for {
			part, perr := mr.NextPart()
			if perr != nil {
				if errors.Is(perr, io.EOF) {
					break
				}
				apperr.WriteGin(c, tooLargeOrValidation(perr))
				return
			}
			switch part.FormName() {
			case "file":
				limited := http.MaxBytesReader(c.Writer, part, MaxPackBytes)
				b, rerr := io.ReadAll(limited)
				_ = part.Close()
				if rerr != nil {
					apperr.WriteGin(c, tooLargeOrValidation(rerr))
					return
				}
				patchBytes = b
			case "applicationId":
				appID = readPartString(part)
			case "algorithm":
				algo = readPartString(part)
			case "fromVersionCode":
				v := readPartString(part)
				n, cerr := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
				if cerr != nil {
					apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed,
						"fromVersionCode 必须是整数，得到 %q", v))
					return
				}
				fromCode, haveFrom = n, true
			default:
				_ = part.Close()
			}
		}

		if len(patchBytes) == 0 {
			apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed, "缺少 file 字段或文件为空"))
			return
		}
		if !haveFrom {
			apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed, "缺少 fromVersionCode 字段"))
			return
		}

		p, uerr := svc.UploadPatch(c.Request.Context(), UploadPatchInput{
			PatchBytes:      patchBytes,
			AppID:           appID,
			FromVersionCode: fromCode,
			ToVersionCode:   toCode,
			Algorithm:       algo,
		})
		if uerr != nil {
			apperr.WriteGin(c, uerr)
			return
		}
		c.JSON(http.StatusCreated, toPatchView(p))
	}
}

// deletePatchHandler 管理端删除指定版本对的增量补丁。
func deletePatchHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		toCode, ok := parsePositiveVersionParam(c, "versionCode")
		if !ok {
			return
		}
		fromCode, ok := parsePositiveVersionParam(c, "fromVersionCode")
		if !ok {
			return
		}
		if err := svc.DeletePatch(c.Request.Context(), c.Query(appIDParam), fromCode, toCode); err != nil {
			apperr.WriteGin(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true, "fromVersionCode": fromCode, "toVersionCode": toCode})
	}
}

// 编译期确认：JSON 编解码仍走标准库（响应体是裸结构体，不做自定义序列化）。
var _ = json.Marshal
