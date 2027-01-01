package core

// reset_device_test.go — resetDevice 的复合语义：清进程内失败状态 → 轮换 v5 身份 →
// 重置 SDK 设备。真注册设备要联网，这里用假 resetter（core.go 的 deviceResetter）
// 验证顺序与失败语义，不触网、不依赖 cgo。

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/beilunyang/openhongguo/sdk"
	"github.com/beilunyang/openhongguo/sdk/model"
	"github.com/wjsqqj/aquan-core/hongguov5"
)

// fakeDeviceResetter 记录 ResetDevice 的调用次数，并在被调用的那一刻快照进程内
// 状态——用来验证「先清状态、再注册设备」的顺序，而不只是看最终结果。
type fakeDeviceResetter struct {
	calls   int
	err     error
	atReset struct {
		breakerOpen bool
		streak      int
		cacheLen    int
		signerNil   bool
		failedNil   bool
	}
}

func (f *fakeDeviceResetter) ResetDevice(context.Context) error {
	f.calls++
	f.atReset.breakerOpen = v5BreakerOpen()
	v5mu.Lock()
	f.atReset.streak, f.atReset.cacheLen = v5failStreak, len(v5cache)
	v5mu.Unlock()
	localSigner.mu.Lock()
	f.atReset.signerNil, f.atReset.failedNil = localSigner.signer == nil, localSigner.failed == nil
	localSigner.mu.Unlock()
	return f.err
}

// seedDeadChannelState 复现「通道全挂后用户点重试」时的进程内状态：熔断打开、
// 解析缓存有残留、签名器与初始化失败都被缓存。
func seedDeadChannelState(t *testing.T) {
	t.Helper()
	v5ResetForTest()
	t.Cleanup(v5ResetForTest)
	isolateLocalSigner(t)
	v5mu.Lock()
	v5cache[v5TestProfile+"|"+v5TestEpisode] = v5cacheEntry{
		playback: &model.Playback{EpisodeID: v5TestEpisode}, expires: time.Now().Add(time.Hour),
	}
	v5mu.Unlock()
	for i := 0; i < sidecarFailStreak; i++ {
		v5NoteFail()
	}
	localSigner.mu.Lock()
	localSigner.signer = &hongguov5.LocalSigner{}
	localSigner.failed = errors.New("cached init failure")
	localSigner.mu.Unlock()
	if !v5BreakerOpen() {
		t.Fatal("前置条件：熔断应已打开")
	}
}

// assertChannelStateCleared 断言进程内的失败状态已清空。
func assertChannelStateCleared(t *testing.T, when string) {
	t.Helper()
	if v5BreakerOpen() {
		t.Fatalf("%s：熔断应关闭", when)
	}
	v5mu.Lock()
	streak, cached, inflight := v5failStreak, len(v5cache), v5inFlight
	v5mu.Unlock()
	if streak != 0 || cached != 0 || inflight != nil {
		t.Fatalf("%s：v5 状态应清零: streak=%d cache=%d inflight=%v", when, streak, cached, inflight)
	}
	localSigner.mu.Lock()
	signer, failed := localSigner.signer, localSigner.failed
	localSigner.mu.Unlock()
	if signer != nil || failed != nil {
		t.Fatalf("%s：签名器缓存与失败应被丢弃: signer=%v failed=%v", when, signer, failed)
	}
}

// writeV5Identity 在 profileDir 旁放好 v5 身份文件与一份素材，返回 v5 数据目录
// （与生产同一推导：v5DataDir(profilePath)）。
func writeV5Identity(t *testing.T, profileDir string) string {
	t.Helper()
	v5Dir := v5DataDir(filepath.Join(profileDir, "device.json"))
	for path, content := range map[string]string{
		filepath.Join(v5Dir, "hongguo-device.json"):      `{"params":{"device_id":"1"}}`,
		filepath.Join(v5Dir, "hongguo-sdk-session.json"): `{"token":"t"}`,
		filepath.Join(v5Dir, "playback-sdk", "x"):        "material",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return v5Dir
}

func assertRemoved(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("%s 应被移除（Stat err = %v）", filepath.Base(path), err)
	}
}

func TestResetAllDevicesClearsStateThenRotatesBothIdentities(t *testing.T) {
	seedDeadChannelState(t)
	v5Dir := writeV5Identity(t, t.TempDir())
	resetter := &fakeDeviceResetter{}

	result, err := resetAllDevicesIn(context.Background(), resetter, v5Dir)
	if err != nil {
		t.Fatalf("resetAllDevices: %v", err)
	}
	if resetter.calls != 1 {
		t.Fatalf("SDK 设备应恰好重置 1 次，实际 %d 次", resetter.calls)
	}
	// 顺序：注册 SDK 设备的那一刻，进程内状态已经清完（注册失败也不能让熔断留着）。
	if s := resetter.atReset; s.breakerOpen || s.streak != 0 || s.cacheLen != 0 || !s.signerNil || !s.failedNil {
		t.Fatalf("ResetDevice 调用时进程内状态应已清空，实际快照: %+v", s)
	}
	assertChannelStateCleared(t, "重置后")
	// v5 身份：两个文件都删，素材保留。
	assertRemoved(t, filepath.Join(v5Dir, "hongguo-device.json"))
	assertRemoved(t, filepath.Join(v5Dir, "hongguo-sdk-session.json"))
	if _, err := os.Stat(filepath.Join(v5Dir, "playback-sdk", "x")); err != nil {
		t.Fatalf("素材目录不应被触碰: %v", err)
	}
	// 返回形状（Dart 不读，但探针 / 日志会看）：全部成功时没有 v5Error 字段。
	want := map[string]any{"sdkDevice": true, "v5Device": true}
	if !reflect.DeepEqual(result, want) {
		t.Fatalf("result = %v, want %v", result, want)
	}
	if out := envelopeJSON(result, nil); out != `{"result":{"sdkDevice":true,"v5Device":true}}` {
		t.Fatalf("信封形状变了: %s", out)
	}
}

