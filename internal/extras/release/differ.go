package release

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// PatchDiffer 定义从旧 APK 与新 APK 生成二进制增量补丁的策略接口。
//
// 业务域不绑定具体命令行实现，单测可注入假实现验证「近期 K 个版本直达补丁
// + 体积阈值 >=65% 跳过 + 旧目标补丁清理」完整链路。
type PatchDiffer interface {
	// Algorithm 返回差分算法标识（如 "hdiffpatch" / "bsdiff"）。
	Algorithm() string
	// Diff 读取 oldFilePath 与 newFilePath，生成差分文件写到 outPatchPath。
	Diff(ctx context.Context, oldFilePath, newFilePath, outPatchPath string) error
}

// HDiffPatchDiffer 调用系统安装的 `hdiffz` 可执行文件生成 HDiffPatch 补丁。
type HDiffPatchDiffer struct {
	Binary string
}

// NewHDiffPatchDifferFromEnv 从环境变量 HDIFFZ_BIN 或 PATH 中探测 hdiffz。
// 找不到时返回 nil（发布仍可正常完成，补丁可通过管理端接口直接上传）。
func NewHDiffPatchDifferFromEnv() PatchDiffer {
	bin := strings.TrimSpace(os.Getenv("HDIFFZ_BIN"))
	if bin == "" {
		bin = "hdiffz"
	}
	resolved, err := exec.LookPath(bin)
	if err != nil {
		return nil
	}
	return &HDiffPatchDiffer{Binary: resolved}
}

// Algorithm 实现 PatchDiffer。
func (d *HDiffPatchDiffer) Algorithm() string {
	return PatchAlgorithmHDiffPatch
}

// Diff 实现 PatchDiffer：执行 `hdiffz -f <old> <new> <out>`。
func (d *HDiffPatchDiffer) Diff(ctx context.Context, oldFilePath, newFilePath, outPatchPath string) error {
	if d == nil || strings.TrimSpace(d.Binary) == "" {
		return fmt.Errorf("release: hdiffz 未配置")
	}
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, d.Binary, "-f", oldFilePath, newFilePath, outPatchPath)
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return fmt.Errorf("release: 执行 hdiffz 失败：%w (%s)", err, msg)
		}
		return fmt.Errorf("release: 执行 hdiffz 失败：%w", err)
	}
	return nil
}
