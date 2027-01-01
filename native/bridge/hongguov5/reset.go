package hongguov5

// reset.go — 轮换 v5 匿名设备身份（设备档案 + mssdk 会话）。
//
// 背景：播放器的「重试」原先只重置 SDK 的匿名设备，而 v5 原生腿与本地签名器
// 用的是另一套设备（hongguo-device.json + hongguo-sdk-session.json），此前没有
// 任何轮换入口。2027-01-01 起由 core 的 resetDevice 在清完进程内失败状态后调用。

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// ResetDevice 删除 dataDir 下的 v5 设备档案与 mssdk 会话令牌；下一次 Resolve /
// Warmup / NewLocalSigner 会重新注册设备并重新交换会话。素材目录 playback-sdk/
// 与设备身份无关，保留不动（省掉官方 APK 分段下载与校验）。
//
// 文件名即 device.go:ensureDevice 与 session.go:ensureSession 读取的那两个。
// 会话令牌本来就与设备档案绑定（sessionBinding），档案没了令牌自然失效，
// 一并删除只是省掉一次校验失败后的重新交换。
//
// 幂等：文件或目录不存在视为成功（无原生通道的环境下 dataDir 可能从未建立）。
// 两个文件都会尝试删除；其它删除错误返回其中第一个，由调用方决定是否阻断。
func ResetDevice(dataDir string) error {
	// 空目录不能落到当前工作目录：filepath.Join("", name) 是相对路径。
	if dataDir == "" {
		return nil
	}
	var firstErr error
	for _, name := range []string{"hongguo-sdk-session.json", "hongguo-device.json"} {
		if err := os.Remove(filepath.Join(dataDir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
