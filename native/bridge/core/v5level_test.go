package core

// v5level_test.go — 单集 POST 的 device_level 顺序：每个 host 先 lv4（全 bytevc1），
// 空响应才在同一 host 补 lv1；HONGGUO_V5_LEVEL=1 回到「仅 lv1」的旧行为。
//
// 用真实 *sdk.Client + 假 transport（sdkfake_test.go）断言真正发出去的请求——
// device_level 经 v5ShapePairs 进入签名 query，签名照常执行，不触网。

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/beilunyang/openhongguo/sdk"
)

// assertV5Requests 按顺序比对发出的单集请求，每项形如 "host lvN"。
func assertV5Requests(t *testing.T, tr *scriptTransport, want []string) {
	t.Helper()
	var got []string
	for _, req := range tr.sent {
		got = append(got, req.Host+" lv"+req.Level())
	}
	if strings.Join(got, " > ") != strings.Join(want, " > ") {
		t.Fatalf("请求序列:\n got = %v\nwant = %v", got, want)
	}
}

func TestV5Level4EnabledSwitch(t *testing.T) {
	// 默认开启；只有显式设 1 才关闭（运行时回滚开关）。
	for value, want := range map[string]bool{"": true, "4": true, "0": true, "1": false, " 1 ": false} {
		t.Setenv("HONGGUO_V5_LEVEL", value)
		if got := v5Level4Enabled(); got != want {
			t.Fatalf("HONGGUO_V5_LEVEL=%q: v5Level4Enabled = %v, want %v", value, got, want)
		}
	}
}

// lv4 命中：每个集只发 1 次请求，且就是 device_level=4（成功路径不增加匿名配额消耗）。
func TestResolvePureSingleLevel4HitIsOneRequest(t *testing.T) {
	t.Setenv("HONGGUO_V5_PROFILE", "")
	t.Setenv("HONGGUO_V5_LEVEL", "")
	tr := &scriptTransport{script: []func(sdkRequest) *sdk.Response{modelResponse(v5TestEpisode)}}
	c := newFakeClient(t, tr)

	pb, key, err := resolvePureSingleV5(context.Background(), c, v5TestEpisode)
	if err != nil || pb == nil || len(pb.Streams) != 1 {
		t.Fatalf("应拿到 lv4 的模型: pb=%v err=%v", pb, err)
	}
	if key.Hex != "" {
		t.Fatalf("明文模型不应带内容密钥: %v", key)
	}
	assertV5Requests(t, tr, []string{"reading.snssdk.com lv4"})
	if tr.sent[0].Path != "/novel/player/video_model/v1/" || tr.sent[0].Method != "POST" {
		t.Fatalf("形态不应因改档位而变: %+v", tr.sent[0])
	}
}

// lv4 空响应：在同一 host 补一次 lv1，拿到的是 lv1 的模型；不先去下一个 host。
func TestResolvePureSingleLevel4EmptyFallsBackToLevel1OnSameHost(t *testing.T) {
	t.Setenv("HONGGUO_V5_PROFILE", "")
	t.Setenv("HONGGUO_V5_LEVEL", "")
	tr := &scriptTransport{script: []func(sdkRequest) *sdk.Response{
		func(sdkRequest) *sdk.Response { return emptyResponse() },
		modelResponse(v5TestEpisode),
	}}
	c := newFakeClient(t, tr)

	pb, _, err := resolvePureSingleV5(context.Background(), c, v5TestEpisode)
	if err != nil || pb == nil || len(pb.Streams) != 1 {
		t.Fatalf("应拿到 lv1 的模型: pb=%v err=%v", pb, err)
	}
	assertV5Requests(t, tr, []string{"reading.snssdk.com lv4", "reading.snssdk.com lv1"})
}

// 两个档位在三个 host 上全空：诊断里两档都留痕，然后才走画像阶梯；阶梯保持原样
// （只补一次 74732，且仍是 lv1）。
func TestResolvePureSingleLevel4ExhaustsEachHostThenEscalates(t *testing.T) {
	t.Setenv("HONGGUO_V5_PROFILE", "")
	t.Setenv("HONGGUO_V5_LEVEL", "")
	tr := &scriptTransport{}
	c := newFakeClient(t, tr)

	_, _, err := resolvePureSingleV5(context.Background(), c, v5TestEpisode)
	if err == nil {
		t.Fatal("全空应返回错误")
	}
	if !strings.Contains(err.Error(), "lv4:") || !strings.Contains(err.Error(), "lv1:") {
		t.Fatalf("失败原因应同时保留两档的诊断: %v", err)
	}
	assertV5Requests(t, tr, []string{
		"reading.snssdk.com lv4", "reading.snssdk.com lv1",
		"api5-normal-sinfonlineb.fqnovel.com lv4", "api5-normal-sinfonlineb.fqnovel.com lv1",
		"api5-normal-lf.fqnovel.com lv4", "api5-normal-lf.fqnovel.com lv1",
		"reading.snssdk.com lv1",
	})
	if got := tr.sent[6].Query.Get("version_code"); got != "74732" {
		t.Fatalf("画像阶梯应保持原样（74732 补一次），实际 version_code=%q", got)
	}
}

