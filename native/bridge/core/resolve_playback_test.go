package core

// resolve_playback_test.go — resolvePlayback（投屏连播 / 恢复用的 FFI 方法）V5 优先：
// V5 出模型即返回 channel=v5-*（带内容密钥），旧 app-sdk 链路不再被碰；V5 失败
// 才回落旧实现，结果与错误都与改动前一致（channel=app-sdk）。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/beilunyang/openhongguo/sdk"
	"github.com/beilunyang/openhongguo/sdk/model"
)

type v5Entry func(context.Context, *sdk.Client, string) (*model.Playback, model.ContentKey, string, error)

// injectResolvePlaybackV5 用假实现替换 resolvePlayback 的 v5 入口，用例结束还原。
func injectResolvePlaybackV5(t *testing.T, fn v5Entry) {
	t.Helper()
	prev := resolvePlaybackViaV5
	resolvePlaybackViaV5 = fn
	t.Cleanup(func() { resolvePlaybackViaV5 = prev })
}

func resolvePlaybackArgs(id string) []json.RawMessage {
	return []json.RawMessage{json.RawMessage(`"` + id + `"`)}
}

func mustPlaybackResult(t *testing.T, v any, err error) playbackResult {
	t.Helper()
	if err != nil {
		t.Fatalf("resolvePlayback: %v", err)
	}
	result, ok := v.(playbackResult)
	if !ok {
		t.Fatalf("结果类型 = %T", v)
	}
	return result
}

// V5 出模型：直接返回 v5-* 结果与内容密钥，旧 app-sdk 链路一次都不该跑——
// 这里连客户端都不给（nil），旧链路一旦被碰到就是 nil 解引用。
func TestResolvePlaybackPrefersV5(t *testing.T) {
	v5ResetForTest()
	t.Cleanup(v5ResetForTest)
	pb, key, _, _ := fakeV5Model(v5TestEpisode)
	calls := 0
	injectResolvePlaybackV5(t, func(_ context.Context, got *sdk.Client, id string) (*model.Playback, model.ContentKey, string, error) {
		calls++
		if got != nil || id != v5TestEpisode {
			t.Errorf("v5 入口参数应原样透传: client=%v id=%q", got, id)
		}
		return pb, key, v5SourceSingle, nil
	})

	v, err := methods["resolvePlayback"](context.Background(), nil, resolvePlaybackArgs(v5TestEpisode))
	result := mustPlaybackResult(t, v, err)
	if calls != 1 {
		t.Fatalf("v5 入口应恰好调用 1 次，实际 %d 次", calls)
	}
	if result.Channel != "v5-single" || result.Playback != pb {
		t.Fatalf("应返回 V5 的模型与通道标记: channel=%q playback=%v", result.Channel, result.Playback)
	}
	if result.ContentKey == nil || result.ContentKey.Hex != key.Hex {
		t.Fatalf("内容密钥应透传: %v", result.ContentKey)
	}
	// 信封与 resolvePlaybackWeb 的 V5 结果同构：channel=v5-*，contentKey 带 key。
	env := decode(t, envelopeJSON(v, nil))
	got := env.Result.(map[string]any)
	if got["channel"] != "v5-single" {
		t.Fatalf("信封 channel = %v", got["channel"])
	}
	if ck, _ := got["contentKey"].(map[string]any); ck["key"] != key.Hex {
		t.Fatalf("信封 contentKey = %v", got["contentKey"])
	}
}

// 明文分集：V5 没给内容密钥时省略 contentKey（不输出空对象），channel 仍为 v5-*。
func TestResolvePlaybackV5WithoutKeyOmitsContentKey(t *testing.T) {
	pb, _, _, _ := fakeV5Model(v5TestEpisode)
	injectResolvePlaybackV5(t, func(context.Context, *sdk.Client, string) (*model.Playback, model.ContentKey, string, error) {
		return pb, model.ContentKey{}, v5SourceNative, nil
	})

	v, err := methods["resolvePlayback"](context.Background(), nil, resolvePlaybackArgs(v5TestEpisode))
	result := mustPlaybackResult(t, v, err)
	if result.Channel != "v5-native" || result.Playback != pb || result.ContentKey != nil {
		t.Fatalf("明文分集不应带 contentKey: %+v", result)
	}
	if out := envelopeJSON(v, nil); strings.Contains(out, "contentKey") {
		t.Fatalf("信封不应出现 contentKey: %s", out)
	}
}

