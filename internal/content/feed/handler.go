package feed

// 本文件是内容流的 HTTP 传输层：只做「翻译请求 → 调 Service → 写响应」。
//
// 端点：
//
//	GET /feed?source=&pinned=&from=&to=&q=&cursor=&limit=
//
// 筛选与搜索都在同一个端点上，因为它们的**结果形态相同**（都是一页流内容），
// 分成两个端点会让客户端必须判断「我现在是筛选还是搜索」——
// 而用户的心智里这就是一个列表的两种收窄方式。
//
// 但两者在实现上必须分开处理：
//   - 筛选是结构化条件（走索引）；
//   - 搜索是自由文本（走 trgm）。
// 见 feed.Query 的字段注释。

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// jsonUnmarshal 包一层是为了让 handler 文件不必到处 import encoding/json
// （只有 payload 一处需要）。放这里而不是 feed.go：它纯属传输层细节。
func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }

// 错误码。客户端按 code 分支，不要匹配 message 文案。
const (
	codeInvalidSource = "invalid_source"
	codeInvalidCursor = "invalid_cursor"
	codeInvalidParams = "invalid_params"
	codeNotFound      = "feed_not_found"
	codeInternal      = "internal_error"
)

// Register 挂载内容流路由。
//
// 读取内容流需要登录（内容本身是公共可见的，但本仓的公开只读清单
// publicReadablePaths 已刻意清空，所有业务内容都要求会话）。
func Register(r gin.IRouter, svc *Service) {
	r.GET("/feed", listHandler(svc))
	r.GET("/feed/:id", detailHandler(svc))
	// 按上游活动 id 取单条（2026-12-15）。
	//
	// 客户端点开活动详情时只知道上游 actId（= 来源 id），不知道 feed
	// 自己的 row id，所以不能走 /feed/:id。这条用 FindBySource 一条 SQL 直达。
	//
	// 与 /feed/:id 的共存：/feed/secondclass/... 是静态段，gin 里静态段
	// 优先于参数段（/feed/affinity 也是这么挂的）。
	r.GET("/feed/secondclass/activities/:sourceId", bySourceHandler(svc))
	// 二课帖回灌：客户端抓完 actList、解析成结构化字段后提交。
	// 后端不代持 PU token（仓内既有决策），只用它做入库与分层。
	r.POST("/feed/secondclass/activities", submitActivitiesHandler(svc))
	// 活动详情补全：客户端点开某条时抓 getActDetail 后提交。
	//
	// 与上面那条的区别：上面是「列表批量灌入」（新建或整体更新），
	// 这条是「局部补全」（只更新详情才有的字段，保留列表已有字段）。
	r.POST("/feed/secondclass/activities/:sourceId/detail", submitActivityDetailHandler(svc))
}

// IngestTicketVerifier 校验并消费回灌票据。
//
// 由 secondclass.Service 适配实现（见 app 装配层的 feedIngestVerifier）。
// 定义在这里而不是 import school/secondclass，是为了让 feed 这个通用内容域
// 不依赖具体学校域 —— 将来接第二个学校的二课只需换一个实现。
type IngestTicketVerifier interface {
	// ConsumeIngestTicket 校验并一次性消费票据。
	//
	// 返回票据绑定的 dataType（调用方需确认是 actList）。
	ConsumeIngestTicket(token, userID string) (dataType string, err error)
}

// consumeTicket 校验并消费票据，返回 nil 表示通过。
func consumeTicket(svc *Service, token, userID string) error {
	if svc.tickets == nil {
		// 未装配票据验证器：拒绝而不是放行。
		return ErrTicketsUnavailable
	}
	if strings.TrimSpace(token) == "" {
		return ErrTicketMissing
	}
	dt, err := svc.tickets.ConsumeIngestTicket(token, userID)
	if err != nil {
		return err
	}
	// 票据只允许用于 actList 回灌。别的 dataType 的票据拿到这里来用
	// 说明客户端搞错了，或者是跨类型挪用的尝试。
	if dt != IngestDataTypeActList {
		return ErrTicketWrongScope
	}
	return nil
}

