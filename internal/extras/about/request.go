package about

// 请求体（入站 JSON 形状）与请求→模型映射。
//
// 从 handler.go 拆出：请求体是传输层契约，不是 handler 逻辑。

// createHistoryRequest 是新增历史条目的请求体。
type createHistoryRequest struct {
	MajorTitle  string   `json:"majorTitle"`
	MajorSort   int      `json:"majorSort"`
	Summary     string   `json:"summary"`
	VersionCode int64    `json:"versionCode"`
	VersionName string   `json:"versionName"`
	Title       string   `json:"title"`
	Notes       []string `json:"notes"`
	ReleasedAt  string   `json:"releasedAt"`
	SortOrder   int      `json:"sortOrder"`
}

// upsertAgreementRequest 是条款写入的请求体；key 从路径取，不信 body。
type upsertAgreementRequest struct {
	Title   string `json:"title"`
	Kind    string `json:"kind"`
	Content string `json:"content"`
	Version string `json:"version"`
	Sort    int    `json:"sort"`
}

// honorRequest 是管理端写入荣誉的请求体。
//
// 为什么不用 Honor 直接绑定：Honor.SortOrder 的 tag 是 `json:"-"`，
// 因为 App 侧的 /about/honors 直接序列化 []Honor，不应把内部排序权重暴露给读者。
// 但管理端**必须**能读写它，否则编辑时 sortOrder 恒为 0，
// 一改就把排序打回最前（曾经的真实缺陷）。
// 用独立请求体把「App 视图」与「管理端可写字段」分开，两边都正确。
type honorRequest struct {
	Title       string `json:"title"`
	Issuer      string `json:"issuer"`
	Level       string `json:"level"`
	Date        string `json:"date"`
	Description string `json:"description"`
	IconURL     string `json:"iconUrl"`
	// SortOrder 用 *int 而不是 int：PATCH 不传该字段时必须**保留原值**，
	// 而不是静默清成 0。用值类型无法区分「没传」与「显式传 0」，
	// 那正是上一轮「编辑把排序重置为 0」缺陷的另一半成因。
	SortOrder *int `json:"sortOrder"`
}

// toHonor 把请求体映射成模型。sortOrder 为 nil 时保留 existing 的原值。
//
// existing 传 nil 表示「新建」：此时未传 sortOrder 就落 0（新记录默认排最前）。
func (r honorRequest) toHonor(id int64, existing *Honor) Honor {
	h := Honor{
		ID: id, Title: r.Title, Issuer: r.Issuer, Level: r.Level,
		Date: r.Date, Description: r.Description, IconURL: r.IconURL,
	}
	switch {
	case r.SortOrder != nil:
		h.SortOrder = *r.SortOrder
	case existing != nil:
		h.SortOrder = existing.SortOrder
	}
	return h
}

// contributorRequest 是管理端写入人员的请求体。理由同 honorRequest：
// Contributor.SortOrder 是 `json:"-"`（App 视图不暴露排序权重），
// 管理端要用独立请求体才能读写它。
type contributorRequest struct {
	Group        string `json:"group"`
	AvatarURL    string `json:"avatarUrl"`
	Name         string `json:"name"`
	Role         string `json:"role"`
	Contribution string `json:"contribution"`
	// SortOrder 用 *int：理由同 honorRequest，PATCH 不传要保留原值。
	SortOrder *int `json:"sortOrder"`
}

// toContributor 映射成模型；sortOrder 为 nil 时保留 existing 的原值。
func (r contributorRequest) toContributor(id int64, existing *Contributor) Contributor {
	p := Contributor{
		ID: id, Group: r.Group, AvatarURL: r.AvatarURL, Name: r.Name,
		Role: r.Role, Contribution: r.Contribution,
	}
	switch {
	case r.SortOrder != nil:
		p.SortOrder = *r.SortOrder
	case existing != nil:
		p.SortOrder = existing.SortOrder
	}
	return p
}
