// Package guides 是「新手引导覆盖层配置」业务域。
//
// 契约（2026-12-17 与客户端对齐）：
//
//	GET  /guides/:key       取一份引导配置（需 Bearer）
//	POST /guides/:key/seen  上报已看 / 已跳过（需 Bearer）
//
// 设计要点：
//   - 配置整份存 JSONB（steps 里字段多且都可空），服务端只做校验 + 透传；
//   - 客户端按「本地 seenVersion < version」决定是否展示，
//     所以 seen 表只存每个用户每个 key 的最高已见版本（天然幂等）；
//   - 成功响应直接返回业务结构体（无 Result 信封），错误统一 {code,message}。
package guides

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"nongyu-backend-plus/internal/apperr"
)

// Contract 常量：路径与字段约束。
const (
	// BasePath 是 App 侧路由前缀。
	BasePath = "/guides"
	// MaxKeyLen 是 guide key 的长度上限。
	//
	// key 会出现在 URL 路径与日志里，限长避免把任意长串当 key。
	MaxKeyLen = 64
	// MaxSteps 是单份配置最多步数。
	MaxSteps = 50
	// MaxStepText 是单步说明文字最大长度（按字符）。
	MaxStepText = 500
	// MaxConfirmText 是确认按钮文案长度上限。
	MaxConfirmText = 32
)

// 允许的枚举值（契约里的闭集）。
var (
	validPlacement = map[string]bool{
		"below": true, "above": true, "left": true,
		"right": true, "center": true, "top": true, "bottom": true,
	}
	validMaskShape = map[string]bool{
		"rounded_rect": true, "circle": true,
	}
	validImagePosition = map[string]bool{
		"above_text": true, "below_text": true,
		"left": true, "right": true, "screen_center": true,
	}
)

// Guide 是一份引导配置。
//
// JSON 形状与契约逐字对齐（客户端直接按这些字段名解析）。
type Guide struct {
	GuideKey   string `json:"guideKey"`
	Version    int    `json:"version"`
	Enabled    bool   `json:"enabled"`
	TargetPage string `json:"targetPage,omitempty"`
	// Skippable 全局是否允许跳过。契约说「默认 true」，
	// 所以用指针：nil（配置里没写）与 false（明确不允许）要区分开。
	Skippable *bool  `json:"skippable,omitempty"`
	Steps     []Step `json:"steps"`
}

// Step 是引导的一步。
type Step struct {
	StepID     string `json:"stepId"`
	TargetPage string `json:"targetPage,omitempty"`

	Mask *Mask `json:"mask,omitempty"`

	// 可空开关（契约里都是「bool?, 可空开关」，用指针区分「没写」与「写 false」）：
	// 客户端按「默认值」解释它们。
	MaskClickable   *bool `json:"maskClickable,omitempty"`
	TargetClickable *bool `json:"targetClickable,omitempty"`

	Spotlight *Spotlight `json:"spotlight,omitempty"`

	Text    string  `json:"text"`
	TextBox TextBox `json:"textBox"`

	RequireConfirm *bool  `json:"requireConfirm,omitempty"`
	ConfirmText    string `json:"confirmText,omitempty"`
	Skippable      *bool  `json:"skippable,omitempty"`

	Image *Image `json:"image,omitempty"`
}

// Mask 是暗色遮挡配置。
//
// 字段全部不带 omitempty：客户端按契约字段名解析，缺字段可能被判为
// 「未配置」而不是「用默认值」。指针字段在没有值时输出 null。
type Mask struct {
	Enabled  *bool    `json:"enabled"`
	DimAlpha *float64 `json:"dimAlpha"`
	// Shape 取 rounded_rect / circle；空串时不输出（留给客户端默认）。
	Shape     string `json:"shape,omitempty"`
	CornerDp  *int   `json:"cornerDp"`
	PaddingDp *int   `json:"paddingDp"`
}

// Spotlight 指向被高亮的区域：优先 anchorKey，回落 rect。
type Spotlight struct {
	AnchorKey string `json:"anchorKey,omitempty"`
	Rect      *Rect  `json:"rect,omitempty"`
}

// Rect 是归一化（0.0..1.0）的屏幕比例矩形。
type Rect struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// TextBox 是说明文字的定位与尺寸。
type TextBox struct {
	// Placement 取 below/above/left/right/center/top/bottom。
	Placement string `json:"placement"`
	OffsetX   int    `json:"offsetX"`
	OffsetY   int    `json:"offsetY"`
	WidthDp   int    `json:"widthDp"`
	// HeightDp 可空（自适应高度）。nil 时输出 null。
	HeightDp *int `json:"heightDp"`
}

// Image 是可选配图。
type Image struct {
	URL string `json:"url"`
	// Position 取 above_text/below_text/left/right/screen_center。
	Position string `json:"position"`
	WidthDp  int    `json:"widthDp"`
	HeightDp int    `json:"heightDp"`
}