// 票据相关错误（feed 侧口径）。
var (
	ErrTicketsUnavailable = errors.New("feed: 回灌票据验证器未装配")
	ErrTicketMissing      = errors.New("feed: 缺少回灌票据")
	ErrTicketExpired      = errors.New("feed: 回灌票据已过期")
	ErrTicketUsed         = errors.New("feed: 回灌票据已被使用")
	ErrTicketInvalid      = errors.New("feed: 回灌票据无效")
	ErrTicketWrongUser    = errors.New("feed: 回灌票据不属于当前用户")
	ErrTicketWrongScope   = errors.New("feed: 回灌票据不适用于该操作")
)

// IngestDataTypeActList 是允许回灌的 dataType 名。
//
// 与 secondclass.DataTypeActList 的值一致，但**不 import 那个包**：
// 这里只依赖字符串契约，改二课侧名字时两边一起改（有测试守着）。
const IngestDataTypeActList = "actList"

// IngestDataTypeActDetail 是活动详情回灌的 dataType 名。
//
// 与 secondclass.DataTypeActDetail 一致。
const IngestDataTypeActDetail = "actDetail"

// ticketErrorView 把票据错误映射成对外错误码与文案。
func ticketErrorView(err error) (code, msg string) {
	switch {
	case errors.Is(err, ErrTicketsUnavailable):
		return "ingest_unavailable", "回灌功能未启用"
	case errors.Is(err, ErrTicketMissing):
		return "ingest_ticket_missing", "缺少回灌票据（请先调用 cache_miss 获取配方）"
	case errors.Is(err, ErrTicketExpired):
		return "ingest_ticket_expired", "回灌票据已过期，请重新获取配方"
	case errors.Is(err, ErrTicketUsed):
		return "ingest_ticket_used", "回灌票据已被使用（一次性）"
	case errors.Is(err, ErrTicketWrongUser):
		return "ingest_ticket_invalid", "回灌票据不属于当前用户"
	case errors.Is(err, ErrTicketWrongScope):
		return "ingest_ticket_invalid", "回灌票据不适用于该操作"
	default:
		return "ingest_ticket_invalid", "回灌票据无效"
	}
}

func submitActivitiesHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, ok := userIDOf(c)
		if !ok {
			c.JSON(http.StatusUnauthorized, errorResponse{
				Code: "unauthorized", Message: "需要登录",
			})
			return
		}

		var req submitActivitiesRequest
		// 上限 1 MiB：单页 20 条约几十 KB，留足余量。
		// 用 MaxBytesReader 在读取层就截断，不先读进内存再判长度。
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, errorResponse{
				Code: codeInvalidParams, Message: "请求体不是合法 JSON 或超过 1MiB",
			})
			return
		}

		// 票据校验是硬门槛：没有有效票据一律拒绝。
		//
		// 这一步挡掉的是「任意登录用户无限灌库」——票据必须先从
		// cacheMiss 拿到，15 分钟有效、严格一次性。
		userIDStr := strconv.FormatInt(userID, 10)
		if err := consumeTicket(svc, req.IngestToken, userIDStr); err != nil {
			code, msg := ticketErrorView(err)
			c.JSON(http.StatusForbidden, errorResponse{Code: code, Message: msg})
			return
		}

		res, err := svc.SubmitActivities(c.Request.Context(), userID, ViaIngest, req.Activities)
		if err != nil {
			if errors.Is(err, ErrTooManyActivities) {
				c.JSON(http.StatusBadRequest, errorResponse{
					Code: codeInvalidParams, Message: err.Error(),
				})
				return
			}
			// 记一次失败：连续失败会触发退避，避免客户端反复重试打爆上游。
			_ = svc.RecordIngestFailure(c.Request.Context(), err.Error())
			c.JSON(http.StatusInternalServerError, errorResponse{
				Code: codeInternal, Message: "提交活动失败",
			})
			return
		}

		// 成功回灌：更新「上次回灌时间」，下次 /feed 就不再下发配方。
		//
		// 只有 accepted > 0 才算有效回灌——全部被跳过（脏数据）时
		// 数据并没有变新，不该重置新鲜度。
		if res.Accepted > 0 {
			if rerr := svc.RecordIngestSuccess(c.Request.Context()); rerr != nil &&
				svc.Logger() != nil {
				svc.Logger().Warn("记录回灌时间失败（不影响提交结果）",
					"err", rerr.Error())
			}
		}

		c.JSON(http.StatusOK, res)
	}
}

