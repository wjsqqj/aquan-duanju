package core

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

func stubWebdetail(t *testing.T, fn func(context.Context, string) (*model.Series, []model.Episode, error)) {
	t.Helper()
	old := webdetailFetch
	webdetailFetch = fn
	t.Cleanup(func() { webdetailFetch = old })
}

func shortCircuitErr() error { return &sdk.CodeError{Code: 110001, Message: "unknown"} }

func TestWebDetailDiag(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{errors.New("webdetail: HTTP 403"), "webdetail: HTTP 403"},
		{errors.New("HTTP 403"), "webdetail: HTTP 403"},
		{errors.New("parse failed"), "webdetail: parse failed"},
	}
	for _, tc := range cases {
		if got := webDetailDiag(tc.err); got != tc.want {
			t.Fatalf("webDetailDiag(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}

func TestIs110001(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"110001", shortCircuitErr(), true},
		{"wrapped 110001", fmt.Errorf("series: %w", shortCircuitErr()), true},
		{"other code", &sdk.CodeError{Code: 101115, Message: "gone"}, false},
		{"plain error", errors.New("network down"), false},
		{"sentinel", sdk.ErrTransport, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := is110001(tc.err); got != tc.want {
				t.Fatalf("is110001(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestSeriesFallbackPrimarySuccess(t *testing.T) {
	want := &model.Series{SeriesSummary: model.SeriesSummary{ID: "1", Title: "主源剧"}}
	stubWebdetail(t, func(context.Context, string) (*model.Series, []model.Episode, error) {
		t.Fatal("主源成功时不应触发官网 SSR 降级")
		return nil, nil, nil
	})
	got, err := seriesWithWebFallback(context.Background(), "1", func() (*model.Series, error) {
		return want, nil
	})
	if err != nil || got != want {
		t.Fatalf("got=%+v err=%v, want 主源结果零变化", got, err)
	}
}

func TestSeriesFallbackNon110001Unchanged(t *testing.T) {
	wantErr := fmt.Errorf("%w: read timeout", sdk.ErrTransport)
	stubWebdetail(t, func(context.Context, string) (*model.Series, []model.Episode, error) {
		t.Fatal("非 110001 不应触发官网 SSR 降级")
		return nil, nil, nil
	})
	_, err := seriesWithWebFallback(context.Background(), "1", func() (*model.Series, error) {
		return nil, wantErr
	})
	if err != wantErr {
		t.Fatalf("err = %v, want 原错误 %v", err, wantErr)
	}
}

func TestSeriesFallback110001Success(t *testing.T) {
	want := &model.Series{SeriesSummary: model.SeriesSummary{ID: "7678", Title: "SSR 剧", EpisodeCount: 78}}
	eps := []model.Episode{{ID: "v1_a", SeriesID: "7678", Number: 1}}
	stubWebdetail(t, func(_ context.Context, id string) (*model.Series, []model.Episode, error) {
		if id != "7678" {
			t.Fatalf("fetch id = %q, want 7678", id)
		}
		return want, eps, nil
	})
	got, err := seriesWithWebFallback(context.Background(), "7678", func() (*model.Series, error) {
		return nil, shortCircuitErr()
	})
	if err != nil {
		t.Fatalf("err=%v, want SSR 详情", err)
	}
	res, ok := got.(*webSeriesResult)
	if !ok || res.Series != want || res.Channel != webDetailChannel {
		t.Fatalf("got=%+v, want 通道标记 %q 的 SSR 详情", got, webDetailChannel)
	}
	// R4：序列化后 Series 字段平铺在同层 + channel 键，Dart 可忽略该键。
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"channel":"web-ssr"`) || !strings.Contains(string(b), `"id":"7678"`) {
		t.Fatalf("序列化缺通道标记或 Series 字段未平铺: %s", b)
	}
}

func TestSeriesFallbackAllFailKeepsDiagnostic(t *testing.T) {
	stubWebdetail(t, func(context.Context, string) (*model.Series, []model.Episode, error) {
		return nil, nil, errors.New("webdetail: HTTP 403")
	})
	_, err := seriesWithWebFallback(context.Background(), "1", func() (*model.Series, error) {
		return nil, shortCircuitErr()
	})
	if err == nil || !is110001(err) {
		t.Fatalf("全失败应保留原 110001: %v", err)
	}
	var carrier interface{ Diagnostic() string }
	// 备源错误自带 "webdetail: " 前缀时不得重复叠加。
	if !errors.As(err, &carrier) || carrier.Diagnostic() != "webdetail: HTTP 403" {
		t.Fatalf("diagnostic 缺失或出现双前缀: %v", err)
	}
	m := errorJSON(err)
	if m["code"] != "UNKNOWN" || !strings.Contains(fmt.Sprint(m["diagnostic"]), "webdetail: HTTP 403") {
		t.Fatalf("errorJSON = %v", m)
	}
}

func TestEpisodesFallback110001Success(t *testing.T) {
	eps := []model.Episode{{ID: "v1_a", SeriesID: "7678", Number: 1}, {ID: "v1_b", SeriesID: "7678", Number: 2}}
	stubWebdetail(t, func(context.Context, string) (*model.Series, []model.Episode, error) {
		return &model.Series{}, eps, nil
	})
	got, err := episodesWithWebFallback(context.Background(), "7678", func() (*sdk.Page[model.Episode], error) {
		return nil, shortCircuitErr()
	})
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	res, ok := got.(*webEpisodesResult)
	if !ok || res.Page == nil || len(res.Page.Items) != 2 || res.Page.Items[1].ID != "v1_b" {
		t.Fatalf("page = %+v, want 2 个 SSR 分集", got)
	}
	if res.Channel != webDetailChannel {
		t.Fatalf("channel = %q, want %q", res.Channel, webDetailChannel)
	}
	// 分页字段平铺 + channel；Dart AquaPage.fromJson 只读 items/cursor/has_more。
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"channel":"web-ssr"`) || !strings.Contains(string(b), `"items"`) {
		t.Fatalf("序列化缺通道标记或 items 未平铺: %s", b)
	}
}

func TestEpisodesFallbackAllFail(t *testing.T) {
	stubWebdetail(t, func(context.Context, string) (*model.Series, []model.Episode, error) {
		return nil, nil, errors.New("parse failed")
	})
	_, err := episodesWithWebFallback(context.Background(), "1", func() (*sdk.Page[model.Episode], error) {
		return nil, shortCircuitErr()
	})
	if err == nil || !is110001(err) {
		t.Fatalf("全失败应保留原 110001: %v", err)
	}
	var carrier interface{ Diagnostic() string }
	if !errors.As(err, &carrier) || !strings.Contains(carrier.Diagnostic(), "parse failed") {
		t.Fatalf("diagnostic 缺失: %v", err)
	}
}
