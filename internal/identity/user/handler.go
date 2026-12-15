package user

// 用户子域的 HTTP 传输层：只做「翻译请求 → 调 Service → 写响应」。
//
// 端点：
//   - GET   /identity/me           读自己的画像
//   - PATCH /identity/me/profile   改自己的农屿扩展字段（QQ、头像）
//   - GET   /identity/users/:studentNo  管理台按学号读画像（需管理员，鉴权由装配层中间件保证）
//
// 身份一律来自 context（由鉴权中间件写入），**不读请求体或 query 里的 userID**。
// 这条规则在旧农屿被违反过：登录时用请求体整体覆盖画像，任何人报个学号就能改他人档案。

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"nongyu-backend-plus/internal/identity"
	"nongyu-backend-plus/internal/platform"
)

// CtxUserIDOf 由装配层注入，取当前调用者 userID（int64）。
// 为避免 user 子域 import server，这里用函数类型注入。
type CtxUserIDOf func(c *gin.Context) (int64, bool)

// RegisterPublic 把「本人」相关的公开路由挂到普通 gin.IRouter。
//
// 这些端点只需要一个有效会话（全局中间件已保证），身份从 context 取，
// 天然只能读改调用者自己。
//
// 注意：**管理端点不在这里**。/identity/users/:studentNo 属于管理台，
// 必须挂到装配层的 adminGroup（ScopeAdmin + AdminOnly）上，见 RegisterAdmin。
// 曾经把两者一起挂在普通 engine 上，结果任何 role=0 的 App 会话都能按学号
// 读到全校学生画像 —— 那是规格明确只给管理员的能力（spec-身份域与平台底座:72）。
func RegisterPublic(r gin.IRouter, svc *Service, ctxUserID CtxUserIDOf) {
	r.GET("/identity/me", meHandler(svc, ctxUserID))
	// 拆成两个接口（2026-12-11）：学校的我 / 农屿的我。
	// 分开的理由见 schoolMeResp / nongyuMeResp 的注释。
	r.GET("/identity/me/school", schoolMeHandler(svc, ctxUserID))
	r.GET("/identity/me/nongyu", nongyuMeHandler(svc, ctxUserID))
	r.PATCH("/identity/me/profile", patchProfileHandler(svc, ctxUserID))
	r.GET("/identity/avatars/default/:file", defaultAvatarHandler(svc))
}

func defaultAvatarHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		file := strings.TrimSpace(c.Param("file"))
		if !strings.HasSuffix(file, ".png") {
			c.JSON(http.StatusNotFound, gin.H{"code": "not_found"})
			return
		}
		idx, err := strconv.Atoi(strings.TrimSuffix(file, ".png"))
		if err != nil || idx < 1 || idx > DefaultAvatarCount {
			c.JSON(http.StatusNotFound, gin.H{"code": "not_found"})
			return
		}
		data, err := svc.GetDefaultAvatar(c.Request.Context(), idx)
		if err != nil {
			c.JSON(http.StatusNotFound, gin.H{"code": "not_found"})
			return
		}
		c.Header("Cache-Control", "public, max-age=86400")
		c.Data(http.StatusOK, "image/png", data)
	}
}

// RegisterAdmin 把「按学号读画像」挂到管理台路由组。
//
// 调用方必须是 adminGroup（已叠 RevocableAuthMiddleware(ScopeAdmin) 与
// AdminOnly(RoleAdmin)）。本函数不自带鉴权 —— 门槛由装配层统一提供，
// 与 /admin/announcements 等管理端点保持同一套口径，避免「散写漏一处」。
func RegisterAdmin(r gin.IRouter, svc *Service, profiles platform.ProfileRepo) {
	r.GET("/identity/users/:studentNo", adminProfileHandler(svc, profiles))
}

// Register 是兼容旧装配的薄封装：只挂**公开**端点。
//
// 保留它是为了避免既有调用方一次性改动过大；新代码请直接用 RegisterPublic
// + RegisterAdmin，把管理端点显式挂到 adminGroup。
func Register(r gin.IRouter, svc *Service, ctxUserID CtxUserIDOf, _ platform.ProfileRepo) {
	RegisterPublic(r, svc, ctxUserID)
}

// schoolMeHandler 是「学校的我」：GET /identity/me/school。
//
// 取代原来的 GET /identity/me（那个把学校字段与农屿字段混在一起返回）。
// 旧端点保留但**只返回学校字段**，见 meHandler。
func schoolMeHandler(svc *Service, ctxUserID CtxUserIDOf) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, ok := ctxUserID(c)
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"code": string(identity.CodeUnauthorized)})
			return
		}
		p, err := svc.Profile(c.Request.Context(), userID)
		if err != nil {
			writeUserError(c, err)
			return
		}
		c.JSON(http.StatusOK, schoolMeResp{
			Name: p.Name, College: p.College, Major: p.Major,
			ClassName: p.ClassName, Grade: p.Grade,
			Gender: p.Gender, Nation: p.Nation,
			PoliticalStatus:  p.PoliticalStatus,
			EducationLevel:   p.EducationLevel,
			EnrollmentStatus: p.EnrollmentStatus,
		})
	}
}

// nongyuMeHandler 是「农屿的我」：GET /identity/me/nongyu。
//
// 返回封面、称号、昵称、userId、公开个人标签（外加头像——它和封面一样
// 是社区形象的组成部分，分成两个接口反而让客户端多拉一次）。
func nongyuMeHandler(svc *Service, ctxUserID CtxUserIDOf) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, ok := ctxUserID(c)
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"code": string(identity.CodeUnauthorized)})
			return
		}
		p, err := svc.Profile(c.Request.Context(), userID)
		if err != nil {
			writeUserError(c, err)
			return
		}
		c.JSON(http.StatusOK, toNongyuMe(p))
	}
}

