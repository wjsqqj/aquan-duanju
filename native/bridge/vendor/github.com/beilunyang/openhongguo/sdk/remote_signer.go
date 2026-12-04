package sdk

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// 本文件是本地补丁 P13（见 .trellis/spec/backend/vendor-patches.md），
// 移植自 beilunyang/openhongguo @ cac5dbc 的 sdk/remote_signer.go。
// go mod vendor 会覆盖本文件，升级后需从上游重新拷贝。

// signatureHeaders 是签名服务负责生成的请求头，全部小写，和 SDK 一致。
var signatureHeaders = []string{"x-gorgon", "x-medusa", "x-helios", "x-khronos", "x-argus", "x-ladon"}

// remoteSigner 包住 Transport：带签名头的请求发出前，交给 openhongguo-signer
// 重新签名（见 Options.SignerURL）。签名服务的请求也经过下层 Transport。
type remoteSigner struct {
	next Transport
}

func newRemoteSigner(next Transport) *remoteSigner {
	return &remoteSigner{next: next}
}

// 进程级 signer 配置：ConfigureRemoteSigner 可热更新，两层包装都读这里，
// 因此运行时切换无需重建 SDK 客户端。空 endpoint 表示关闭热备。
var (
	remoteSignerMu           sync.RWMutex
	remoteSignerURL          string
	remoteSignerToken        string
	remoteSignerSkipPlayback bool
)

// ConfigureRemoteSigner 更新 signer 服务地址/token；endpoint 为空即关闭。
// 默认覆盖取流端点（外部签名服务作为播放热备，见 P13）。
func ConfigureRemoteSigner(endpoint, token string) {
	ConfigureRemoteSignerScoped(endpoint, token, false)
}

// ConfigureRemoteSignerScoped 是本项目扩展（P16）：skipPlayback 为真时，
// 取流端点（video_model / multi_video_model / video_tab）不重签。
//
// 为什么需要：进程内本地签名服务（core/locsigner.go）走通用签名，而取流请求
// 已经由 SDK 自己的 V5 播放签名器签好（纯 Go，device_level/画像/票据都对齐）。
// 用通用签名器重签会拿到 200 + 空 body（2026-12-04 实测：v5-single 因此恒失败，
// 回落 v5-pure）。外部签名服务仍保持覆盖取流的既有语义（skipPlayback=false）。
func ConfigureRemoteSignerScoped(endpoint, token string, skipPlayback bool) {
	remoteSignerMu.Lock()
	defer remoteSignerMu.Unlock()
	remoteSignerURL = strings.TrimRight(endpoint, "/")
	remoteSignerToken = token
	remoteSignerSkipPlayback = skipPlayback
}

func currentRemoteSigner() (string, string) {
	remoteSignerMu.RLock()
	defer remoteSignerMu.RUnlock()
	return remoteSignerURL, remoteSignerToken
}

// ---- 进程内签名钩子（本项目扩展 P16） ----

var (
	externalSignerMu sync.RWMutex
	externalSigner   func(rawURL string, body []byte) (map[string]string, error)
)

// SetExternalSigner 注册进程内签名函数：为带 x-medusa 的非取流请求生成 6 个签名头。
//
// 为什么不用 HTTP 签名服务：本模块编译成 c-shared（aquan_core.dll）被 Flutter 宿主
// 调用，而 hongguov5 的 Unicorn cgo 回调在**新起的 goroutine** 里跑过会触发堆破坏
// （hongguov5/resolver.go:resolveNativeV5 的注释，Python/ctypes 验收实证）。
// http.Serve 每个连接都新起 goroutine，正好踩这条线；改为直接函数调用后，签名发生在
// SDK 请求自己的 goroutine 上，与既有的 v5-native 取流路径行为一致。
//
// fn 为 nil 或 endpoint 为空时退回 HTTP 签名服务（P13 的外部服务语义不变）。
func SetExternalSigner(fn func(rawURL string, body []byte) (map[string]string, error)) {
	externalSignerMu.Lock()
	defer externalSignerMu.Unlock()
	externalSigner = fn
}

func currentExternalSigner() func(rawURL string, body []byte) (map[string]string, error) {
	externalSignerMu.RLock()
	defer externalSignerMu.RUnlock()
	return externalSigner
}

// signerHeaderNames 是签名方负责的 6 个头（小写）。
var signerHeaderNames = []string{"x-gorgon", "x-medusa", "x-helios", "x-khronos", "x-argus", "x-ladon"}

