package about

// 响应形状（对外 JSON）。
//
// 从 handler.go 拆出：这些 struct 是**协议契约**，不是 handler 逻辑。

// historyResponse 包一层对象而不是裸数组。
//
// 裸数组无法在不破坏客户端的前提下追加顶层字段（例如将来的 fetchedAt
// 或「历史共几页」）；about 的历史天然会带「当前版本」这类顶层上下文，
// 所以从一开始就给一个可扩展的外壳。
type historyResponse struct {
	// CurrentVersionCode 是当前最新发布的 versionCode，0 表示还没有任何发布。
	CurrentVersionCode int64          `json:"currentVersionCode"`
	Groups             []HistoryGroup `json:"groups"`
}

type honorsResponse struct {
	Items []Honor `json:"items"`
}

type contributorsResponse struct {
	Items []Contributor `json:"items"`
}

type agreementsResponse struct {
	Items []Agreement `json:"items"`
}

// adminHistoryItem 是管理端读历史时的形状（含分组与排序键）。
type adminHistoryItem struct {
	ID          int64    `json:"id"`
	MajorTitle  string   `json:"majorTitle"`
	MajorSort   int      `json:"majorSort"`
	Summary     string   `json:"summary,omitempty"`
	VersionCode int64    `json:"versionCode"`
	VersionName string   `json:"versionName"`
	Title       string   `json:"title"`
	Notes       []string `json:"notes"`
	ReleasedAt  string   `json:"releasedAt,omitempty"`
	SortOrder   int      `json:"sortOrder"`
}
