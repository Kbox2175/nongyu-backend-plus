package activity

import "time"

// 响应视图（对外 JSON 形状）。
//
// 从 handler.go 拆出：这些 struct 是**协议契约**，不是 handler 逻辑。

type publicView struct {
	ID            int64          `json:"id"`
	Title         string         `json:"title"`
	Summary       string         `json:"summary"`
	Description   string         `json:"description"`
	Location      string         `json:"location"`
	StartsAt      time.Time      `json:"startsAt"`
	EndsAt        time.Time      `json:"endsAt"`
	CoverURL      string         `json:"coverUrl,omitempty"`
	PageURL       string         `json:"pageUrl,omitempty"`
	TempSchema    []FieldSpec    `json:"tempSchema,omitempty"`
	UniquePerUser bool           `json:"uniquePerUser"`
	Extra         map[string]any `json:"extra,omitempty"`
	PublishedAt   *time.Time     `json:"publishedAt,omitempty"`
}

type adminView struct {
	ID             int64          `json:"id"`
	Title          string         `json:"title"`
	Summary        string         `json:"summary"`
	Description    string         `json:"description"`
	Location       string         `json:"location"`
	StartsAt       time.Time      `json:"startsAt"`
	EndsAt         time.Time      `json:"endsAt"`
	CoverObjectKey string         `json:"coverObjectKey,omitempty"`
	CoverURL       string         `json:"coverUrl,omitempty"`
	DistPrefix     string         `json:"distPrefix,omitempty"`
	PageURL        string         `json:"pageUrl,omitempty"`
	Status         Status         `json:"status"`
	TempTableName  string         `json:"tempTableName,omitempty"`
	TempSchema     []FieldSpec    `json:"tempSchema,omitempty"`
	UniquePerUser  bool           `json:"uniquePerUser"`
	Extra          map[string]any `json:"extra,omitempty"`
	PublishedAt    *time.Time     `json:"publishedAt,omitempty"`
	CreatedBy      int64          `json:"createdBy"`
	CreatedAt      time.Time      `json:"createdAt"`
	UpdatedAt      time.Time      `json:"updatedAt"`
}

func toPublicView(a *Activity) publicView {
	return publicView{
		ID:            a.ID,
		Title:         a.Title,
		Summary:       a.Summary,
		Description:   a.Description,
		Location:      a.Location,
		StartsAt:      a.StartsAt,
		EndsAt:        a.EndsAt,
		CoverURL:      a.CoverURL(),
		PageURL:       a.PageURL(),
		TempSchema:    a.TempSchema,
		UniquePerUser: a.UniquePerUser,
		Extra:         a.Extra,
		PublishedAt:   a.PublishedAt,
	}
}

func toAdminView(a *Activity) adminView {
	return adminView{
		ID:             a.ID,
		Title:          a.Title,
		Summary:        a.Summary,
		Description:    a.Description,
		Location:       a.Location,
		StartsAt:       a.StartsAt,
		EndsAt:         a.EndsAt,
		CoverObjectKey: a.CoverObjectKey,
		CoverURL:       a.CoverURL(),
		DistPrefix:     a.DistPrefix,
		PageURL:        a.PageURL(),
		Status:         a.Status,
		TempTableName:  a.TempTableName,
		TempSchema:     a.TempSchema,
		UniquePerUser:  a.UniquePerUser,
		Extra:          a.Extra,
		PublishedAt:    a.PublishedAt,
		CreatedBy:      a.CreatedBy,
		CreatedAt:      a.CreatedAt,
		UpdatedAt:      a.UpdatedAt,
	}
}
