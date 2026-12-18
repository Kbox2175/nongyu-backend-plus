package release

// 响应形状（对外 JSON）。
//
// 从 handler.go 拆出：这些 struct 是**协议契约**，不是 handler 逻辑。

// latestView 是 /latest 的响应体。
//
// 刻意只给客户端**需要**的字段：objectKey 与对象存储信息一律不下发。
type latestView struct {
	// HasRelease=false 表示该应用还没有任何已发布版本（正常态，不是错误）。
	HasRelease              bool   `json:"hasRelease"`
	ApplicationID           string `json:"applicationId,omitempty"`
	VersionCode             int64  `json:"versionCode,omitempty"`
	VersionName             string `json:"versionName,omitempty"`
	MinSdk                  int    `json:"minSdk,omitempty"`
	MinSupportedVersionCode int64  `json:"minSupportedVersionCode,omitempty"`
	Changelog               string `json:"changelog,omitempty"`
	Size                    int64  `json:"size,omitempty"`
	SHA256                  string `json:"sha256,omitempty"`
	// DownloadURL 只指向本服务，**不是**对象存储地址或预签名 URL。
	DownloadURL string     `json:"downloadUrl,omitempty"`
	UpdatedAt   string     `json:"updatedAt,omitempty"`
	Patch       *patchView `json:"patch,omitempty"`
}

// patchView 描述一条可用的增量补丁信息（用于 /latest 响应与管理端上传回执）。
type patchView struct {
	Algorithm       string `json:"algorithm"`
	FromVersionCode int64  `json:"fromVersionCode"`
	ToVersionCode   int64  `json:"toVersionCode"`
	Size            int64  `json:"size"`
	SHA256          string `json:"sha256"`
	TargetAPKSHA256 string `json:"targetApkSha256"`
	DownloadURL     string `json:"downloadUrl"`
}

// releaseView 是上传成功后的响应体（不含对象 key 等内部字段）。
type releaseView struct {
	ApplicationID           string `json:"applicationId"`
	VersionCode             int64  `json:"versionCode"`
	VersionName             string `json:"versionName"`
	MinSdk                  int    `json:"minSdk,omitempty"`
	MinSupportedVersionCode int64  `json:"minSupportedVersionCode,omitempty"`
	Changelog               string `json:"changelog,omitempty"`
	Size                    int64  `json:"size"`
	SHA256                  string `json:"sha256"`
	DownloadURL             string `json:"downloadUrl"`
	CreatedAt               string `json:"createdAt"`
}

func toLatestView(rec *Release) latestView {
	return toLatestViewWithPatch(rec, nil)
}

func toLatestViewWithPatch(rec *Release, p *ReleasePatch) latestView {
	return latestView{
		HasRelease:              true,
		ApplicationID:           rec.AppID,
		VersionCode:             rec.VersionCode,
		VersionName:             rec.VersionName,
		MinSdk:                  rec.MinSdk,
		MinSupportedVersionCode: rec.MinSupportedVersionCode,
		Changelog:               rec.Changelog,
		Size:                    rec.Size,
		SHA256:                  rec.SHA256,
		DownloadURL:             DownloadPath(rec.VersionCode),
		UpdatedAt:               rec.CreatedAt.UTC().Format("2006-01-02T15:04:05Z07:00"),
		Patch:                   toPatchView(p),
	}
}

func toPatchView(p *ReleasePatch) *patchView {
	if p == nil {
		return nil
	}
	return &patchView{
		Algorithm:       p.Algorithm,
		FromVersionCode: p.FromVersionCode,
		ToVersionCode:   p.ToVersionCode,
		Size:            p.PatchSize,
		SHA256:          p.PatchSHA256,
		TargetAPKSHA256: p.TargetAPKSHA256,
		DownloadURL:     DownloadPatchPath(p.ToVersionCode, p.FromVersionCode),
	}
}

func toReleaseView(rec *Release) releaseView {
	return releaseView{
		ApplicationID:           rec.AppID,
		VersionCode:             rec.VersionCode,
		VersionName:             rec.VersionName,
		MinSdk:                  rec.MinSdk,
		MinSupportedVersionCode: rec.MinSupportedVersionCode,
		Changelog:               rec.Changelog,
		Size:                    rec.Size,
		SHA256:                  rec.SHA256,
		DownloadURL:             DownloadPath(rec.VersionCode),
		CreatedAt:               rec.CreatedAt.UTC().Format("2006-01-02T15:04:05Z07:00"),
	}
}
