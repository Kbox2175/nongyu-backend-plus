package user

// 公开资料字段（2026-12-14）。
//
// ## 两种字段
//
// 1. **始终公开**（作为「个人形象」的一部分，不算隐私）：
//    userId / nickname / avatarUrl / coverUrl / badge / publicTags
//    —— 这些本来就是用户在社区里的展示名，搜用户、加好友、看主页都要用。
//
// 2. **可选公开**（学籍档案类，需用户在设置里逐字段开启）：
//    college / major / className / grade / gender / nation /
//    politicalStatus / studyDuration / specialty / qq
//
// 3. **永不公开**（PII，即使用户想开也不行）：
//    name（真名）/ idCardSealed / idCardSuffix4 / email / personalPhone /
//    homePhone / homeAddress / birthday / examNo / enrollmentDate /
//    fullAddress 等。
//
// ## 为什么是白名单（默认全关）
//
// 隐私优先：没明确说「可以公开」的字段一律不出现。
// 若做成黑名单（默认全开），新增一个档案字段就会悄悄变成公开的——
// 那是会出事故的默认值。

import (
	"context"
	"sort"
	"strings"

	"nongyu-backend-plus/internal/apperr"
	"nongyu-backend-plus/internal/platform"
)

// 可被用户选择公开的字段名（对外 API 用的 camelCase）。
//
// 加字段时只改这里：表的 public_fields 存的就是这些名字。
const (
	FieldCollege         = "college"
	FieldMajor           = "major"
	FieldClassName       = "className"
	FieldGrade           = "grade"
	FieldGender          = "gender"
	FieldNation          = "nation"
	FieldPoliticalStatus = "politicalStatus"
	FieldStudyDuration   = "studyDuration"
	FieldSpecialty       = "specialty"
	FieldQQ              = "qq"
)

// PublicFieldWhitelist 是全部可公开字段（校验用）。
//
// **真名、身份证、邮箱、电话、住址、生日、考生号不在其中**——
// 用户想开也开不了，见文件头「永不公开」。
var PublicFieldWhitelist = map[string]bool{
	FieldCollege:         true,
	FieldMajor:           true,
	FieldClassName:       true,
	FieldGrade:           true,
	FieldGender:          true,
	FieldNation:          true,
	FieldPoliticalStatus: true,
	FieldStudyDuration:   true,
	FieldSpecialty:       true,
	FieldQQ:              true,
}

// normalizePublicFields 校验并规范化用户提交的字段名列表。
//
//   - 去空白、去重、按字典序排序（存储与比较稳定）；
//   - **非法字段名（不在白名单）报错**而不是静默忽略：用户以为开了
//     「公开手机号」，实际没开却以为开了，比报错更糟。
func normalizePublicFields(fields []string) ([]string, error) {
	seen := make(map[string]bool, len(fields))
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if !PublicFieldWhitelist[f] {
			return nil, apperr.Errorf(apperr.CodeValidationFailed,
				"字段 %q 不可公开或不存在", f)
		}
		if seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	sort.Strings(out)
	return out, nil
}

// SetPublicFields 设置自己允许公开的字段（整批替换）。
func (s *Service) SetPublicFields(ctx context.Context, userID int64, fields []string) ([]string, error) {
	norm, err := normalizePublicFields(fields)
	if err != nil {
		return nil, err
	}
	if err := s.profiles.SetPublicFields(ctx, userID, norm); err != nil {
		return nil, err
	}
	return norm, nil
}

// PublicProfile 是 GET /users/:id/nongyu 的响应。
//
// 只包含两层：
//   - 始终公开的形象字段（nickname/头像/封面/称号/标签）
//   - 用户明确开启的可选字段（college 等，未开启则不出现）
type PublicProfile struct {
	Anonymous  bool     `json:"anonymous,omitempty"`
	UserID     *int64   `json:"userId"`
	Nickname   string   `json:"nickname"`
	CoverURL   string   `json:"coverUrl"`
	Badge      string   `json:"badge"`
	AvatarURL  string   `json:"avatarUrl"`
	PublicTags []string `json:"publicTags"`
	IsFriend   bool     `json:"isFriend"`

	// 以下仅当用户在 public_fields 里开启时才出现（omitempty）。
	College         string `json:"college,omitempty"`
	Major           string `json:"major,omitempty"`
	ClassName       string `json:"className,omitempty"`
	Grade           string `json:"grade,omitempty"`
	Gender          string `json:"gender,omitempty"`
	Nation          string `json:"nation,omitempty"`
	PoliticalStatus string `json:"politicalStatus,omitempty"`
	StudyDuration   string `json:"studyDuration,omitempty"`
	Specialty       string `json:"specialty,omitempty"`
	QQ              string `json:"qq,omitempty"`

	// Stats 是该用户公开帖的互动总量（只统计 published 且非匿名帖）。
	// 由装配层注入（identity 不 import post 域）。
	Stats *PublicStats `json:"stats,omitempty"`
}

