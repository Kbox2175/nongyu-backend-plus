package release

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"nongyu-backend-plus/internal/apperr"
	"nongyu-backend-plus/internal/platform"
)

// Options 是构造 Service 的依赖。
type Options struct {
	// Repo 必填（元数据持久化）。
	Repo Repo
	// ObjectStore 包体存对象存储；nil 时上传与下载都返回明确错误（不是零字节）。
	ObjectStore platform.ObjectStore
	// Clock 缺省用真实时钟。
	Clock platform.Clock
	// Logger 可选；nil 时丢弃日志。
	Logger *slog.Logger
	// Differ 可选；配置后在 Upload 新版时自动为最近 K 个版本生成增量补丁。
	Differ PatchDiffer
	// RecentPatchCount 可选；每次发布新版时生成直达补丁的最近旧版本数 K，默认 10。
	RecentPatchCount int
}

// Service 是应用发布业务逻辑。不感知 HTTP、不直接碰 SQL / S3 SDK。
type Service struct {
	repo             Repo
	store            platform.ObjectStore
	clock            platform.Clock
	logger           *slog.Logger
	differ           PatchDiffer
	recentPatchCount int
	published        PublishedHook // 发布成功后的旁路钩子（由装配层注入，可为 nil）
}

// New 构造 Service。
func New(opts Options) *Service {
	if opts.Repo == nil {
		panic("release: Options.Repo 必填")
	}
	if opts.Clock == nil {
		opts.Clock = platform.NewRealClock()
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	k := opts.RecentPatchCount
	if k <= 0 {
		k = DefaultRecentPatchCount
	}
	return &Service{
		repo: opts.Repo, store: opts.ObjectStore, clock: opts.Clock,
		logger: opts.Logger, differ: opts.Differ, recentPatchCount: k,
	}
}

// Upload 登记一个安装包，返回登记后的记录。
//
// 顺序是刻意的（失败不动已发布的记录）：
//  1. 格式校验（applicationId / versionCode / versionName / minSupported）；
//  2. 查重——已存在直接 409，**不写对象存储**；
//  3. 写对象存储（唯一 key），算整包 sha256；
//  4. 写元数据（唯一约束兜并发竞态）；登记失败则尽力回滚刚写的对象。
//
// 注意本方法**不解析、不校验安装包内容**：这不是遗漏，是维护者在 Spec #80
// 里明确接受的边界（服务端不是安装包的可信判定方）。
func (s *Service) Upload(ctx context.Context, in UploadInput) (*Release, error) {
	if s.store == nil {
		return nil, apperr.Errorf(apperr.CodeValidationFailed, "对象存储未配置，暂不可上传安装包")
	}

	appID := in.AppID
	if err := ValidateApplicationID(appID); err != nil {
		return nil, err
	}
	if err := ValidateVersionCode(in.VersionCode); err != nil {
		return nil, err
	}
	if err := ValidateVersionName(in.VersionName); err != nil {
		return nil, err
	}
	if err := ValidateMinSupported(in.MinSupportedVersionCode, in.VersionCode); err != nil {
		return nil, err
	}
	if len(in.PackBytes) == 0 {
		return nil, apperr.Errorf(apperr.CodeValidationFailed, "安装包为空")
	}
	if int64(len(in.PackBytes)) > MaxPackBytes {
		return nil, apperr.Errorf(apperr.CodePayloadTooLarge, "安装包超过 %d 字节", MaxPackBytes)
	}

	// 先查重：重复上传必须在这里就失败，**绝不能先 Put 再回滚**。
	// 皮肤包域曾用「Put → Create 失败 → Delete」的顺序配确定性 key，
	// 结果把线上已生效那版的包体一起删掉了（真实集成测试抓到的 bug）。
	if _, err := s.repo.GetByRef(ctx, appID, in.VersionCode); err == nil {
		return nil, apperr.Errorf(apperr.CodeConflict,
			"应用 %s 的版本 %d 已存在且不可覆盖", appID, in.VersionCode)
	} else if !errors.Is(err, ErrReleaseNotFound) {
		return nil, fmt.Errorf("release: 检查版本是否已存在失败：%w", err)
	}

	sum := sha256.Sum256(in.PackBytes)
	sha := hex.EncodeToString(sum[:])
	size := int64(len(in.PackBytes))

	id, err := NewObjectID()
	if err != nil {
		return nil, err
	}
	key := ObjectKey(appID, in.VersionCode, id)

	if _, err := s.store.Put(ctx, key, bytes.NewReader(in.PackBytes), size, ApkContentType); err != nil {
		s.logger.Error("安装包写入对象存储失败", "key", key, "err", err)
		return nil, fmt.Errorf("release: 写入对象存储失败：%w", err)
	}

	rec := &Release{
		AppID:                   appID,
		VersionCode:             in.VersionCode,
		VersionName:             in.VersionName,
		MinSdk:                  in.MinSdk,
		MinSupportedVersionCode: in.MinSupportedVersionCode,
		Changelog:               in.Changelog,
		ObjectKey:               key,
		SHA256:                  sha,
		Size:                    size,
		CreatedBy:               in.CreatedBy,
		CreatedAt:               s.clock.Now(),
	}
	if err := s.repo.Create(ctx, rec); err != nil {
		// 登记失败：尽力回滚刚写的**唯一**对象（不会碰到任何已发布版本）。
		if derr := s.store.Delete(ctx, key); derr != nil {
			s.logger.Warn("安装包登记失败后的对象回滚也失败", "key", key, "deleteErr", derr, "createErr", err)
		}
		if errors.Is(err, ErrReleaseExists) {
			return nil, apperr.Errorf(apperr.CodeConflict,
				"应用 %s 的版本 %d 已存在且不可覆盖", appID, in.VersionCode)
		}
		return nil, fmt.Errorf("release: 登记发布元数据失败：%w", err)
	}

	s.logger.Info("安装包已发布", "appId", appID, "versionCode", in.VersionCode,
		"versionName", in.VersionName, "size", size, "sha256", sha)
	// 旁路通知：让装配层把这次发布同步进「关于农屿」的版本历史。
	// 钩子失败不应让发布失败——版本历史是展示数据，发布事实已落库。
	s.firePublished(ctx, PublishedEvent{
		AppID:       appID,
		VersionCode: in.VersionCode,
		VersionName: in.VersionName,
		Changelog:   in.Changelog,
		PublishedAt: rec.CreatedAt,
	})
	// 新版已成最新：清理目标版本更早的旧补丁，并尝试为最近 K 个旧版本生成直达补丁。
	// 补丁属于加速旁路，任一步失败只记日志，不影响全量版本发布结果。
	s.cleanupPatchesBeforeTarget(ctx, appID, in.VersionCode)
	if s.differ != nil {
		s.generateRecentPatches(ctx, rec, in.PackBytes)
	}
	return rec, nil
}

// Latest 返回该应用的最新版本；尚无任何版本时返回 ErrNoRelease。
func (s *Service) Latest(ctx context.Context, appID string) (*Release, error) {
	if err := ValidateApplicationID(appID); err != nil {
		return nil, err
	}
	rec, err := s.repo.Latest(ctx, appID)
	if err != nil {
		if errors.Is(err, ErrNoRelease) {
			return nil, err
		}
		return nil, fmt.Errorf("release: 取最新版本失败：%w", err)
	}
	return rec, nil
}

// LatestWithPatch 返回最新版本及可选的直达增量补丁。
//
// currentVersionCode <= 0、>= 最新版本、未命中补丁或补丁体积超过阈值时，
// patch 返回 nil，客户端自动走全量包兜底。
func (s *Service) LatestWithPatch(ctx context.Context, appID string, currentVersionCode int64) (*Release, *ReleasePatch, error) {
	rec, err := s.Latest(ctx, appID)
	if err != nil {
		return nil, nil, err
	}
	if currentVersionCode <= 0 || currentVersionCode >= rec.VersionCode {
		return rec, nil, nil
	}
	p, err := s.repo.GetPatch(ctx, appID, currentVersionCode, rec.VersionCode)
	if err != nil {
		if !errors.Is(err, ErrPatchNotFound) {
			s.logger.Warn("查询增量补丁失败，降级全量包",
				"appId", appID, "from", currentVersionCode, "to", rec.VersionCode, "err", err)
		}
		return rec, nil, nil
	}
	if !IsPatchWorthwhile(p.PatchSize, rec.Size) {
		return rec, nil, nil
	}
	return rec, p, nil
}

// Get 按版本码取一个已发布的版本；不存在返回 ErrReleaseNotFound。
func (s *Service) Get(ctx context.Context, appID string, versionCode int64) (*Release, error) {
	if err := ValidateApplicationID(appID); err != nil {
		return nil, err
	}
	if err := ValidateVersionCode(versionCode); err != nil {
		return nil, err
	}
	rec, err := s.repo.GetByRef(ctx, appID, versionCode)
	if err != nil {
		if errors.Is(err, ErrReleaseNotFound) {
			return nil, err
		}
		return nil, fmt.Errorf("release: 取版本失败：%w", err)
	}
	return rec, nil
}

// OpenPack 打开一个安装包的只读流（后端流式代理对象存储）。
//
// 调用方**必须** Close 返回的流。整包不读进内存：安装包可达数百 MB，
// 一次性读入会把并发下载变成内存放大攻击面。
func (s *Service) OpenPack(ctx context.Context, rec *Release) (io.ReadCloser, error) {
	if s.store == nil {
		return nil, apperr.Errorf(apperr.CodeValidationFailed, "对象存储未配置，暂不可下载安装包")
	}
	rc, err := s.store.Get(ctx, rec.ObjectKey)
	if err != nil {
		if errors.Is(err, platform.ErrObjectNotFound) {
			// 元数据在库、对象却没了：这是数据不一致，不能报成「版本不存在」
			// （那会让运维以为版本码写错了）。用 not_found 码但消息点明真相。
			return nil, apperr.Errorf(apperr.CodeNotFound,
				"应用 %s 版本 %d 的安装包对象缺失（元数据存在，存储中不存在）", rec.AppID, rec.VersionCode)
		}
		return nil, fmt.Errorf("release: 读取安装包失败：%w", err)
	}
	return rc, nil
}

// Delete 删除一个已发布版本（元数据 + 对象）。
//
// 顺序是刻意的：**先删元数据，再删对象**。
// 反过来的话会有一个窗口「元数据说版本还在，但下载已经 404」，
// 那个窗口里客户端拿到的 latest 指向一个取不到的包。先删元数据则相反：
// 短暂窗口里对象还在但没人引用它，是安全的。
//
// 删掉最新版后，「最新」会自动回落到次新版——因为本域用 versionCode 最大者
// 判定最新，不做激活指针。这是删除语义的一部分，不是副作用。
func (s *Service) Delete(ctx context.Context, appID string, versionCode int64) error {
	rec, err := s.repo.GetByRef(ctx, appID, versionCode)
	if err != nil {
		if errors.Is(err, ErrReleaseNotFound) {
			return apperr.Errorf(apperr.CodeNotFound, "版本不存在")
		}
		return err
	}
	if err := s.repo.Delete(ctx, appID, versionCode); err != nil {
		return err
	}
	// 同步清理以该版本为起点或终点的增量补丁，避免留下悬空补丁。
	if deletedPatches, perr := s.repo.DeletePatchesForVersion(ctx, appID, versionCode); perr != nil {
		s.logger.Warn("删除版本关联补丁元数据失败", "appId", appID, "versionCode", versionCode, "err", perr)
	} else {
		s.deletePatchObjects(ctx, deletedPatches)
	}
	// 对象删除失败不回滚元数据：元数据已删，这个对象已经是孤儿，
	// 下次清理任务会处理它；回滚反而会重新暴露一个不该存在的版本。
	if s.store != nil {
		if derr := s.store.Delete(ctx, rec.ObjectKey); derr != nil {
			s.logger.Warn("删除安装包对象失败（元数据已删）", "key", rec.ObjectKey, "err", derr)
		}
	}
	return nil
}

// GetPatch 按 (appID, fromVersionCode, toVersionCode) 查询增量补丁。
func (s *Service) GetPatch(ctx context.Context, appID string, fromVersionCode, toVersionCode int64) (*ReleasePatch, error) {
	if err := ValidateApplicationID(appID); err != nil {
		return nil, err
	}
	if err := validatePatchPair(fromVersionCode, toVersionCode); err != nil {
		return nil, err
	}
	p, err := s.repo.GetPatch(ctx, appID, fromVersionCode, toVersionCode)
	if err != nil {
		if errors.Is(err, ErrPatchNotFound) {
			return nil, err
		}
		return nil, fmt.Errorf("release: 查询增量补丁失败：%w", err)
	}
	return p, nil
}

// OpenPatch 打开增量补丁只读流。调用方必须 Close。
func (s *Service) OpenPatch(ctx context.Context, p *ReleasePatch) (io.ReadCloser, error) {
	if s.store == nil {
		return nil, apperr.Errorf(apperr.CodeValidationFailed, "对象存储未配置，暂不可下载补丁包")
	}
	rc, err := s.store.Get(ctx, p.ObjectKey)
	if err != nil {
		if errors.Is(err, platform.ErrObjectNotFound) {
			return nil, apperr.Errorf(apperr.CodeNotFound,
				"应用 %s 补丁 %d->%d 对象缺失（元数据存在，存储中不存在）",
				p.AppID, p.FromVersionCode, p.ToVersionCode)
		}
		return nil, fmt.Errorf("release: 读取增量补丁失败：%w", err)
	}
	return rc, nil
}

// UploadPatch 登记一条预生成的增量补丁（如由 CI / 发版脚本通过 hdiffz 生成后上传）。
func (s *Service) UploadPatch(ctx context.Context, in UploadPatchInput) (*ReleasePatch, error) {
	if s.store == nil {
		return nil, apperr.Errorf(apperr.CodeValidationFailed, "对象存储未配置，暂不可上传补丁包")
	}
	if err := ValidateApplicationID(in.AppID); err != nil {
		return nil, err
	}
	if err := validatePatchPair(in.FromVersionCode, in.ToVersionCode); err != nil {
		return nil, err
	}
	algo, err := NormalizePatchAlgorithm(in.Algorithm)
	if err != nil {
		return nil, err
	}
	if len(in.PatchBytes) == 0 {
		return nil, apperr.Errorf(apperr.CodeValidationFailed, "补丁文件为空")
	}
	if int64(len(in.PatchBytes)) > MaxPackBytes {
		return nil, apperr.Errorf(apperr.CodePayloadTooLarge, "补丁文件超过 %d 字节", MaxPackBytes)
	}

	if _, err := s.repo.GetByRef(ctx, in.AppID, in.FromVersionCode); err != nil {
		if errors.Is(err, ErrReleaseNotFound) {
			return nil, apperr.Errorf(apperr.CodeNotFound, "基准版本 %d 不存在", in.FromVersionCode)
		}
		return nil, err
	}
	target, err := s.repo.GetByRef(ctx, in.AppID, in.ToVersionCode)
	if err != nil {
		if errors.Is(err, ErrReleaseNotFound) {
			return nil, apperr.Errorf(apperr.CodeNotFound, "目标版本 %d 不存在", in.ToVersionCode)
		}
		return nil, err
	}
	if !IsPatchWorthwhile(int64(len(in.PatchBytes)), target.Size) {
		return nil, apperr.Errorf(apperr.CodeValidationFailed,
			"补丁体积 (%d) 已达到或超过全量包 (%d) 的 %d%%，请直接走全量包更新",
			len(in.PatchBytes), target.Size, PatchMaxSizePercent)
	}
	if _, err := s.repo.GetPatch(ctx, in.AppID, in.FromVersionCode, in.ToVersionCode); err == nil {
		return nil, apperr.Errorf(apperr.CodeConflict,
			"应用 %s 补丁 %d->%d 已存在且不可覆盖", in.AppID, in.FromVersionCode, in.ToVersionCode)
	} else if !errors.Is(err, ErrPatchNotFound) {
		return nil, err
	}

	return s.storeAndCreatePatch(ctx, in.AppID, in.FromVersionCode, in.ToVersionCode, algo, target.SHA256, in.PatchBytes)
}

// DeletePatch 删除指定版本对的增量补丁。
func (s *Service) DeletePatch(ctx context.Context, appID string, fromVersionCode, toVersionCode int64) error {
	if err := ValidateApplicationID(appID); err != nil {
		return err
	}
	if err := validatePatchPair(fromVersionCode, toVersionCode); err != nil {
		return err
	}
	deleted, err := s.repo.DeletePatch(ctx, appID, fromVersionCode, toVersionCode)
	if err != nil {
		if errors.Is(err, ErrPatchNotFound) {
			return apperr.Errorf(apperr.CodeNotFound, "补丁不存在")
		}
		return err
	}
	s.deletePatchObjects(ctx, []*ReleasePatch{deleted})
	return nil
}

func validatePatchPair(fromVersionCode, toVersionCode int64) error {
	if err := ValidateVersionCode(fromVersionCode); err != nil {
		return err
	}
	if err := ValidateVersionCode(toVersionCode); err != nil {
		return err
	}
	if fromVersionCode >= toVersionCode {
		return apperr.Errorf(apperr.CodeValidationFailed,
			"fromVersionCode (%d) 必须严格小于 toVersionCode (%d)", fromVersionCode, toVersionCode)
	}
	return nil
}

func (s *Service) storeAndCreatePatch(
	ctx context.Context,
	appID string, fromVersionCode, toVersionCode int64,
	algo, targetAPKSHA256 string, patchBytes []byte,
) (*ReleasePatch, error) {
	sum := sha256.Sum256(patchBytes)
	patchSHA := hex.EncodeToString(sum[:])
	patchSize := int64(len(patchBytes))

	id, err := NewObjectID()
	if err != nil {
		return nil, err
	}
	key := PatchObjectKey(appID, toVersionCode, fromVersionCode, id)
	if _, err := s.store.Put(ctx, key, bytes.NewReader(patchBytes), patchSize, PatchContentType); err != nil {
		return nil, fmt.Errorf("release: 写入补丁对象存储失败：%w", err)
	}
	p := &ReleasePatch{
		AppID:           appID,
		FromVersionCode: fromVersionCode,
		ToVersionCode:   toVersionCode,
		Algorithm:       algo,
		ObjectKey:       key,
		PatchSHA256:     patchSHA,
		PatchSize:       patchSize,
		TargetAPKSHA256: targetAPKSHA256,
		CreatedAt:       s.clock.Now(),
	}
	if err := s.repo.CreatePatch(ctx, p); err != nil {
		if derr := s.store.Delete(ctx, key); derr != nil {
			s.logger.Warn("补丁登记失败后对象回滚失败", "key", key, "err", derr)
		}
		if errors.Is(err, ErrPatchExists) {
			return nil, apperr.Errorf(apperr.CodeConflict,
				"应用 %s 补丁 %d->%d 已存在且不可覆盖", appID, fromVersionCode, toVersionCode)
		}
		return nil, fmt.Errorf("release: 登记补丁元数据失败：%w", err)
	}
	return p, nil
}

func (s *Service) generateRecentPatches(ctx context.Context, target *Release, newPackBytes []byte) {
	olds, err := s.repo.ListRecentBefore(ctx, target.AppID, target.VersionCode, s.recentPatchCount)
	if err != nil {
		s.logger.Warn("查询近期旧版本用于生成补丁失败", "appId", target.AppID, "err", err)
		return
	}
	if len(olds) == 0 {
		return
	}
	tmpDir, err := os.MkdirTemp("", "nongyu-release-diff-*")
	if err != nil {
		s.logger.Warn("创建差分临时目录失败", "err", err)
		return
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	newPath := filepath.Join(tmpDir, "new.apk")
	if err := os.WriteFile(newPath, newPackBytes, 0o600); err != nil {
		s.logger.Warn("写入新版临时 APK 失败", "err", err)
		return
	}

	for _, old := range olds {
		oldPath := filepath.Join(tmpDir, fmt.Sprintf("old-%d.apk", old.VersionCode))
		patchPath := filepath.Join(tmpDir, fmt.Sprintf("patch-%d-%d.patch", old.VersionCode, target.VersionCode))
		if err := s.downloadObjectToFile(ctx, old.ObjectKey, oldPath); err != nil {
			s.logger.Warn("下载旧版 APK 生成补丁失败", "from", old.VersionCode, "to", target.VersionCode, "err", err)
			continue
		}
		if err := s.differ.Diff(ctx, oldPath, newPath, patchPath); err != nil {
			s.logger.Warn("生成增量补丁失败", "from", old.VersionCode, "to", target.VersionCode, "err", err)
			_ = os.Remove(oldPath)
			continue
		}
		_ = os.Remove(oldPath)

		patchBytes, err := os.ReadFile(patchPath)
		_ = os.Remove(patchPath)
		if err != nil {
			s.logger.Warn("读取生成的补丁文件失败", "from", old.VersionCode, "to", target.VersionCode, "err", err)
			continue
		}
		if !IsPatchWorthwhile(int64(len(patchBytes)), target.Size) {
			s.logger.Info("补丁体积超过阈值，跳过入库（走全量兜底）",
				"appId", target.AppID, "from", old.VersionCode, "to", target.VersionCode,
				"patchSize", len(patchBytes), "fullSize", target.Size)
			continue
		}
		p, err := s.storeAndCreatePatch(ctx, target.AppID, old.VersionCode, target.VersionCode,
			s.differ.Algorithm(), target.SHA256, patchBytes)
		if err != nil {
			s.logger.Warn("保存增量补丁失败", "from", old.VersionCode, "to", target.VersionCode, "err", err)
			continue
		}
		s.logger.Info("已生成增量补丁", "appId", target.AppID, "from", p.FromVersionCode,
			"to", p.ToVersionCode, "patchSize", p.PatchSize, "fullSize", target.Size)
	}
}

func (s *Service) downloadObjectToFile(ctx context.Context, key, dstPath string) error {
	rc, err := s.store.Get(ctx, key)
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()

	f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, rc); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func (s *Service) cleanupPatchesBeforeTarget(ctx context.Context, appID string, toVersionCode int64) {
	deleted, err := s.repo.DeletePatchesBeforeTarget(ctx, appID, toVersionCode)
	if err != nil {
		s.logger.Warn("清理旧目标版本补丁元数据失败", "appId", appID, "to", toVersionCode, "err", err)
		return
	}
	s.deletePatchObjects(ctx, deleted)
}

func (s *Service) deletePatchObjects(ctx context.Context, patches []*ReleasePatch) {
	if s.store == nil {
		return
	}
	for _, p := range patches {
		if derr := s.store.Delete(ctx, p.ObjectKey); derr != nil {
			s.logger.Warn("删除补丁对象失败", "key", p.ObjectKey, "err", derr)
		}
	}
}
