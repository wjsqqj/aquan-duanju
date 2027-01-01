package core

// locsigner_test.go — 校验本地签名钩子的开关与降级语义。
// 真正出签名需要官方 .so 与 Unicorn（cgo），这里只测「该不该签 / 失败怎么报」，
// 签名本身由 hongguov5/locsign_test.go 覆盖。

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/wjsqqj/aquan-core/hongguov5"
)

// isolateLocalSigner 隔离测试之间的全局状态（包级共享的 localSigner）。
// 名字不叫 resetLocalSigner：那是生产的复位函数（locsigner.go），同包不能重名。
func isolateLocalSigner(t *testing.T) {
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
	isolateLocalSigner(t)
	t.Setenv("HONGGUO_LOCAL_SIGNER", "0")
	enableLocalSigner(filepath.Join(t.TempDir(), "hongguo-v5"))
	if _, err := localSignerHook("https://a.invalid/?x=1", nil); err == nil {
		t.Fatal("expected disabled error")
	}
}

func TestLocalSignerRequiresDataDir(t *testing.T) {
	isolateLocalSigner(t)
	enableLocalSigner("")
	if _, err := localSignerHook("https://a.invalid/?x=1", nil); err == nil {
		t.Fatal("expected error without data dir")
	}
}

// 原生通道被关闭（无 cgo / 素材缺失的等价开关）时必须降级，而不是让调用方卡住。
func TestLocalSignerUnavailableWhenNativeDisabled(t *testing.T) {
	isolateLocalSigner(t)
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
	isolateLocalSigner(t)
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

// 自愈重试（resetDevice）：缓存的签名器持有旧设备的参数与会话令牌，缓存的初始化
// 失败则是「重启才恢复」的另一种形态——两者都必须被 resetLocalSigner 丢弃；
// enabled / dataDir 不动，钩子保持挂载，下一次使用时重新初始化。
func TestResetLocalSignerClearsSignerAndFailure(t *testing.T) {
	isolateLocalSigner(t)
	dir := filepath.Join(t.TempDir(), "hongguo-v5")
	enableLocalSigner(dir)
	cachedErr := errors.New("cached init failure")
	localSigner.mu.Lock()
	localSigner.signer = &hongguov5.LocalSigner{}
	localSigner.failed = cachedErr
	localSigner.mu.Unlock()

	// 复位前：失败的初始化被永久缓存，不再重试。
	if _, err := localSignerHook("https://a.invalid/?x=1", nil); !errors.Is(err, cachedErr) {
		t.Fatalf("复位前应直接返回缓存的失败，实际: %v", err)
	}

	resetLocalSigner()
	localSigner.mu.Lock()
	signer, failed, enabled, dataDir := localSigner.signer, localSigner.failed, localSigner.enabled, localSigner.dataDir
	localSigner.mu.Unlock()
	if signer != nil || failed != nil {
		t.Fatalf("缓存的签名器与失败应被清: signer=%v failed=%v", signer, failed)
	}
	if !enabled || dataDir != dir {
		t.Fatalf("enabled / dataDir 不应被改: enabled=%v dataDir=%q", enabled, dataDir)
	}

	// 复位后：下一次使用真的重新初始化（这里原生通道关闭，重新得到的是新失败，
	// 而不是沿用旧缓存）。
	t.Setenv("HONGGUO_V5_NATIVE", "0")
	_, err := localSignerHook("https://a.invalid/?x=1", nil)
	if err == nil || errors.Is(err, cachedErr) || !errors.Is(err, hongguov5.ErrNativeUnavailable) {
		t.Fatalf("复位后应重新初始化并带回新的失败原因，实际: %v", err)
	}
}

// 复位发生在初始化途中（NewLocalSigner 要跑数秒且不持锁）：完成后的签名器属于
// 复位前的旧设备，不得写回缓存——否则 resetDevice 刚丢掉的旧身份会被装回来。
// 成功与失败两种产物都要丢：缓存的失败同样会让「重启才恢复」复现。
func TestResetLocalSignerDuringInitDiscardsStaleResult(t *testing.T) {
	for name, build := range map[string]func() (*hongguov5.LocalSigner, error){
		"signer":  func() (*hongguov5.LocalSigner, error) { return &hongguov5.LocalSigner{}, nil },
		"failure": func() (*hongguov5.LocalSigner, error) { return nil, errors.New("stale init failure") },
	} {
		t.Run(name, func(t *testing.T) {
			isolateLocalSigner(t)
			enableLocalSigner(filepath.Join(t.TempDir(), "hongguo-v5"))

			entered, release := make(chan struct{}), make(chan struct{})
			prev := newLocalSigner
			newLocalSigner = func(string) (*hongguov5.LocalSigner, error) {
				close(entered)
				<-release
				return build()
			}
			t.Cleanup(func() { newLocalSigner = prev })

			done := make(chan error, 1)
			go func() {
				_, err := localSignerHook("https://a.invalid/?x=1", nil)
				done <- err
			}()
			<-entered
			resetLocalSigner()
			close(release)
			<-done

			localSigner.mu.Lock()
			signer, failed := localSigner.signer, localSigner.failed
			localSigner.mu.Unlock()
			if signer != nil || failed != nil {
				t.Fatalf("复位前开始的初始化不应把旧设备的产物写回缓存: signer=%v failed=%v", signer, failed)
			}
		})
	}
}
