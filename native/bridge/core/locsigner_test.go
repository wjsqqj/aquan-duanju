package core

// locsigner_test.go — 校验本地签名钩子的开关与降级语义。
// 真正出签名需要官方 .so 与 Unicorn（cgo），这里只测「该不该签 / 失败怎么报」，
// 签名本身由 hongguov5/locsign_test.go 覆盖。

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/wjsqqj/aquan-core/hongguov5"
)

// resetLocalSigner 隔离测试之间的全局状态。
func resetLocalSigner(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		localSigner.mu.Lock()
		localSigner.enabled = false
		localSigner.dataDir = ""
		localSigner.signer = nil
		localSigner.failed = nil
		localSigner.mu.Unlock()
		_ = os.Unsetenv("HONGGUO_LOCAL_SIGNER")
		_ = os.Unsetenv("HONGGUO_V5_NATIVE")
	})
}

func TestLocalSignerDisabledByEnv(t *testing.T) {
	resetLocalSigner(t)
	t.Setenv("HONGGUO_LOCAL_SIGNER", "0")
	enableLocalSigner(filepath.Join(t.TempDir(), "hongguo-v5"))
	if _, err := localSignerHook("https://a.invalid/?x=1", nil); err == nil {
		t.Fatal("expected disabled error")
	}
}

func TestLocalSignerRequiresDataDir(t *testing.T) {
	resetLocalSigner(t)
	enableLocalSigner("")
	if _, err := localSignerHook("https://a.invalid/?x=1", nil); err == nil {
		t.Fatal("expected error without data dir")
	}
}

// 原生通道被关闭（无 cgo / 素材缺失的等价开关）时必须降级，而不是让调用方卡住。
func TestLocalSignerUnavailableWhenNativeDisabled(t *testing.T) {
	resetLocalSigner(t)
	t.Setenv("HONGGUO_V5_NATIVE", "0")
	dir := filepath.Join(t.TempDir(), "hongguo-v5")
	enableLocalSigner(dir)
	_, err := localSignerHook("https://a.invalid/?device_id=1&iid=2", nil)
	if err == nil {
		t.Fatal("expected native-unavailable error")
	}
	// 失败必须被缓存：后续请求不再反复尝试初始化。
	localSigner.mu.Lock()
	cached := localSigner.failed != nil
	localSigner.mu.Unlock()
	if !cached {
		t.Fatal("init failure was not cached")
	}
}

// 切换设备目录要丢弃旧签名器（设备身份/会话都绑定目录）。
func TestEnableLocalSignerResetsOnDirChange(t *testing.T) {
	resetLocalSigner(t)
	first := filepath.Join(t.TempDir(), "a", "hongguo-v5")
	enableLocalSigner(first)
	localSigner.mu.Lock()
	localSigner.signer = &hongguov5.LocalSigner{}
	localSigner.mu.Unlock()

	enableLocalSigner(filepath.Join(t.TempDir(), "b", "hongguo-v5"))
	localSigner.mu.Lock()
	cleared := localSigner.signer == nil
	localSigner.mu.Unlock()
	if !cleared {
		t.Fatal("signer not reset after data dir change")
	}
}
