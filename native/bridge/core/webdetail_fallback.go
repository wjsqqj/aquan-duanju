package core

import (
	"context"
	"errors"
	"strings"

	"github.com/beilunyang/openhongguo/sdk"
	"github.com/beilunyang/openhongguo/sdk/model"
	"github.com/wjsqqj/aquan-core/webdetail"
)

// 110001 是 App 详情接口 /novel/player/video_detail/v1/ 在验签前短路返回的
// 业务码。它不在 vendor 的 codeNames / Classify 里，落 KindUnknown → UI 的
// UNKNOWN 文案，换签名/设备/域名均无效。只有这一类错误才触发官网 SSR 降级；
// 直接判 CodeError.Code，不改哨兵表与 errorCodes（保持其他错误路径零变化）。
const webDetailShortCircuitCode = 110001

func is110001(err error) bool {
	if err == nil {
		return false
	}
	var codeErr *sdk.CodeError
	return errors.As(err, &codeErr) && codeErr.Code == webDetailShortCircuitCode
}

// webdetailFetch 是可注入变量：生产指向官网抓取，单测替换以覆盖降级编排，
// 无需让 sdk.Client 打真实 fqnovel 请求（implement.md S4）。
var webdetailFetch = webdetail.Fetch

// webDetailDiag 把备源失败原因整理成单次 "webdetail: " 前缀的诊断串。
// webdetail 包自身的错误（ErrWebDetail* / HTTP 状态）已经带该前缀，直接拼接
// 会出现 "webdetail: webdetail: ..."（诊断只进日志，虽无害但不利于定位）。
func webDetailDiag(werr error) string {
	const prefix = "webdetail: "
	msg := werr.Error()
	if strings.HasPrefix(msg, prefix) {
		return msg
	}
	return prefix + msg
}

// webDetailChannel 是 R4 要求的通道标记值：降级成功的响应带 channel 字段，
// 便于从 FFI 响应抓包/诊断观测「这条详情来自官网 SSR」。
const webDetailChannel = "web-ssr"

// webSeriesResult / webEpisodesResult 在降级成功时给结果附加通道标记。
// 匿名嵌入让 model.Series / sdk.Page 的字段 JSON 平铺在同一层（shape 不变），
// 只多一个 channel 键；Dart 的 Series.fromJson / AquaPage.fromJson 只按已知
// key 取值、忽略未知 key，因此 Dart 模型零改动、非 110001 路径也不经过这里。
type webSeriesResult struct {
	*model.Series
	Channel string `json:"channel"`
}

type webEpisodesResult struct {
	*sdk.Page[model.Episode]
	Channel string `json:"channel"`
}

// getSeriesWithWebFallback 包装 getSeries 主源。主源成功或非 110001 时原样
// 返回（文案/重试契约零变化）；仅 110001 时降级到官网 SSR 详情。
func getSeriesWithWebFallback(ctx context.Context, c *sdk.Client, id string) (any, error) {
	return seriesWithWebFallback(ctx, id, func() (*model.Series, error) {
		return c.GetSeries(ctx, id)
	})
}

// seriesWithWebFallback 把主源调用做参数传入，便于单测覆盖四种分支。
func seriesWithWebFallback(ctx context.Context, id string, primary func() (*model.Series, error)) (any, error) {
	series, err := primary()
	if err == nil || !is110001(err) {
		return series, err
	}
	ws, _, werr := webdetailFetch(ctx, id)
	if werr != nil {
		// 备源也失败：保留原 110001（UNKNOWN 文案），只把备源原因挂进 diagnostic。
		return nil, withDiagnostic(err, webDetailDiag(werr))
	}
	return &webSeriesResult{Series: ws, Channel: webDetailChannel}, nil
}

// listEpisodesWithWebFallback 包装 listEpisodes 主源；降级时用 SSR 的可见
// 分集（当前 5 集）产出首屏全量页，无 cursor（EpisodeOptions 的游标未启用）。
func listEpisodesWithWebFallback(ctx context.Context, c *sdk.Client, id string, o sdk.EpisodeOptions) (any, error) {
	return episodesWithWebFallback(ctx, id, func() (*sdk.Page[model.Episode], error) {
		return c.ListEpisodes(ctx, id, o)
	})
}

func episodesWithWebFallback(ctx context.Context, id string, primary func() (*sdk.Page[model.Episode], error)) (any, error) {
	page, err := primary()
	if err == nil || !is110001(err) {
		return page, err
	}
	_, eps, werr := webdetailFetch(ctx, id)
	if werr != nil {
		return nil, withDiagnostic(err, webDetailDiag(werr))
	}
	// SSR 分集已由 webdetail.ParseDetail 标记 Playable=true / Title=第N集，
	// 与主源 !DisablePlay 语义一致；分页契约不变（无 cursor），仅加 R4 通道标记。
	return &webEpisodesResult{Page: &sdk.Page[model.Episode]{Items: eps}, Channel: webDetailChannel}, nil
}
