package flow

// 响应体（对外 JSON 形状）。
//
// 从 handler.go 拆出：这些 struct 是**协议契约**，不是 handler 逻辑。

type loginResp struct {
	Token string `json:"token"`
	// ExpiresAt 用 Unix 秒，避免时区歧义。
	ExpiresAt int64 `json:"expiresAt"`
	IsNew     bool  `json:"isNew"`
	// ProfileIncomplete 为真表示专业/班级/年级暂缺（教务源没抓到），登录本身成功。
	ProfileIncomplete bool `json:"profileIncomplete"`
	User              struct {
		ID        int64  `json:"id"`
		StudentNo string `json:"studentNo"`
		Name      string `json:"name"`
		Nickname  string `json:"nickname"`
		College   string `json:"college"`
		Major     string `json:"major"`
		ClassName string `json:"className"`
		Grade     string `json:"grade"`
		AvatarURL string `json:"avatarUrl"`
	} `json:"user"`
}