// submitActivityDetailHandler 接收单条活动详情并补全。
//
// 路径里的 sourceId 是上游活动 id。请求体用 ActivityDetailInput
// （只收详情才有的字段，不重复收 title/logo/addr）。
//
// 票据：与批量回灌同口径，必须带 actDetail 类型的票据。
func submitActivityDetailHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, ok := userIDOf(c)
		if !ok {
			c.JSON(http.StatusUnauthorized, errorResponse{
				Code: "unauthorized", Message: "需要登录",
			})
			return
		}

		// 路径 id 与请求体 id 必须一致：路径是权威，请求体只是冗余。
		// 不一致说明客户端搞错了，直接拒绝比猜一个更好。
		sourceID := c.Param("sourceId")

		var req ActivityDetailInput
		// 注意：这里**不能再包 MaxBytesReader**。
		//
		// 签名中间件（readAppSignBody）已经把 body 读出来并用
		// io.NopCloser 放回去了，此时再包一层 MaxBytesReader 会让
		// gin 的 ShouldBindJSON 读到意外的长度/EOF，表现为
		// 「请求体不是合法 JSON」——即使 body 本身完全合法。
		//
		// 体积上限由签名中间件的 appSignMaxBody 统一管着，这里不必重复。
		if err := c.ShouldBindJSON(&req); err != nil {
			// 把真实原因带出去：只说「不是合法 JSON」会让人无法判断
			// 到底是格式问题、体积问题还是 Content-Type 问题。
			if svc.Logger() != nil {
				svc.Logger().Warn("详情补全请求体解析失败",
					"err", err.Error(),
					"contentType", c.GetHeader("Content-Type"),
					"contentLength", c.Request.ContentLength)
			}
			c.JSON(http.StatusBadRequest, errorResponse{
				Code:    codeInvalidParams,
				Message: "请求体不是合法 JSON：" + err.Error(),
			})
			return
		}
		if req.UpstreamID != "" && req.UpstreamID != sourceID {
			c.JSON(http.StatusBadRequest, errorResponse{
				Code:    codeInvalidParams,
				Message: "路径 id 与请求体 id 不一致",
			})
			return
		}
		req.UpstreamID = sourceID

		// 票据校验：actDetail 类型的票据。
		userIDStr := strconv.FormatInt(userID, 10)
		if err := consumeTicketFor(svc, reqToken(c), userIDStr, IngestDataTypeActDetail); err != nil {
			code, msg := ticketErrorView(err)
			c.JSON(http.StatusForbidden, errorResponse{Code: code, Message: msg})
			return
		}

		if err := svc.SubmitActivityDetail(c.Request.Context(), req); err != nil {
			switch {
			case errors.Is(err, ErrDetailTargetNotFound):
				c.JSON(http.StatusNotFound, errorResponse{
					Code: codeNotFound, Message: "该活动不在内容流里（请先回灌列表）",
				})
			case errors.Is(err, ErrInvalidActivity):
				c.JSON(http.StatusBadRequest, errorResponse{
					Code: codeInvalidParams, Message: err.Error(),
				})
			default:
				c.JSON(http.StatusInternalServerError, errorResponse{
					Code: codeInternal, Message: "补全活动详情失败",
				})
			}
			return
		}

		// 详情补全不更新「上次回灌时间」：
		// 它只补单条，不代表全量列表被刷新过。
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	}
}

