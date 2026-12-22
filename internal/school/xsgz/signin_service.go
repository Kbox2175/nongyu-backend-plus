package xsgz

// 周点名服务：用「按用户现换的学工 token」调移动端 sign-in 子应用。
//
// token 的来源由 TokenSource 注入（装配层用 TGTManager + FetchToken 实现），
// 本包不 import schoolauth，避免与学校认证包互相依赖。
//
// token 短时缓存（默认 10 分钟）：每次取数都从 tgt 换 token 要 2 次额外出站
// （auth 换 st + xsgz cas/login），太浪费；遇到上游 401 会丢弃缓存再换一次重试。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"nongyu-backend-plus/internal/platform"
)

// TokenSource 是「按用户取学工 access token」的最小接口。
type TokenSource interface {
	Token(ctx context.Context, userID string) (string, error)
}

// SignTaskServiceOptions 是构造参数。
type SignTaskServiceOptions struct {
	Doer     platform.HTTPDoer
	Tokens   TokenSource
	Logger   *slog.Logger
	BaseURL  string // 测试可注入；空串用 https://xsgz.sicau.edu.cn
	TokenTTL time.Duration
	Now      func() time.Time
}

// SignTaskService 是周点名（考勤签到）子域的服务。
type SignTaskService struct {
	doer     platform.HTTPDoer
	tokens   TokenSource
	logger   *slog.Logger
	baseURL  string
	ttl      time.Duration
	now      func() time.Time
	mu       sync.Mutex
	tokenMem map[string]cachedToken
}

type cachedToken struct {
	token     string
	expiresAt time.Time
}

// NewSignTaskService 构造周点名服务。
func NewSignTaskService(o SignTaskServiceOptions) (*SignTaskService, error) {
	if o.Doer == nil {
		return nil, fmt.Errorf("xsgz: SignTaskService 需要 HTTPDoer")
	}
	if o.Tokens == nil {
		return nil, fmt.Errorf("xsgz: SignTaskService 需要 TokenSource")
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.TokenTTL <= 0 {
		o.TokenTTL = 10 * time.Minute
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &SignTaskService{
		doer:     o.Doer,
		tokens:   o.Tokens,
		logger:   o.Logger,
		baseURL:  o.BaseURL,
		ttl:      o.TokenTTL,
		now:      o.Now,
		tokenMem: make(map[string]cachedToken),
	}, nil
}

// MyTasks 返回「我的签到任务列表」（上游原样对象数组）。
func (s *SignTaskService) MyTasks(ctx context.Context, userID string) ([]json.RawMessage, error) {
	return withToken(s, ctx, userID, func(token string) ([]json.RawMessage, error) {
		return SignTaskList(ctx, s.doer, s.baseURL, token)
	})
}

// SignTaskDetailResult 是任务详情 + 签到地点（两个上游接口合并）。
type SignTaskDetailResult struct {
	Task      json.RawMessage
	Locations []json.RawMessage
}

// Detail 返回某个任务的「我的签到」详情与该任务的签到地点。
func (s *SignTaskService) Detail(ctx context.Context, userID, taskUUID string) (SignTaskDetailResult, error) {
	if !validSignUUID(taskUUID) {
		return SignTaskDetailResult{}, ErrInvalidUUID
	}
	return withToken(s, ctx, userID, func(token string) (SignTaskDetailResult, error) {
		task, err := SignTaskDetail(ctx, s.doer, s.baseURL, token, taskUUID)
		if err != nil {
			return SignTaskDetailResult{}, err
		}
		locs, err := SignTaskLocations(ctx, s.doer, s.baseURL, token, taskUUID)
		if err != nil {
			return SignTaskDetailResult{}, err
		}
		return SignTaskDetailResult{Task: task, Locations: locs}, nil
	})
}

// SignIn 转发客户端现场签到/签退。
func (s *SignTaskService) SignIn(ctx context.Context, userID string, body []byte) (json.RawMessage, error) {
	return withToken(s, ctx, userID, func(token string) (json.RawMessage, error) {
		return SignInSubmit(ctx, s.doer, s.baseURL, token, body)
	})
}

// UploadAttachment 转发客户端现场拍的照片，返回上游 data（groupId 即 attachmentUuid）。
func (s *SignTaskService) UploadAttachment(ctx context.Context, userID, groupID, fileName string, content []byte) (json.RawMessage, error) {
	return withToken(s, ctx, userID, func(token string) (json.RawMessage, error) {
		return UploadSignAttachment(ctx, s.doer, s.baseURL, token, groupID, fileName, content)
	})
}

// ErrInvalidUUID 是任务 uuid 不合法（调用方入参错误，400）。
var ErrInvalidUUID = errors.New("xsgz: 任务 uuid 不合法")

// tokenFor 取 token：命中未过期缓存直接用，否则向 TokenSource 要一枚并缓存。
func (s *SignTaskService) tokenFor(ctx context.Context, userID string, force bool) (string, error) {
	if !force {
		s.mu.Lock()
		if e, ok := s.tokenMem[userID]; ok && s.now().Before(e.expiresAt) {
			s.mu.Unlock()
			return e.token, nil
		}
		s.mu.Unlock()
	}
	tok, err := s.tokens.Token(ctx, userID)
	if err != nil {
		return "", err
	}
	if tok == "" {
		return "", fmt.Errorf("%w：换到的 token 为空", ErrSchoolAuth)
	}
	s.mu.Lock()
	s.tokenMem[userID] = cachedToken{token: tok, expiresAt: s.now().Add(s.ttl)}
	s.mu.Unlock()
	return tok, nil
}

func (s *SignTaskService) dropToken(userID string) {
	s.mu.Lock()
	delete(s.tokenMem, userID)
	s.mu.Unlock()
}

// withToken 统一处理「取 token → 调上游 → 401 换 token 重试一次」。
func withToken[T any](s *SignTaskService, ctx context.Context, userID string, fn func(token string) (T, error)) (T, error) {
	var zero T
	tok, err := s.tokenFor(ctx, userID, false)
	if err != nil {
		return zero, err
	}
	out, err := fn(tok)
	if err == nil || !errors.Is(err, ErrUpstreamAuth) {
		return out, err
	}
	// token 被上游拒绝：丢弃缓存，强制换一枚新的再试一次。
	s.logger.Warn("学工 sign-in token 被拒，换新 token 重试", "component", "xsgz.signin")
	s.dropToken(userID)
	tok2, err2 := s.tokenFor(ctx, userID, true)
	if err2 != nil {
		return zero, err2
	}
	out2, err2 := fn(tok2)
	if err2 != nil && errors.Is(err2, ErrUpstreamAuth) {
		// 重试仍 401：说明学校登录态本身需要重登。
		return zero, fmt.Errorf("%w：%v", ErrSchoolAuth, err2)
	}
	return out2, err2
}
