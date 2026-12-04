package webdetail

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return b
}

// 12-04 实网样本：vid_list 是 5 个 v1_ 前缀 vid，series_cover 带 \u002F 转义。
func TestParseDetailLiveV1Vids(t *testing.T) {
	s, eps, err := ParseDetail(readFixture(t, "detail_live.html"))
	if err != nil {
		t.Fatalf("ParseDetail live: %v", err)
	}
	if s.ID != "7678638019280112702" || s.Title != "末日宿舍求生：从刷广告开始变强" {
		t.Fatalf("series id/title = %q / %q", s.ID, s.Title)
	}
	if s.EpisodeCount != 78 {
		t.Fatalf("episode_cnt = %d, want 78", s.EpisodeCount)
	}
	if !strings.HasPrefix(s.CoverURL, "https://p3-novel.byteimg.com/") {
		t.Fatalf("CoverURL 应已解开 \\u002F: %q", s.CoverURL)
	}
	if s.Description == "" {
		t.Fatal("series_intro 不应为空")
	}
	if len(eps) != 5 {
		t.Fatalf("可见分集数 = %d, want 5", len(eps))
	}
	want := []string{
		"v1_wG70X8mMZeeZg3SPG_ySA_FNfT8",
		"v1_xHN3jSNgfU9hgVtBHJYo2V5oIG0",
		"v1_cneTsJWUQXzuJJ8B5S4oZZbs2Kc",
		"v1_pZXA74RcSRxKzCabx0zTx5-zwVc",
		"v1_h_DIRE-evshuMlhodARYp8aRL6M",
	}
	for i, e := range eps {
		if e.ID != want[i] || e.Number != i+1 || e.SeriesID != s.ID {
			t.Fatalf("ep[%d] = %+v, want id=%s number=%d", i, e, want[i], i+1)
		}
		// 降级分集必须可点可播（Dart 读 JSON.playable；false 会渲染成锁头且禁用点击）。
		if !e.Playable {
			t.Fatalf("ep[%d].Playable = false, 降级分集必须可播", i)
		}
		if e.Title == "" {
			t.Fatalf("ep[%d].Title 不应为空", i)
		}
	}
	// 直接断言序列化形态：JSON 里必须带 "playable":true，Dart 据此决定能否点击。
	b, err := json.Marshal(eps)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte(`"playable":false`)) {
		t.Fatalf("序列化出现 playable:false，降级分集将不可点击: %s", b)
	}
}

// 11-17 静态样本：78 个纯数字 vid。解析器不能假设 vid 格式，两种都要认。
func TestParseDetailLegacyNumericVids(t *testing.T) {
	s, eps, err := ParseDetail(readFixture(t, "detail_legacy.html"))
	if err != nil {
		t.Fatalf("ParseDetail legacy: %v", err)
	}
	if s.EpisodeCount != 78 || len(eps) != 78 {
		t.Fatalf("episode_cnt=%d eps=%d, want 78/78", s.EpisodeCount, len(eps))
	}
	if eps[0].ID != "7678678025646394430" || eps[0].Number != 1 {
		t.Fatalf("ep[0] = %+v", eps[0])
	}
	if eps[77].ID != "7678678071574023230" || eps[77].Number != 78 {
		t.Fatalf("ep[77] = %+v", eps[77])
	}
}

// HTML 实体转义（&quot;）场景：key 与字符串都被实体化，先反转义再定位。
func TestParseDetailHTMLEscaped(t *testing.T) {
	raw := []byte(`_ROUTER_DATA = {&quot;loaderData&quot;:{&quot;detail_page&quot;:{&quot;seriesDetail&quot;:{&quot;series_id&quot;:&quot;9999&quot;,&quot;series_name&quot;:&quot;实体剧&quot;,&quot;episode_cnt&quot;:2,&quot;vid_list&quot;:[&quot;v1_a&quot;,&quot;v1_b&quot;]}}}};`)
	s, eps, err := ParseDetail(raw)
	if err != nil {
		t.Fatalf("ParseDetail html-escaped: %v", err)
	}
	if s.ID != "9999" || s.Title != "实体剧" {
		t.Fatalf("series = %+v", s.SeriesSummary)
	}
	if len(eps) != 2 || eps[1].ID != "v1_b" || eps[1].Number != 2 {
		t.Fatalf("eps = %+v", eps)
	}
}

func TestParseDetailErrors(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want error
	}{
		{"no seriesDetail", `_ROUTER_DATA = {"loaderData":{}}`, ErrWebDetailNoData},
		{"not object", `"seriesDetail": [1,2,3]`, ErrWebDetailInvalid},
		{"unbalanced", `{"seriesDetail":{"series_id":"1","vid_list":["v1_a"]`, ErrWebDetailInvalid},
		{"empty vids", `{"seriesDetail":{"series_id":"1","series_name":"x","episode_cnt":1,"vid_list":[]}}`, ErrWebDetailNoVids},
		{"missing vids", `{"seriesDetail":{"series_id":"1","series_name":"x"}}`, ErrWebDetailNoVids},
		{"missing series_id", `{"seriesDetail":{"series_name":"x","vid_list":["v1_a"]}}`, ErrWebDetailInvalid},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := ParseDetail([]byte(tc.raw))
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

// Fetch 走真实 HTTP 栈：验证 GET + series_id 查询串 + 桌面 UA + Referer。
func TestFetchRequestAndParse(t *testing.T) {
	fixture := readFixture(t, "detail_live.html")
	var gotUA, gotRef, gotID string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		gotRef = r.Header.Get("Referer")
		gotID = r.URL.Query().Get("series_id")
		w.Write(fixture)
	}))
	defer srv.Close()

	old := endpoint
	endpoint = srv.URL
	defer func() { endpoint = old }()

	s, eps, err := Fetch(context.Background(), "7678638019280112702")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if s.ID != "7678638019280112702" || len(eps) != 5 {
		t.Fatalf("series=%+v eps=%d", s.SeriesSummary, len(eps))
	}
	if !strings.Contains(gotUA, "Chrome/131") || !strings.Contains(gotUA, "Macintosh") {
		t.Fatalf("桌面 UA 不正确: %q", gotUA)
	}
	if gotRef != siteBase+"/" {
		t.Fatalf("Referer = %q", gotRef)
	}
	if gotID != "7678638019280112702" {
		t.Fatalf("series_id query = %q", gotID)
	}
}

func TestFetchHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	old := endpoint
	endpoint = srv.URL
	defer func() { endpoint = old }()

	if _, _, err := Fetch(context.Background(), "1234"); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("err = %v, want HTTP 403", err)
	}
}
