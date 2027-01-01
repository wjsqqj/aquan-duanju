package core

// sdkfake_test.go — 离线驱动真实 *sdk.Client 的最小替身。ProfileStore 直接给一份
// 「已注册」的匿名档案（否则首个请求会去注册设备）；Transport 只记录请求并按脚本
// 回响应。签名（V5 三头 / Argus + Ladon）都是纯 Go，照常执行——所以断言的是
// 「真正发出去的请求」，而不是某个形态结构体。

import (
	"context"
	"net/url"
	"strconv"
	"testing"

	"github.com/beilunyang/openhongguo/sdk"
	"github.com/beilunyang/openhongguo/sdk/model"
)

// fakeProfileStore 持有一份已就绪的匿名档案。
type fakeProfileStore struct{ profile *sdk.DeviceProfile }

func (s *fakeProfileStore) Load(context.Context) (*sdk.DeviceProfile, error) {
	if s.profile == nil {
		return nil, sdk.ErrProfileNotFound
	}
	return s.profile, nil
}

func (s *fakeProfileStore) Save(_ context.Context, p *sdk.DeviceProfile) error {
	s.profile = p
	return nil
}

func (s *fakeProfileStore) Reset(context.Context) error {
	s.profile = nil
	return nil
}

// sdkRequest 是一次被发出的 SDK 请求的可读记录。
type sdkRequest struct {
	Method string
	Host   string
	Path   string
	Query  url.Values
}

// Level 是请求里的 device_level（query 与 biz_param 同值）。
func (r sdkRequest) Level() string { return r.Query.Get("device_level") }

// scriptTransport 按顺序返回脚本里的响应；脚本用完后一律回 200 + 空 body（线上
// 「被风控清空」的形态）。每个请求都记进 sent。
type scriptTransport struct {
	sent   []sdkRequest
	script []func(sdkRequest) *sdk.Response
}

func (f *scriptTransport) Do(_ context.Context, req *sdk.Request) (*sdk.Response, error) {
	u, err := url.Parse(req.URL)
	if err != nil {
		return nil, err
	}
	sent := sdkRequest{Method: req.Method, Host: u.Hostname(), Path: u.Path, Query: u.Query()}
	f.sent = append(f.sent, sent)
	if len(f.script) > 0 {
		next := f.script[0]
		f.script = f.script[1:]
		return next(sent), nil
	}
	return emptyResponse(), nil
}

func emptyResponse() *sdk.Response { return &sdk.Response{StatusCode: 200} }

// playbackBody 是一集的明文播放模型（1 轨 h264 1080p），外层取 video_model 形态
// （字符串化的 JSON，与线上单集 / video_tab 响应同形）。
func playbackBody(ep string) string {
	inner := `{"video_id":"` + ep + `","video_list":[{"main_url":"https://cdn.example/` + ep +
		`.mp4","definition":"1080p","video_meta":{"width":1920,"height":1080,"codec_type":"h264","bitrate":1234}}]}`
	return `{"code":0,"data":{"video_model":` + strconv.Quote(inner) + `}}`
}

// modelResponse 回一集明文模型（h264，不会触发 bytevc2 编码协商）。
func modelResponse(ep string) func(sdkRequest) *sdk.Response {
	return func(sdkRequest) *sdk.Response {
		return &sdk.Response{StatusCode: 200, Body: []byte(playbackBody(ep))}
	}
}

// newFakeClient 建一个走假 transport 的真实客户端；档案已就绪，不触网。
func newFakeClient(t *testing.T, tr *scriptTransport) *sdk.Client {
	t.Helper()
	device := model.DefaultDevice
	c, err := sdk.NewClient(sdk.Options{
		Transport: tr,
		ProfileStore: &fakeProfileStore{profile: &sdk.DeviceProfile{
			CDID: "fixture-cdid", OpenUDID: "fixture-openudid", ClientUDID: "fixture-clientudid",
			DeviceID: "1234567890123456789", InstallID: "9876543210987654321",
			TTReq: "fixture-ttreq", Device: &device,
		}},
		DeviceResets:       sdk.Int(0),
		SignerSkipPlayback: true, // 与 core.config.apply 的默认一致
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}