// meHandler 是旧的 GET /identity/me。
//
// **已改为只返回学校字段**：拆接口之后若两个端点都返回全量，
// 客户端会不知道该用哪个，而且「农屿字段从学校端点漏出」这件事
// 很难在 review 时发现。这里与 schoolMeHandler 同形，
// 保留路径只为不打断既有客户端。
func meHandler(svc *Service, ctxUserID CtxUserIDOf) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, ok := ctxUserID(c)
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"code": string(identity.CodeUnauthorized)})
			return
		}
		p, err := svc.Profile(c.Request.Context(), userID)
		if err != nil {
			writeUserError(c, err)
			return
		}
		c.JSON(http.StatusOK, schoolMeResp{
			Name: p.Name, College: p.College, Major: p.Major,
			ClassName: p.ClassName, Grade: p.Grade,
			Gender: p.Gender, Nation: p.Nation,
			PoliticalStatus:  p.PoliticalStatus,
			EducationLevel:   p.EducationLevel,
			EnrollmentStatus: p.EnrollmentStatus,
		})
	}
}

type patchReq struct {
	Nickname  *string `json:"nickname"`
	QQ        *string `json:"qq"`
	AvatarURL *string `json:"avatarUrl"`
	// 农屿画像扩展（2026-12-11）。
	CoverURL *string `json:"coverUrl"`
	Badge    *string `json:"badge"`
	// PublicTags 用指针：nil 表示「不改」，空数组表示「清空标签」。
	// 两者语义不同，不能用 `omitempty` 混过去。
	PublicTags *[]string `json:"publicTags"`
	// 注意：这里**刻意不接受**姓名、学院、专业等学校档案字段。
	// 客户端提交学校字段一律无效——这是画像分权的落点，不是遗漏。
}

func patchProfileHandler(svc *Service, ctxUserID CtxUserIDOf) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, ok := ctxUserID(c)
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"code": string(identity.CodeUnauthorized)})
			return
		}
		var req patchReq
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_request"})
			return
		}
		// 字段合法性校验：nil 表示不改；给了就查长度与形态，避免把超长值
		// 或非 http(s) URL 写进画像。错误仍用 invalid_request，形状不变。
		if err := ValidateNickname(req.Nickname); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_request"})
			return
		}
		if err := ValidateExtras(req.QQ, req.AvatarURL); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_request"})
			return
		}
		// 农屿扩展三项的校验：封面 URL 形态、称号与标签的长度/数量。
		if err := ValidateNongyuExtras(req.CoverURL, req.Badge, req.PublicTags); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_request"})
			return
		}
		cur, err := svc.Profile(c.Request.Context(), userID)
		if err != nil {
			writeUserError(c, err)
			return
		}
		ex := Extras{Nickname: cur.Nickname, QQ: cur.QQ, AvatarURL: cur.AvatarURL}
		if req.Nickname != nil {
			ex.Nickname = *req.Nickname
		}
		if req.QQ != nil {
			ex.QQ = *req.QQ
		}
		if req.AvatarURL != nil {
			ex.AvatarURL = *req.AvatarURL
		}
		// 三项直接用请求里的指针：nil 由 UpdateExtras 解释为「不改」。
		// 这里不能预填 cur 的值——那样「请求没提」和「要求清空」就分不开了。
		ex.CoverURL = req.CoverURL
		ex.Badge = req.Badge
		ex.PublicTags = req.PublicTags

		p, err := svc.UpdateExtras(c.Request.Context(), userID, ex)
		if err != nil {
			writeUserError(c, err)
			return
		}
		// 返回农屿视图而不是完整 profileResp：
		// 这个端点改的全是农屿字段（昵称/QQ/头像/封面/称号/标签），
		// 返回同族数据让客户端能直接用于刷新界面；把学校字段一起返回
		// 反而会诱导客户端拿它去渲染公开主页。
		c.JSON(http.StatusOK, toNongyuMe(p))
	}
}

// adminProfileHandler 是管理台按学号读画像。
// 鉴权（必须是管理员）由装配层挂的中间件负责，本 handler 只做取数。
func adminProfileHandler(svc *Service, _ platform.ProfileRepo) gin.HandlerFunc {
	return func(c *gin.Context) {
		studentNo := c.Param("studentNo")
		if studentNo == "" {
			c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_request"})
			return
		}
		brief, err := svc.Brief(c.Request.Context(), studentNo)
		if err != nil {
			if platform.IsNotFound(err) {
				c.JSON(http.StatusNotFound, gin.H{"code": "not_found"})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"code": string(identity.CodeInternal)})
			return
		}
		c.JSON(http.StatusOK, profileResp{
			StudentNo: brief.StudentNo, Name: brief.Name, College: brief.College,
			Major: brief.Major, ClassName: brief.ClassName, Grade: brief.Grade,
		})
	}
}

func writeUserError(c *gin.Context, err error) {
	code := identity.CodeOf(err)
	status := http.StatusInternalServerError
	switch code {
	case identity.CodeUnauthorized, identity.CodeSessionExpired:
		status = http.StatusUnauthorized
	case identity.CodeForbidden, identity.CodeUserDisabled:
		status = http.StatusForbidden
	}
	c.JSON(status, gin.H{"code": string(code)})
}
