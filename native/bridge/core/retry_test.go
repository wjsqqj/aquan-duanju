package core

// retry_test.go — 设备级重试的判定与全链失败的错误语义。

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/beilunyang/openhongguo/sdk"
)

func TestDeviceLimitedRecognizes110001(t *testing.T) {
	base := &sdk.CodeError{Code: 110001, Message: "未知异常"}
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"direct", base, true},
		{"wrapped", fmt.Errorf("getSeries: %w", base), true},
		{"joined", fmt.Errorf("%w: %w", sdk.ErrAnonymousLimited, base), true},
		{"other-code", &sdk.CodeError{Code: 100001, Message: "参数错误"}, false},
		{"anonymous-limited", sdk.ErrAnonymousLimited, true},
		{"device-rejected", sdk.ErrDeviceRejected, true},
		{"playback-unavailable", sdk.ErrPlaybackUnavailable, true},
		{"plain", errors.New("boom"), false},
		{"nil", nil, false},
	}
	for _, tc := range cases {
		if got := deviceLimited(tc.err); got != tc.want {
			t.Fatalf("%s: deviceLimited = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// 全链失败必须能被上层当成设备级错误：否则不会换设备，直接落到 SOURCE_BLOCKED。
func TestV5ExhaustedIsDeviceLimited(t *testing.T) {
	err := v5Exhausted("single: empty; tab: empty; pure: empty; native: empty")
	if !errors.Is(err, sdk.ErrAnonymousLimited) {
		t.Fatalf("errors.Is(ErrAnonymousLimited) = false: %v", err)
	}
	if !deviceLimited(err) {
		t.Fatal("deviceLimited should accept the exhausted error")
	}
	// 原始原因必须保留，否则线上无法区分「接口下线」和「设备被限」。
	for _, want := range []string{"single: empty", "native: empty"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("message lost %q: %s", want, err.Error())
		}
	}
}