// 开关关闭：与改动前完全一致——只发 lv1，命中即停，且不重复请求。
func TestResolvePureSingleLevel4DisabledSendsLevel1Only(t *testing.T) {
	t.Setenv("HONGGUO_V5_PROFILE", "")
	t.Setenv("HONGGUO_V5_LEVEL", "1")

	tr := &scriptTransport{script: []func(sdkRequest) *sdk.Response{modelResponse(v5TestEpisode)}}
	if _, _, err := resolvePureSingleV5(context.Background(), newFakeClient(t, tr), v5TestEpisode); err != nil {
		t.Fatalf("lv1 命中应成功: %v", err)
	}
	assertV5Requests(t, tr, []string{"reading.snssdk.com lv1"})

	// 全空：3 个 host × lv1 + 阶梯 1 次 = 4 次，全部 lv1。
	empty := &scriptTransport{}
	if _, _, err := resolvePureSingleV5(context.Background(), newFakeClient(t, empty), v5TestEpisode); err == nil {
		t.Fatal("全空应返回错误")
	}
	assertV5Requests(t, empty, []string{
		"reading.snssdk.com lv1",
		"api5-normal-sinfonlineb.fqnovel.com lv1",
		"api5-normal-lf.fqnovel.com lv1",
		"reading.snssdk.com lv1",
	})
}

// bytevc2ModelResponse 回一集全 bytevc2 的明文模型（开源内核解不了的编码）。
func bytevc2ModelResponse(ep string) func(sdkRequest) *sdk.Response {
	inner := `{"video_id":"` + ep + `","video_list":[{"main_url":"https://cdn.example/` + ep +
		`.mp4","definition":"1080p","video_meta":{"width":1920,"height":1080,"codec_type":"bytevc2","bitrate":1234}}]}`
	body := `{"code":0,"data":{"video_model":` + strconv.Quote(inner) + `}}`
	return func(sdkRequest) *sdk.Response { return &sdk.Response{StatusCode: 200, Body: []byte(body)} }
}

// lv4 回的模型全 bytevc2（编码协商也没救回来）：不当场接受，同 host 补 lv1 并
// 采用 lv1 的可播模型。协商的两次 codec_type 请求也打在同一 host 上。
func TestResolvePureSingleLevel4AllBytevc2TriesLevel1OnSameHost(t *testing.T) {
	t.Setenv("HONGGUO_V5_PROFILE", "")
	t.Setenv("HONGGUO_V5_LEVEL", "")
	tr := &scriptTransport{script: []func(sdkRequest) *sdk.Response{
		bytevc2ModelResponse(v5TestEpisode),                       // lv4：全 bytevc2
		func(sdkRequest) *sdk.Response { return emptyResponse() }, // 协商 codec_type=1
		func(sdkRequest) *sdk.Response { return emptyResponse() }, // 协商 codec_type=3
		modelResponse(v5TestEpisode),                              // lv1：可播
	}}
	c := newFakeClient(t, tr)

	pb, _, err := resolvePureSingleV5(context.Background(), c, v5TestEpisode)
	if err != nil || pb == nil || allStreamsBytevc2(pb) {
		t.Fatalf("应采用 lv1 的可播模型: pb=%v err=%v", pb, err)
	}
	assertV5Requests(t, tr, []string{
		"reading.snssdk.com lv4", "reading.snssdk.com lv4", "reading.snssdk.com lv4",
		"reading.snssdk.com lv1",
	})
}

// lv4 全 bytevc2 且所有 host 的 lv1 与画像阶梯都空：回头采用 lv4 的模型——
// 有模型总比没有强，播放器还有 bytevc2 转码兜底。
func TestResolvePureSingleLevel4AllBytevc2KeptAsLastResort(t *testing.T) {
	t.Setenv("HONGGUO_V5_PROFILE", "")
	t.Setenv("HONGGUO_V5_LEVEL", "")
	tr := &scriptTransport{script: []func(sdkRequest) *sdk.Response{bytevc2ModelResponse(v5TestEpisode)}}
	c := newFakeClient(t, tr)

	pb, _, err := resolvePureSingleV5(context.Background(), c, v5TestEpisode)
	if err != nil || pb == nil || !allStreamsBytevc2(pb) {
		t.Fatalf("应回头采用 lv4 的全 bytevc2 模型: pb=%v err=%v", pb, err)
	}
}
