package flow

// 请求体（入站 JSON 形状）。
//
// 从 handler.go 拆出：请求体是传输层契约，不是 handler 逻辑。

type loginReq struct {
	Method   string `json:"method"` // school / password / mailcode / idcard
	DeviceID string `json:"deviceId"`

	// school
	SchoolMethod string `json:"schoolMethod"` // password / wechat / phone
	StudentNo    string `json:"studentNo"`
	Password     string `json:"password"`
	Phone        string `json:"phone"`
	Code         string `json:"code"`
	WechatCode   string `json:"wechatCode"`
	// school：客户端已完成学校登录，交上来的凭据
	Ticket string `json:"ticket"`
	Cookie string `json:"cookie"`
	// GoAdminTgt 是统一身份认证的全局登录态 cookie；教务取数（专业/班级/年级）需要它。
	GoAdminTgt string `json:"goAdminTgt"`
	// XSGZToken 是学工系统的 access token；唯一数据源取全量档案需要它。
	XSGZToken string `json:"xsgzToken"`

	// mailcode
	Email string `json:"email"`

	// idcard
	IDCardSuffix4 string `json:"idCardSuffix4"`
	NameInitials  string `json:"nameInitials"`
}