// replaceSignatureHeaders 用签名结果覆盖请求里的签名头，其余头保持原样。
func replaceSignatureHeaders(headers map[string]string, signed map[string]string) error {
	if signed["x-medusa"] == "" {
		return errors.New("signer returned no x-medusa")
	}
	for name := range headers {
		for _, target := range signerHeaderNames {
			if strings.EqualFold(name, target) {
				delete(headers, name)
			}
		}
	}
	for _, name := range signerHeaderNames {
		if value := signed[name]; value != "" {
			headers[name] = value
		}
	}
	return nil
}

// skipPlaybackForSigner 报告当前配置是否跳过取流端点。
func skipPlaybackForSigner() bool {
	remoteSignerMu.RLock()
	defer remoteSignerMu.RUnlock()
	return remoteSignerSkipPlayback
}

// isPlaybackEndpoint 判断是否取流端点。video_detail（详情）不含 "video_model"，
// 因此与 detail/danmaku 精确区分。
func isPlaybackEndpoint(rawURL string) bool {
	path := rawURL
	if i := strings.Index(path, "?"); i >= 0 {
		path = path[:i]
	}
	return strings.Contains(path, "video_model")
}

// Do 为带签名头的请求重新签名，再交给下层 Transport 发送。签名失败时
// 不发送请求，返回的错误包含 ErrSignerUnavailable 和签名服务给出的原因。
func (t *remoteSigner) Do(ctx context.Context, req *Request) (*Response, error) {
	if req == nil || !hasHeader(req.Headers, "x-medusa") {
		return t.next.Do(ctx, req)
	}
	// 取流端点已由 SDK 自己的 V5 播放签名器签好，通用签名重签会拿到空 body。
	if skipPlaybackForSigner() && isPlaybackEndpoint(req.URL) {
		return t.next.Do(ctx, req)
	}
	// 进程内钩子优先：签名发生在当前 goroutine，不新起 goroutine、不开端口。
	if hook := currentExternalSigner(); hook != nil {
		signed, err := hook(req.URL, req.Body)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrSignerUnavailable, err)
		}
		if err := replaceSignatureHeaders(req.Headers, signed); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrSignerUnavailable, err)
		}
		return t.next.Do(ctx, req)
	}
	if endpoint, _ := currentRemoteSigner(); endpoint != "" {
		if err := t.sign(ctx, req, endpoint); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrSignerUnavailable, err)
		}
	}
	return t.next.Do(ctx, req)
}

func (t *remoteSigner) sign(ctx context.Context, req *Request, endpoint string) error {
	var payload bytes.Buffer
	enc := json.NewEncoder(&payload)
	enc.SetEscapeHTML(false)
	in := map[string]string{"url": req.URL}
	if len(req.Body) > 0 {
		in["body_hex"] = hex.EncodeToString(req.Body)
	}
	if err := enc.Encode(in); err != nil {
		return err
	}
	headers := map[string]string{
		"Content-Type":    "application/json",
		"Accept-Encoding": "identity",
	}
	_, token := currentRemoteSigner()
	if token != "" {
		headers["X-Signer-Token"] = token
	}
	resp, err := t.next.Do(ctx, &Request{
		Method: "POST", URL: endpoint + "/feature-hash", Headers: headers, Body: payload.Bytes(),
	})
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("openhongguo-signer: %v", err)
	}
	if resp == nil {
		return errors.New("openhongguo-signer: no response")
	}
	if resp.StatusCode != 200 {
		var e struct {
			Error   string `json:"error"`
			Neptune string `json:"neptune"`
		}
		_ = json.Unmarshal(resp.Body, &e)
		switch {
		case e.Error == "":
			return fmt.Errorf("openhongguo-signer: HTTP %d", resp.StatusCode)
		case e.Neptune != "":
			return fmt.Errorf("%s (X-Neptune %s)", e.Error, e.Neptune)
		default:
			return errors.New(e.Error)
		}
	}
	var out struct {
		Headers map[string]string `json:"headers"`
	}
	if err := json.Unmarshal(resp.Body, &out); err != nil {
		return fmt.Errorf("openhongguo-signer: bad response: %v", err)
	}
	got := make(map[string]string, len(out.Headers))
	for k, v := range out.Headers {
		got[strings.ToLower(k)] = v
	}
	if got["x-medusa"] == "" {
		return errors.New("openhongguo-signer: no signature returned")
	}
	for name := range req.Headers {
		for _, h := range signatureHeaders {
			if strings.EqualFold(name, h) {
				delete(req.Headers, name)
			}
		}
	}
	for _, h := range signatureHeaders {
		if v := got[h]; v != "" {
			req.Headers[h] = v
		}
	}
	return nil
}

func hasHeader(headers map[string]string, name string) bool {
	for k := range headers {
		if strings.EqualFold(k, name) {
			return true
		}
	}
	return false
}