// reqToken 从请求体或头里取回灌票据。
//
// 支持头与体两种来源：批量回灌用体（原有口径），
// 单条补全用头更自然（体已经被详情字段占满）。
func reqToken(c *gin.Context) string {
	if v := c.GetHeader("X-Ingest-Token"); v != "" {
		return v
	}
	return ""
}

// consumeTicketFor 校验并消费指定 dataType 的票据。
func consumeTicketFor(svc *Service, token, userID string, want string) error {
	if svc.tickets == nil {
		return ErrTicketsUnavailable
	}
	if token == "" {
		return ErrTicketMissing
	}
	dt, err := svc.tickets.ConsumeIngestTicket(token, userID)
	if err != nil {
		return err
	}
	if dt != want {
		return ErrTicketWrongScope
	}
	return nil
}

// ---------- 响应体 / 请求体已移 to view.go / request.go ----------

func listHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		q := Query{}

		// 来源：未知值报 400，不静默退化成「不过滤」
		if raw := strings.TrimSpace(c.Query("source")); raw != "" {
			q.Source = SourceType(raw)
		}

		// 置顶三态：只有显式传 true/false 才筛
		if raw := strings.TrimSpace(c.Query("pinned")); raw != "" {
			b, err := strconv.ParseBool(raw)
			if err != nil {
				c.JSON(http.StatusBadRequest, errorResponse{
					Code: codeInvalidParams, Message: "pinned 只能是 true 或 false",
				})
				return
			}
			q.Pinned = &b
		}

		// 时间范围：RFC3339。格式错要报错——
		// 静默忽略会让用户以为筛了时间，实际拿到全部内容。
		if raw := strings.TrimSpace(c.Query("from")); raw != "" {
			t, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				c.JSON(http.StatusBadRequest, errorResponse{
					Code: codeInvalidParams, Message: "from 需 RFC3339",
				})
				return
			}
			q.From = t
		}
		if raw := strings.TrimSpace(c.Query("to")); raw != "" {
			t, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				c.JSON(http.StatusBadRequest, errorResponse{
					Code: codeInvalidParams, Message: "to 需 RFC3339",
				})
				return
			}
			q.To = t
		}
		// 范围自洽性：from > to 是明显的调用方错误，报错比返回空列表有用。
		if !q.From.IsZero() && !q.To.IsZero() && q.From.After(q.To) {
			c.JSON(http.StatusBadRequest, errorResponse{
				Code: codeInvalidParams, Message: "from 不能晚于 to",
			})
			return
		}

		q.Keyword = strings.TrimSpace(c.Query("q"))

		// 排序模式：默认 recommend；带搜索词且未显式指定 sort 时切到 latest（检索模式）。
		rawSort := strings.TrimSpace(c.Query("sort"))
		sortMode, ok := ParseSortMode(rawSort)
		if !ok {
			c.JSON(http.StatusBadRequest, errorResponse{
				Code: codeInvalidParams, Message: "sort 只能是 recommend、hot 或 latest",
			})
			return
		}
		if rawSort == "" && q.Keyword != "" {
			sortMode = SortLatest
		}

		limit := 0
		if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil {
				c.JSON(http.StatusBadRequest, errorResponse{
					Code: codeInvalidParams, Message: "limit 需为整数",
				})
				return
			}
			limit = n
		}

		cursor := c.Query("cursor")
		var (
			items   []*Item
			hasMore bool
			nextRaw string
			err     error
		)
		switch sortMode {
		case SortLatest:
			var page Page
			page, err = svc.List(c.Request.Context(), q, cursor, limit)
			if err == nil {
				items = page.Items
				hasMore = page.HasMore
				if page.HasMore {
					nextRaw = EncodeCursor(page.Next)
				}
			}
		case SortHot:
			var page HotPage
			page, err = svc.ListHot(c.Request.Context(), q, cursor, limit)
			if err == nil {
				items = page.Items
				hasMore = page.HasMore
				if page.HasMore {
					nextRaw = EncodeHotCursor(page.Next)
				}
			}
		default:
			uid, _ := userIDOf(c)
			var page HotPage
			page, err = svc.ListRecommend(c.Request.Context(), uid, q, cursor, limit)
			if err == nil {
				items = page.Items
				hasMore = page.HasMore
				if page.HasMore {
					nextRaw = EncodeHotCursor(page.Next)
				}
			}
		}

		if err != nil {
			switch {
			case errors.Is(err, ErrInvalidSource):
				c.JSON(http.StatusBadRequest, errorResponse{
					Code: codeInvalidSource, Message: err.Error(),
				})
			case errors.Is(err, ErrInvalidCursor):
				c.JSON(http.StatusBadRequest, errorResponse{
					Code: codeInvalidCursor, Message: "游标无法解析",
				})
			default:
				c.JSON(http.StatusInternalServerError, errorResponse{
					Code: codeInternal, Message: "读取内容流失败",
				})
			}
			return
		}

		resp := listResponse{
			Items:   make([]itemView, 0, len(items)),
			HasMore: hasMore,
			Next:    nextRaw,
		}
		for _, it := range items {
			resp.Items = append(resp.Items, viewOf(it))
		}

		// 回灌判定：只有「无条件第一页」才考虑下发刷新配方。
		//
		// 为什么限定这种请求：只有它代表「用户在拉取全量首屏」。
		// 翻页、筛选、搜索都不该触发回灌——那会让客户端在用户
		// 只是翻到第 3 页时突然去抓一遍二课接口。
		//
		// limit **不参与判定**：它只影响返回条数，不影响请求语义。
		if IsUnconditionalFirstPage(q, c.Query("cursor")) {
			uid, _ := userIDOf(c)
			// 失败只记日志，不影响 feed 返回——刷新是增强功能。
			if hint, herr := svc.MaybeOfferRefresh(c.Request.Context(), strconv.FormatInt(uid, 10)); herr == nil {
				resp.Refresh = hint
			} else if svc.Logger() != nil {
				svc.Logger().Warn("判定刷新失败（不影响 feed 返回）",
					"err", herr.Error())
			}
		}

		c.JSON(http.StatusOK, resp)
	}
}

func detailHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := strconv.ParseInt(c.Param("id"), 10, 64)
		if err != nil || id <= 0 {
			c.JSON(http.StatusBadRequest, errorResponse{
				Code: codeInvalidParams, Message: "id 需为正整数",
			})
			return
		}
		it, err := svc.Get(c.Request.Context(), id)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				c.JSON(http.StatusNotFound, errorResponse{
					Code: codeNotFound, Message: "内容不存在",
				})
				return
			}
			c.JSON(http.StatusInternalServerError, errorResponse{
				Code: codeInternal, Message: "读取内容失败",
			})
			return
		}
		c.JSON(http.StatusOK, viewOf(it))
	}
}

// bySourceHandler 是 GET /feed/secondclass/activities/:sourceId：
// 按上游活动 id 取单条（2026-12-15）。
//
// 响应形状与 /feed/:id 相同（itemView，含 payload）；
// 未进流（或已软删）返回 404 feed_not_found。
//
// **不按列表的过期/分层规则过滤**：列表只给「现在能用的」，
// 详情页看的是活动本身——活动办完了不代表信息该消失（见 Service.GetBySource）。
func bySourceHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		sourceID, err := strconv.ParseInt(c.Param("sourceId"), 10, 64)
		if err != nil || sourceID <= 0 {
			c.JSON(http.StatusBadRequest, errorResponse{
				Code: codeInvalidParams, Message: "sourceId 需为正整数",
			})
			return
		}
		it, err := svc.GetBySource(c.Request.Context(), SourceSecondclassPost, sourceID)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				c.JSON(http.StatusNotFound, errorResponse{
					Code: codeNotFound, Message: "内容不存在",
				})
				return
			}
			c.JSON(http.StatusInternalServerError, errorResponse{
				Code: codeInternal, Message: "读取内容失败",
			})
			return
		}
		c.JSON(http.StatusOK, viewOf(it))
	}
}