// ErrGuideNotFound 表示该 key 没有配置。
var ErrNotFound = apperr.Errorf(apperr.CodeNotFound, "指导配置不存在")

// ErrInvalidGuide 表示配置结构不合法（管理端写入时用）。
var ErrInvalidGuide = errors.New("guides: 配置不合法")

// ParseSteps 把存储里的 JSONB 文本解成 Step 切片，并校验结构。
//
// 为什么解析与校验放在这里而不是存储层：
//
//	存储层只存 JSONB，结构语义属于本域的契约。
func ParseSteps(raw []byte) ([]Step, error) {
	var steps []Step
	if err := json.Unmarshal(raw, &steps); err != nil {
		return nil, fmt.Errorf("%w：steps 不是合法 JSON：%v", ErrInvalidGuide, err)
	}
	if err := validateSteps(steps); err != nil {
		return nil, err
	}
	return steps, nil
}

// validateSteps 校验必填项与枚举闭集。
//
// 只校验结构性约束（契约里明确「必填」与「取什么值」的字段），
// 不替客户端判断视觉合理性（比如 offset 是否过大）——那是配置者的责任。
func validateSteps(steps []Step) error {
	if len(steps) == 0 {
		return fmt.Errorf("%w：steps 不能为空", ErrInvalidGuide)
	}
	if len(steps) > MaxSteps {
		return fmt.Errorf("%w：steps 超过 %d 步", ErrInvalidGuide, MaxSteps)
	}
	seenID := map[string]bool{}
	for i, st := range steps {
		where := fmt.Sprintf("steps[%d]", i)
		if strings.TrimSpace(st.StepID) == "" {
			return fmt.Errorf("%w：%s 缺少 stepId", ErrInvalidGuide, where)
		}
		if seenID[st.StepID] {
			return fmt.Errorf("%w：stepId 重复：%s", ErrInvalidGuide, st.StepID)
		}
		seenID[st.StepID] = true

		if strings.TrimSpace(st.Text) == "" {
			return fmt.Errorf("%w：%s 缺少 text", ErrInvalidGuide, where)
		}
		if n := len([]rune(st.Text)); n > MaxStepText {
			return fmt.Errorf("%w：%s 的 text 超过 %d 字", ErrInvalidGuide, where, MaxStepText)
		}
		if st.TextBox.Placement == "" {
			return fmt.Errorf("%w：%s 缺少 textBox.placement", ErrInvalidGuide, where)
		}
		if !validPlacement[st.TextBox.Placement] {
			return fmt.Errorf("%w：%s 的 textBox.placement 非法：%q",
				ErrInvalidGuide, where, st.TextBox.Placement)
		}
		if st.Mask != nil && st.Mask.Shape != "" && !validMaskShape[st.Mask.Shape] {
			return fmt.Errorf("%w：%s 的 mask.shape 非法：%q",
				ErrInvalidGuide, where, st.Mask.Shape)
		}
		if st.Image != nil {
			if strings.TrimSpace(st.Image.URL) == "" {
				return fmt.Errorf("%w：%s 的 image.url 不能为空", ErrInvalidGuide, where)
			}
			if st.Image.Position != "" && !validImagePosition[st.Image.Position] {
				return fmt.Errorf("%w：%s 的 image.position 非法：%q",
					ErrInvalidGuide, where, st.Image.Position)
			}
		}
		// 开启遮挡时必须给定位（anchorKey 或 rect），否则客户端不知道高亮哪。
		// 契约：「spotlight (object?, 开启遮挡时必填)」。
		if st.Mask != nil && (st.Mask.Enabled == nil || *st.Mask.Enabled) {
			if st.Spotlight == nil {
				return fmt.Errorf("%w：%s 开启了遮挡但缺少 spotlight", ErrInvalidGuide, where)
			}
			if strings.TrimSpace(st.Spotlight.AnchorKey) == "" && st.Spotlight.Rect == nil {
				return fmt.Errorf("%w：%s 的 spotlight 既无 anchorKey 也无 rect",
					ErrInvalidGuide, where)
			}
		}
		if n := len([]rune(st.ConfirmText)); n > MaxConfirmText {
			return fmt.Errorf("%w：%s 的 confirmText 超过 %d 字",
				ErrInvalidGuide, where, MaxConfirmText)
		}
	}
	return nil
}

// ValidateKey 校验 guide key。
//
// 只允许字母数字与下划线/短横线：key 会进 URL 路径，限字符集避免歧义
// （比如带 / 或 % 的 key 会在路由匹配上出意外）。
func ValidateKey(key string) error {
	if key == "" {
		return fmt.Errorf("%w：guideKey 不能为空", ErrInvalidGuide)
	}
	if len(key) > MaxKeyLen {
		return fmt.Errorf("%w：guideKey 超过 %d 字符", ErrInvalidGuide, MaxKeyLen)
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '_' || c == '-'
		if !ok {
			return fmt.Errorf("%w：guideKey 只能含字母数字下划线与短横线：%q",
				ErrInvalidGuide, key)
		}
	}
	return nil
}