// SDK 设备重置失败：错误照旧上抛（既有语义），但进程内状态必须已经清掉，
// v5 身份也已经轮换——两步都排在 SDK 注册之前。
func TestResetAllDevicesSDKFailureStillClearsState(t *testing.T) {
	seedDeadChannelState(t)
	v5Dir := writeV5Identity(t, t.TempDir())
	resetter := &fakeDeviceResetter{err: sdk.ErrDeviceRejected}

	result, err := resetAllDevicesIn(context.Background(), resetter, v5Dir)
	if !errors.Is(err, sdk.ErrDeviceRejected) {
		t.Fatalf("SDK 重置失败应原样上抛: %v", err)
	}
	if result != nil {
		t.Fatalf("失败时不应返回摘要: %v", result)
	}
	if s := resetter.atReset; s.breakerOpen || s.streak != 0 || s.cacheLen != 0 {
		t.Fatalf("注册失败前状态就该已清空，实际快照: %+v", s)
	}
	assertChannelStateCleared(t, "SDK 重置失败后")
	assertRemoved(t, filepath.Join(v5Dir, "hongguo-device.json"))
	assertRemoved(t, filepath.Join(v5Dir, "hongguo-sdk-session.json"))
}

// v5 身份删不掉（Windows：hongguo-device.json 是个非空目录，os.Remove 失败）：
// 不能阻断 SDK 设备重置，失败只进结果字段。
func TestResetAllDevicesV5RemovalFailureDoesNotAbort(t *testing.T) {
	seedDeadChannelState(t)
	v5Dir := writeV5Identity(t, t.TempDir())
	stubborn := filepath.Join(v5Dir, "hongguo-device.json")
	if err := os.Remove(stubborn); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(stubborn, "child"), 0o755); err != nil {
		t.Fatal(err)
	}
	resetter := &fakeDeviceResetter{}

	result, err := resetAllDevicesIn(context.Background(), resetter, v5Dir)
	if err != nil {
		t.Fatalf("v5 删除失败不应阻断: %v", err)
	}
	if resetter.calls != 1 {
		t.Fatalf("SDK 设备仍应重置 1 次，实际 %d 次", resetter.calls)
	}
	if result["sdkDevice"] != true || result["v5Device"] != false {
		t.Fatalf("result = %v, want sdkDevice=true v5Device=false", result)
	}
	if v5Error, _ := result["v5Error"].(string); v5Error == "" {
		t.Fatalf("删除失败的原因应进 v5Error: %v", result)
	}
	// 删不掉的那份留着，另一份照删；进程内状态照样清空。
	if _, err := os.Stat(stubborn); err != nil {
		t.Fatalf("非空目录不应被删掉: %v", err)
	}
	assertRemoved(t, filepath.Join(v5Dir, "hongguo-sdk-session.json"))
	assertChannelStateCleared(t, "v5 删除失败后")
	// 信封里带上失败原因（含系统路径，经 JSON 转义），按解码后的形状比对。
	env := decode(t, envelopeJSON(result, nil))
	want := map[string]any{"sdkDevice": true, "v5Device": false, "v5Error": result["v5Error"]}
	if !reflect.DeepEqual(env.Result, want) {
		t.Fatalf("信封形状变了: %+v", env.Result)
	}
}

// 自动换设备路径（callWithDeviceHeal）不走复合重置：只换 SDK 设备，不碰 v5 的
// 缓存 / 熔断——否则每次设备级失败都会触发一次 v5 双注册。
func TestCallWithDeviceHealKeepsSDKOnlyReset(t *testing.T) {
	v5ResetForTest()
	t.Cleanup(v5ResetForTest)
	cacheKey := v5TestProfile + "|" + v5TestEpisode
	v5mu.Lock()
	v5cache[cacheKey] = v5cacheEntry{playback: &model.Playback{}, expires: time.Now().Add(time.Hour)}
	v5mu.Unlock()
	resetter := &fakeDeviceResetter{}
	runs := 0

	v, err := callWithDeviceHeal(context.Background(), resetter, func(context.Context) (any, error) {
		runs++
		if runs == 1 {
			return nil, sdk.ErrDeviceRejected
		}
		return "ok", nil
	})
	if v != "ok" || err != nil || runs != 2 || resetter.calls != 1 {
		t.Fatalf("应换设备后重跑一次: v=%v err=%v runs=%d resets=%d", v, err, runs, resetter.calls)
	}
	if resetter.atReset.cacheLen != 1 {
		t.Fatalf("自动路径不应清 v5 缓存，调用时缓存条数 = %d", resetter.atReset.cacheLen)
	}
	v5mu.Lock()
	_, cached := v5cache[cacheKey]
	v5mu.Unlock()
	if !cached {
		t.Fatal("自动换设备后 v5 缓存应原样保留")
	}
}