// V5 失败：回落旧 app-sdk 实现。用真实客户端 + 假 transport 把旧链路本身跑一遍
// （不触网）：两条旧腿（video_tab GET → multi POST）都打到、且都在 V5 之后；旧链路
// 全空时错误仍是旧链路的 PLAYBACK_UNAVAILABLE——与改动前一致（这正是 2027-01-01
// 线上「投屏连播失败」的形态：V5 熔断 → 旧链路 200 + 空 body）。
func TestResolvePlaybackFallsBackToLegacyWhenV5Fails(t *testing.T) {
	v5ResetForTest()
	t.Cleanup(v5ResetForTest)
	tr := &scriptTransport{}
	c := newFakeClient(t, tr)
	injectResolvePlaybackV5(t, func(context.Context, *sdk.Client, string) (*model.Playback, model.ContentKey, string, error) {
		if len(tr.sent) != 0 {
			t.Errorf("V5 应先于旧链路尝试，此前已发请求: %+v", tr.sent)
		}
		return nil, model.ContentKey{}, "", fmt.Errorf("%w: breaker-open", ErrV5Unavailable)
	})

	v, err := methods["resolvePlayback"](context.Background(), c, resolvePlaybackArgs(v5TestEpisode))
	if v != nil || !errors.Is(err, sdk.ErrPlaybackUnavailable) {
		t.Fatalf("应回落旧链路并带回旧链路的错误: v=%v err=%v", v, err)
	}
	if m := errorJSON(err); m["code"] != "PLAYBACK_UNAVAILABLE" {
		t.Fatalf("错误码应与改动前一致: %v", m)
	}
	var legs []string
	for _, req := range tr.sent {
		legs = append(legs, req.Method+" "+req.Path)
	}
	want := []string{
		"GET /reading/bookapi/video_tab/multi_video_model/v1/",
		"POST /novel/player/multi_video_model/v1/",
	}
	if strings.Join(legs, "|") != strings.Join(want, "|") {
		t.Fatalf("旧链路两条腿应照旧打到: %v", legs)
	}
}

// V5 失败而旧链路有模型：返回的就是旧实现的结果（channel=app-sdk），V5 的失败
// 不改写它；GET 命中后不该再打 POST。
func TestResolvePlaybackReturnsLegacyModelWhenV5Fails(t *testing.T) {
	v5ResetForTest()
	t.Cleanup(v5ResetForTest)
	tr := &scriptTransport{script: []func(sdkRequest) *sdk.Response{modelResponse(v5TestEpisode)}}
	c := newFakeClient(t, tr)
	injectResolvePlaybackV5(t, func(context.Context, *sdk.Client, string) (*model.Playback, model.ContentKey, string, error) {
		return nil, model.ContentKey{}, "", errors.New("v5 down")
	})

	v, err := methods["resolvePlayback"](context.Background(), c, resolvePlaybackArgs(v5TestEpisode))
	result := mustPlaybackResult(t, v, err)
	if result.Channel != "app-sdk" || result.Playback == nil || len(result.Playback.Streams) != 1 || result.ContentKey != nil {
		t.Fatalf("应返回旧实现的明文模型: %+v", result)
	}
	if len(tr.sent) != 1 || tr.sent[0].Method != "GET" {
		t.Fatalf("旧链路 GET 命中后不该再打 POST: %+v", tr.sent)
	}
}

// 不注入、走真实 resolveViaV5：假 transport 对单集 POST 回模型，方法应返回
// channel=v5-single；同集再调一次命中进程内缓存，不再发请求（投屏连播可直接
// 共用播放页已解析的模型）。
func TestResolvePlaybackRealV5Chain(t *testing.T) {
	v5ResetForTest()
	t.Cleanup(v5ResetForTest)
	tr := &scriptTransport{script: []func(sdkRequest) *sdk.Response{modelResponse(v5TestEpisode)}}
	c := newFakeClient(t, tr)
	// 缓存键取自 profilePathOf(c)：生产由 New 记下档案路径，这里补记。
	rememberProfilePath(c, v5TestProfile)
	t.Cleanup(func() { profilePaths.Delete(c) })

	for i := 0; i < 2; i++ {
		v, err := methods["resolvePlayback"](context.Background(), c, resolvePlaybackArgs(v5TestEpisode))
		result := mustPlaybackResult(t, v, err)
		if result.Channel != "v5-single" || result.Playback == nil || len(result.Playback.Streams) != 1 {
			t.Fatalf("第 %d 次：应返回 v5-single 模型: %+v", i+1, result)
		}
	}
	if len(tr.sent) != 1 || tr.sent[0].Path != "/novel/player/video_model/v1/" {
		t.Fatalf("第二次应命中缓存，实际发出请求: %+v", tr.sent)
	}
}
