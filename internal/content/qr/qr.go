// Package qr 是二维码签发与统一解析。
//
// ## 职责边界
//
// 本包只管「码」这件事：生成、过期、吊销、按码反查目标。
// **不负责加好友、不负责入群**——那些是 friend / chat 域的事。
//
// 这么切是因为扫码的目标类型会变多（个人、群聊，将来可能有活动、
// 帖子分享），但「一个随机短码指向某个目标」这套机制是共用的。
// 若把入群逻辑塞进来，每加一种目标类型都要改本包。
//
// ## 为什么码要存库
//
// 见 migrations/0033 的说明：无状态签名 token 无法单独吊销、
// 无法限制刷新频率。个人码泄露后只能等过期是不可接受的。
package qr

import (
	"context"
	"errors"
	"time"
)

// Kind 是二维码指向的目标类型。
type Kind string

const (
	// KindUser 指向一个用户（加好友用）。
	KindUser Kind = "user"
	// KindGroup 指向一个群会话（加群用）。
	KindGroup Kind = "group"
)

// Valid 判断 Kind 是否是合法取值。
func (k Kind) Valid() bool {
	return k == KindUser || k == KindGroup
}

// Token 是一张已签发的二维码。
type Token struct {
	Code      string
	Kind      Kind
	TargetID  int64
	IssuedBy  int64
	ExpiresAt time.Time
	RevokedAt *time.Time
	CreatedAt time.Time
}

// Expired 判断是否已过期。
func (t *Token) Expired(now time.Time) bool {
	return !now.Before(t.ExpiresAt)
}

// Usable 判断这张码当前是否可用（未吊销、未过期）。
func (t *Token) Usable(now time.Time) bool {
	return t.RevokedAt == nil && !t.Expired(now)
}

// 哨兵错误。
var (
	// ErrTokenNotFound 表示码不存在。
	ErrTokenNotFound = errors.New("qr: 二维码不存在")
	// ErrTokenExpired 表示码已过期。
	ErrTokenExpired = errors.New("qr: 二维码已过期")
	// ErrTokenRevoked 表示码已被吊销。
	ErrTokenRevoked = errors.New("qr: 二维码已失效")
)

// Repo 是二维码的存储契约。
type Repo interface {
	// Create 插入一张码。
	Create(ctx context.Context, t *Token) error
	// FindByCode 按码反查。不存在返回 ErrTokenNotFound。
	//
	// 不过滤过期：调用方要能区分「不存在」「已过期」「已吊销」，
	// 三种情况给用户的提示不同。
	FindByCode(ctx context.Context, code string) (*Token, error)
	// Revoke 吊销一张码（幂等）。不存在返回 ErrTokenNotFound。
	Revoke(ctx context.Context, code string, at time.Time) error
	// RevokeByTarget 吊销某目标的全部有效码，返回吊销数量。
	//
	// 刷新二维码时先吊销旧的再签新的：否则旧码一直有效，
	// 「刷新」就成了「多发一张」。
	RevokeByTarget(ctx context.Context, kind Kind, targetID int64, at time.Time) (int64, error)
	// ListActiveByTarget 返回某目标当前未吊销的码里最新的一张；没有返回 nil。
	//
	// 只取「未吊销」不取「未过期」：过期判断交给服务层，
	// 因为判断需要时钟，而时钟不该塞进存储层。
	ListActiveByTarget(ctx context.Context, kind Kind, targetID int64) (*Token, error)
}
