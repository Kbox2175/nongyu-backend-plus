package app

// 二维码解析的装配适配：把 qr 域需要的「目标预览」与「关系判断」
// 接到 friend / chat 两个域上。
//
// ## 为什么放在装配层
//
// qr 包不知道「用户」和「群」长什么样——那是 friend / chat 的事。
// 若让 qr 直接 import 它们，加一种新的扫码目标（活动、帖子分享）
// 就要改 qr 包本身；放在装配层则只加一个分支。
//
// 这与 message_wiring / feed_adapter 是同一个思路：
// 跨域协作在装配层完成，域之间保持独立。

import (
	"context"
	"strconv"

	"github.com/gin-gonic/gin"

	"nongyu-backend-plus/internal/content/chat"
	"nongyu-backend-plus/internal/content/friend"
	"nongyu-backend-plus/internal/content/qr"
	"nongyu-backend-plus/internal/platform"
)

// qrUserLookupFrom 用 identity 的 ProfileRepo 构造用户展示信息查询。
//
// store 为 nil（没配库）时返回 nil：此时扫码解析拿不到用户昵称，
// 解析器会把目标判为「不存在」。这是可接受的降级——本地无库环境
// 本来也没有真实用户。
func qrUserLookupFrom(store platform.ProfileRepo) qrUserLookup {
	if store == nil {
		return nil
	}
	return func(ctx context.Context, userID int64) (qrUserProfile, bool) {
		p, err := store.ByUserID(ctx, userID)
		if err != nil {
			return qrUserProfile{}, false
		}
		// 昵称为空时用「用户<id>」兜底：与 feed/privacy 的展示规则一致，
		// 不把姓名当昵称用。
		name := p.Nickname
		if name == "" {
			name = "用户" + strconv.FormatInt(userID, 10)
		}
		return qrUserProfile{Nickname: name, AvatarURL: p.AvatarURL}, true
	}
}

// qrUserProfile 是二维码解析需要的用户最小信息。
//
// 只要昵称与头像：确认卡上不该出现姓名、学号等学籍信息。
// 这个类型刻意不叫 Profile，避免和 identity 的完整画像混淆。
type qrUserProfile struct {
	Nickname  string
	AvatarURL string
}

// qrUserLookup 按用户 id 取展示信息。取不到返回 ok=false。
type qrUserLookup func(ctx context.Context, userID int64) (qrUserProfile, bool)

// qrTargetResolver 返回「这个码指向的东西长什么样」。
//
// viewerID 参与是因为展示内容可能因人而异（目前只用于存在性判断，
// 但签名里留着，将来若要「好友看到昵称、陌生人看到脱敏名」不用改接口）。
func qrTargetResolver(chatSvc *chat.Service, lookup qrUserLookup) qr.TargetResolver {
	return func(c *gin.Context, kind qr.Kind, targetID, viewerID int64) (qr.TargetInfo, error) {
		ctx := c.Request.Context()

		switch kind {
		case qr.KindUser:
			// 用户存在性 + 昵称。
			//
			// 只取昵称与头像：扫码确认卡上不该出现姓名/学号，
			// 那是「学校的我」的信息，与陌生人无关。
			p, ok := lookup(ctx, targetID)
			if !ok {
				// 用户不存在（注销 / 从未同步）：码还在但目标没了。
				return qr.TargetInfo{Exists: false}, nil
			}
			return qr.TargetInfo{
				Title:     p.Nickname,
				AvatarURL: p.AvatarURL,
				Exists:    true,
			}, nil

		case qr.KindGroup:
			conv, err := chatSvc.ConversationByID(ctx, targetID)
			if err != nil || conv.Type != chat.TypeGroup {
				return qr.TargetInfo{Exists: false}, nil
			}
			// 群人数：确认卡上要显示「XX 人的群」，帮用户判断要不要进。
			count := 0
			if n, err := chatSvc.MemberCount(ctx, targetID); err == nil {
				count = n
			}
			return qr.TargetInfo{
				Title:       conv.Title,
				MemberCount: count,
				Exists:      true,
			}, nil
		}

		// 未知 kind：码存在但类型不认识（旧版本签的码？）。
		return qr.TargetInfo{Exists: false}, nil
	}
}

// qrRelationResolver 返回「我和这个目标是什么关系」。
//
// 客户端据此决定按钮文案：「加好友」还是「已是好友」、
// 「申请加入」还是「已在群内」。
func qrRelationResolver(friendSvc *friend.Service, chatSvc *chat.Service) qr.RelationResolver {
	return func(c *gin.Context, kind qr.Kind, targetID, viewerID int64) qr.Relations {
		ctx := c.Request.Context()

		switch kind {
		case qr.KindUser:
			isFriend, err := friendSvc.AreFriends(ctx, viewerID, targetID)
			if err != nil {
				return qr.Relations{}
			}
			return qr.Relations{IsFriend: isFriend}

		case qr.KindGroup:
			in, err := chatSvc.IsMember(ctx, targetID, viewerID)
			if err != nil {
				return qr.Relations{}
			}
			return qr.Relations{AlreadyJoined: in}
		}
		return qr.Relations{}
	}
}
