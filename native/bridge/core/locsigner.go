package core

// locsigner.go — 进程内签名钩子：让 SDK 的详情/弹幕等请求用官方 .so 的真签名。
//
// 背景：SDK 的详情（`video_detail/v1`）与弹幕（`commentapi/comment/list`）由
// `internal/protocol/sign` 的旧代际 medusa 签（field 21 硬编码 312），服务端
// 自 2026-12-03 起回 `code 110001`。播放不受影响是因为播放走 hongguov5
// （Unicorn 跑官方 libmetasec_ml.so，field 21 = 369）。
//
// 做法：把「官方 .so 签名」注册成 SDK transport 的进程内钩子（P16 的
// `sdk.SetExternalSigner`）。带 x-medusa 的非取流请求发出前，用本地签名器
// 替换 6 个签名头，请求构造层一行不改。
//
// 为什么不用 HTTP 签名服务：本模块编译成 c-shared 被 Flutter 宿主调用，而
// Unicorn cgo 回调在**新起的 goroutine** 里跑过会触发堆破坏（见
// hongguov5/resolver.go:resolveNativeV5 的注释）。http.Serve 每连接新起
// goroutine 正好踩线；直接函数调用则与既有 v5-native 取流同一条路径。
//
// 降级：无 cgo / 素材缺失 / HONGGUO_V5_NATIVE=0 时初始化失败，钩子自动摘除，
// 行为与改动前一致。HONGGUO_LOCAL_SIGNER=0 可整体关闭。

import (
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/beilunyang/openhongguo/sdk"
	"github.com/wjsqqj/aquan-core/hongguov5"
)

var localSigner struct {
	mu      sync.Mutex
	dataDir string
	signer  *hongguov5.LocalSigner
	failed  error
	enabled bool
}

// enableLocalSigner 把本地签名器挂到 SDK transport 上；dataDir 为空或已关闭时摘除钩子。
func enableLocalSigner(dataDir string) {
	if os.Getenv("HONGGUO_LOCAL_SIGNER") == "0" || strings.TrimSpace(dataDir) == "" {
		disableLocalSigner()
		return
	}
	localSigner.mu.Lock()
	changed := localSigner.dataDir != dataDir
	localSigner.dataDir = dataDir
	localSigner.enabled = true
	if changed {
		// 设备目录变了：旧签名器（设备身份/会话）作废。
		localSigner.signer = nil
		localSigner.failed = nil
	}
	localSigner.mu.Unlock()
	sdk.SetExternalSigner(localSignerHook)
}

// disableLocalSigner 摘除钩子，回到 SDK 内置签名。
func disableLocalSigner() {
	localSigner.mu.Lock()
	localSigner.enabled = false
	localSigner.mu.Unlock()
	sdk.SetExternalSigner(nil)
}

// localSignerHook 是注册给 SDK 的签名函数：首次调用时初始化，之后复用。
//
// 首次初始化含设备注册（本地档案已存在时跳过）、素材校验、Unicorn 引擎装载与
// mssdk 会话交换，耗时数秒；预热（warmup 方法）会提前做掉。
func localSignerHook(rawURL string, body []byte) (map[string]string, error) {
	signer, err := localSignerEnsure()
	if err != nil {
		return nil, err
	}
	return signer.SignURL(rawURL, body)
}

// localSignerEnsure 返回就绪的签名器，必要时现场初始化（只尝试一次，失败即缓存）。
func localSignerEnsure() (*hongguov5.LocalSigner, error) {
	localSigner.mu.Lock()
	if !localSigner.enabled {
		localSigner.mu.Unlock()
		return nil, fmt.Errorf("%w: disabled", hongguov5.ErrNativeUnavailable)
	}
	if localSigner.failed != nil {
		err := localSigner.failed
		localSigner.mu.Unlock()
		return nil, err
	}
	if localSigner.signer != nil {
		signer := localSigner.signer
		localSigner.mu.Unlock()
		return signer, nil
	}
	dataDir := localSigner.dataDir
	localSigner.mu.Unlock()

	created, err := hongguov5.NewLocalSigner(dataDir)
	localSigner.mu.Lock()
	defer localSigner.mu.Unlock()
	if err != nil {
		localSigner.failed = err
		fmt.Fprintf(os.Stderr, "[locsign] init failed: %v\n", err)
		return nil, err
	}
	if localSigner.signer == nil {
		localSigner.signer = created
	}
	return localSigner.signer, nil
}

// warmLocalSigner 预热本地签名器（由 warmup 方法调用，跑在调用方 goroutine 上）。
// 失败只记录：详情/弹幕会退回 SDK 内置签名，不影响其它功能。
func warmLocalSigner(profilePath string) {
	dataDir := v5DataDir(profilePath)
	if dataDir == "" || os.Getenv("HONGGUO_LOCAL_SIGNER") == "0" {
		return
	}
	enableLocalSigner(dataDir)
	_, _ = localSignerEnsure()
}
