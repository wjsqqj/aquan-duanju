// Package webdetail 实现红果官网游客态详情 SSR 降级源。
//
// 背景：App 签名详情接口 /novel/player/video_detail/v1/ 自 2026-10 起对第三方
// 客户端在验签前短路返回业务码 110001（getSeries / listEpisodes 都走它）。官网
// GET /detail?series_id=<id> 的游客态 SSR 内嵌 seriesDetail JSON，含剧名/封面/
// 集数与 vid_list（分集 item_id），无需 App 签名。本包只解析这份 SSR，产出
// model.Series 与可见分集；播放地址仍由现有 webplay / v5 链路按 vid 另取。
package webdetail

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/beilunyang/openhongguo/sdk/model"
)

const (
	siteBase = "https://hongguoduanju.com"
	// ua 与 HongguoWebSearch / webplay 保持一致的桌面 UA；移动端 UA 的详情
	// SSR 形态不同（无 accessible_episode_cnt、带 App 下载引导），必须固定。
	ua = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 " +
		"(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	// maxBody 限制单次抓取体积：整页实测约 600KB，2MiB 足够且防异常膨胀。
	maxBody = 2 << 20
)

// endpoint 是官网详情地址；测试可覆盖为 httptest 地址，生产恒为官网。
var endpoint = siteBase + "/detail"

// client 是详情抓取用的 HTTP 客户端，超时 12s（设计区间 10~15s）。
var client = &http.Client{Timeout: 12 * time.Second}

var (
	// ErrWebDetailNoData 表示 SSR 中找不到 seriesDetail 对象。
	ErrWebDetailNoData = errors.New("webdetail: seriesDetail not found")
	// ErrWebDetailInvalid 表示 seriesDetail 不是可解析的 JSON 对象。
	ErrWebDetailInvalid = errors.New("webdetail: invalid seriesDetail JSON")
	// ErrWebDetailNoVids 表示 vid_list 缺失或为空：没有可见分集时不能静默
	// 产出空列表，必须让上层回退到原始 110001 错误。
	ErrWebDetailNoVids = errors.New("webdetail: vid_list empty or missing")
)

// detailJSON 只取本方案需要的字段；SSR 内嵌对象还有 tags / reviews 等大量
// 字段，encoding/json 会自动忽略，无需逐项建模。
type detailJSON struct {
	SeriesID     string   `json:"series_id"`
	SeriesName   string   `json:"series_name"`
	SeriesCover  string   `json:"series_cover"`
	SeriesIntro  string   `json:"series_intro"`
	EpisodeCount int      `json:"episode_cnt"`
	VidList      []string `json:"vid_list"`
}

// Fetch 抓取官网游客态详情 SSR 并解析。seriesID 用于请求串与 Referer；若 SSR
// 里的 series_id 与之不同（多季/重定向场景）不强制失败，仍以 SSR 内嵌值为准。
func Fetch(ctx context.Context, seriesID string) (*model.Series, []model.Episode, error) {
	u := endpoint + "?series_id=" + url.QueryEscape(seriesID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Referer", siteBase+"/")
	req.Header.Set("Accept", "text/html,application/xhtml+xml")

	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil, fmt.Errorf("webdetail: HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, nil, err
	}
	return ParseDetail(raw)
}

// ParseDetail 从 SSR 原文中定位 "seriesDetail": 后的平衡 JSON 对象并解析。
//
// 解析要点：
//   - 不能用正则截到第一个 '}'：seriesDetail 含 series_episode_info 等嵌套
//     对象和 vid_list 数组，必须按括号配平（且跳过字符串内的引号与转义）。
//   - 容忍 \\u002F 等 JSON 转义（json.Unmarshal 原生支持）与 HTML 实体
//     （&quot; / &amp;，先按原文找，找不到再 html.UnescapeString）。
//   - vid 原样保留：实网 vid 是 v1_ 前缀串（旧样本是纯数字），model.Episode.ID
//     是 string，webplay 取流只判非空，不做数字校验。
func ParseDetail(raw []byte) (*model.Series, []model.Episode, error) {
	const key = `"seriesDetail":`

	idx := bytes.Index(raw, []byte(key))
	objRaw := raw
	if idx < 0 {
		// 兼容 key 被 HTML 实体转义的情形（&quot;seriesDetail&quot;:）。
		unescaped := []byte(html.UnescapeString(string(raw)))
		idx = bytes.Index(unescaped, []byte(key))
		if idx < 0 {
			return nil, nil, ErrWebDetailNoData
		}
		objRaw = unescaped
	}

	rest := bytes.TrimSpace(objRaw[idx+len(key):])
	if len(rest) == 0 || rest[0] != '{' {
		return nil, nil, fmt.Errorf("%w: expected object after seriesDetail", ErrWebDetailInvalid)
	}
	end := balancedObjectEnd(rest)
	if end < 0 {
		return nil, nil, fmt.Errorf("%w: unbalanced seriesDetail object", ErrWebDetailInvalid)
	}
	obj := rest[:end]

	var d detailJSON
	if err := json.Unmarshal(obj, &d); err != nil {
		// 原文里若带 &amp; / &#x...; 这类实体，反转义后再解一次。
		if e2 := json.Unmarshal([]byte(html.UnescapeString(string(obj))), &d); e2 != nil {
			return nil, nil, fmt.Errorf("%w: %v", ErrWebDetailInvalid, err)
		}
	}
	if len(d.VidList) == 0 {
		return nil, nil, ErrWebDetailNoVids
	}
	if d.SeriesID == "" {
		return nil, nil, fmt.Errorf("%w: series_id missing", ErrWebDetailInvalid)
	}

	series := &model.Series{SeriesSummary: model.SeriesSummary{
		ID:           d.SeriesID,
		Title:        d.SeriesName,
		Description:  d.SeriesIntro,
		CoverURL:     d.SeriesCover,
		EpisodeCount: d.EpisodeCount,
	}}
	episodes := make([]model.Episode, 0, len(d.VidList))
	n := 0
	for _, vid := range d.VidList {
		if vid == "" {
			continue
		}
		n++
		// Playable 必须为 true：Dart 侧 Episode.fromJson 直接读 JSON 的
		// playable 字段（无 omitempty），false 会让选集格变锁头且 onTap=null
		// （detail_screen.dart / episode_grid.dart / player_screen.dart），
		// 降级分集将完全无法点击播放，违背可播契约。SSR 只给游客可见集，
		// 这些 vid 已实测可播放，等价于主源 !DisablePlay=true。
		// Title 对齐主源 parse.go 的「第N集」口径，Dart 否则只显示裸序号。
		episodes = append(episodes, model.Episode{
			ID:       vid,
			SeriesID: d.SeriesID,
			Number:   n,
			Title:    fmt.Sprintf("第%d集", n),
			Playable: true,
		})
	}
	if len(episodes) == 0 {
		return nil, nil, ErrWebDetailNoVids
	}
	return series, episodes, nil
}

// balancedObjectEnd 返回 b 中从 '{' 起与之配对的 '}' 之后的下标（即对象切片
// 的右边界）；跳过字符串内的引号与反斜杠转义，避免嵌套结构被提前截断。
func balancedObjectEnd(b []byte) int {
	depth := 0
	inStr := false
	esc := false
	for i, ch := range b {
		if inStr {
			if esc {
				esc = false
			} else if ch == '\\' {
				esc = true
			} else if ch == '"' {
				inStr = false
			}
			continue
		}
		switch ch {
		case '"':
			inStr = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return -1
}
