package user

import "nongyu-backend-plus/internal/platform"

// 响应体（对外 JSON 形状）与视图组装。
//
// 从 handler.go 拆出：这些 struct 是**协议契约**，不是 handler 逻辑。

// profileResp 是画像的对外形状。
//
// **默认不含**身份证号与密文；只有管理台详情端点显式加 idCardSuffix4。
// 「允许返回身份证」是 ADR-0002 的决定，但只对显式授权的端点开放，不是默认字段。
type profileResp struct {
	StudentNo string `json:"studentNo,omitempty"`
	Name      string `json:"name"`
	Nickname  string `json:"nickname"`
	College   string `json:"college"`
	Major     string `json:"major"`
	ClassName string `json:"className"`
	Grade     string `json:"grade"`
	QQ        string `json:"qq"`
	AvatarURL string `json:"avatarUrl"`
	// IDCardSuffix4 仅在管理台详情端点填充。
	IDCardSuffix4 string `json:"idCardSuffix4,omitempty"`
}

// schoolMeResp 是「学校的我」的响应：只有学校档案字段。
//
// 为什么要把两类字段拆开（2026-12-11 维护者要求）：
//   - 学校字段来自教务同步，用户改不了，属于「学籍事实」；
//   - 农屿字段是用户自己经营的对外形象，属于「社区身份」。
//
// 混在一个响应里会让客户端分不清「哪些能改」，也容易把学籍信息
// 顺手渲染到公开主页上——那不是这个接口的意图。
type schoolMeResp struct {
	StudentNo string `json:"studentNo,omitempty"`
	Name      string `json:"name"`
	College   string `json:"college"`
	Major     string `json:"major"`
	ClassName string `json:"className"`
	Grade     string `json:"grade"`
	// 以下来自教务档案页，学校字段但更细（见 model.Profile 的注释）。
	Gender           string `json:"gender,omitempty"`
	Nation           string `json:"nation,omitempty"`
	PoliticalStatus  string `json:"politicalStatus,omitempty"`
	EducationLevel   string `json:"educationLevel,omitempty"`
	EnrollmentStatus string `json:"enrollmentStatus,omitempty"`
}

// nongyuMeResp 是「农屿的我」的响应：社区身份字段。
//
// 这份是**公开形象**：昵称、封面、称号、标签都是给其他人看的。
// 所以这里不放姓名、学院、学号——那些属于学校的我。
// QQ 也不放：它只在「学校的我」里作为联系方式出现。
type nongyuMeResp struct {
	UserID        int64    `json:"userId"`
	Nickname      string   `json:"nickname"`
	CoverURL      string   `json:"coverUrl"`
	Badge         string   `json:"badge"`
	AvatarURL     string   `json:"avatarUrl"`
	PublicTags    []string `json:"publicTags"`
	Searchable    bool     `json:"searchable"`
	AnonymousMode bool     `json:"anonymousMode"`
}

// toNongyuMe 组装农屿视图。
//
// PublicTags 为空时返回空数组而不是 null：客户端直接遍历即可，
// 不必到处判空。数据库侧存的是 '{}'，这里只是把 nil 兜住。
func toNongyuMe(p platform.Profile) nongyuMeResp {
	tags := p.PublicTags
	if tags == nil {
		tags = []string{}
	}
	return nongyuMeResp{
		UserID:        p.UserID,
		Nickname:      p.Nickname,
		CoverURL:      p.CoverURL,
		Badge:         p.Badge,
		AvatarURL:     p.AvatarURL,
		PublicTags:    tags,
		Searchable:    p.Searchable,
		AnonymousMode: p.AnonymousMode,
	}
}