// PublicStats 是公开帖的互动统计。
type PublicStats struct {
	PostCount     int `json:"postCount"`
	ClickCount    int `json:"clickCount"`
	LikeCount     int `json:"likeCount"`
	FavoriteCount int `json:"favoriteCount"`
}

// StatsProvider 取某用户的公开帖统计。
//
// 由装配层注入（identity 不 import post 域）。返回 nil 表示不提供统计。
type StatsProvider func(ctx context.Context, userID int64) (*PublicStats, error)

// BindStatsProvider 接入公开帖统计能力。
func (s *Service) BindStatsProvider(p StatsProvider) {
	s.statsProvider = p
}

// PublicProfileOf 组装某用户的公开资料（非本人视角）。
func (s *Service) PublicProfileOf(ctx context.Context, userID int64, isFriend bool) (*PublicProfile, error) {
	return s.PublicProfileForViewer(ctx, userID, 0, isFriend)
}

// PublicProfileForViewer 组装某用户的公开资料。
// 当目标用户开启「完全匿名（隐身）」且调用者不是本人时，仅返回匿名占位与头像，
// 隐藏 userId（null）、昵称及一切资料和作品统计。
func (s *Service) PublicProfileForViewer(ctx context.Context, userID, viewerID int64, isFriend bool) (*PublicProfile, error) {
	p, err := s.profiles.ByUserID(ctx, userID)
	if platform.IsNotFound(err) {
		return nil, apperr.Errorf(apperr.CodeNotFound, "用户不存在")
	}
	if err != nil {
		return nil, err
	}

	if p.AnonymousMode && viewerID != userID {
		return &PublicProfile{
			Anonymous:  true,
			UserID:     nil,
			Nickname:   "匿名用户",
			AvatarURL:  ResolveAvatarURL(userID, p.AvatarURL),
			PublicTags: []string{},
		}, nil
	}

	uid := userID
	out := &PublicProfile{
		UserID:     &uid,
		Nickname:   ResolveNickname(userID, p.Nickname),
		CoverURL:   p.CoverURL,
		Badge:      p.Badge,
		AvatarURL:  ResolveAvatarURL(userID, p.AvatarURL),
		PublicTags: p.PublicTags,
		IsFriend:   isFriend,
	}
	if out.PublicTags == nil {
		out.PublicTags = []string{}
	}

	// 只有用户明确开启的字段才填；白名单在写入时已校验过，
	// 这里再过滤一次是防御（旧数据或直接改库可能带脏值）。
	for _, f := range p.PublicFields {
		if !PublicFieldWhitelist[f] {
			continue
		}
		switch f {
		case FieldCollege:
			out.College = p.College
		case FieldMajor:
			out.Major = p.Major
		case FieldClassName:
			out.ClassName = p.ClassName
		case FieldGrade:
			out.Grade = p.Grade
		case FieldGender:
			out.Gender = p.Gender
		case FieldNation:
			out.Nation = p.Nation
		case FieldPoliticalStatus:
			out.PoliticalStatus = p.PoliticalStatus
		case FieldStudyDuration:
			out.StudyDuration = p.StudyDuration
		case FieldSpecialty:
			out.Specialty = p.Specialty
		case FieldQQ:
			out.QQ = p.QQ
		}
	}

	// 公开帖统计：由装配层注入（identity 不 import post 域）。
	// 失败不回错——统计是附加信息，拿不到就不显示，不该让整个主页 500。
	if s.statsProvider != nil {
		if st, err := s.statsProvider(ctx, userID); err == nil && st != nil {
			out.Stats = st
		}
	}
	return out, nil
}
