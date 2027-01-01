package protocol

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/beilunyang/openhongguo/sdk/model"
)

// 【本地补丁 P18】热搜 lynx_data 的对象形态。
//
// 夹具取自 2027-01-01 的 plan/v1 抓包（47KB），裁剪脱敏：去掉签名 CDN 参数
// （x-signature / lk3s）与会话、日志追踪 ID，每个榜单只留 1 行、话题只留 1 条；
// 字段名、类型与层级和抓包一致。响应共 3 个 cell：
//
//	cell0  搜索框        没有 lynx_data
//	cell1  图片 banner   lynx_data = **单个对象**的字符串化 JSON（show_type 486，picture_data）
//	cell2  猜你想搜 + 榜单  lynx_data = 字符串化数组（原有形态；483 行 + 624 榜单 cell）

// hotFixtureBannerCell 是 banner cell 的 lynx_data 对象本体：没有 video_data /
// cell_data / video_topic，只有 picture_data，对解析结果零贡献。
const hotFixtureBannerCell = `{"cell_id":7443653946096222270,"cell_id_str":"7443653946096222270","cell_name":"","show_type":486,"render_cell_type":1,"cell_operation_type":1,"use_recommend":false,"cell_abstract":"","category_tag_ids":null,"push_start_info":null,"more_button_position":null,"lynx_config":{"phone_height":{"hdefault":90,"medium":90,"large":90},"client_ab_key":["search_adapt_emoji_v527_config"]},"lynx_url":"sslocal://lynxview/?surl=https%3A%2F%2Freading.snssdk.com%2Freading_offline%2Fnrlynx%2Fsearch-spring-festival%2Ftemplate.js&prefix=reading_offline","picture_data":[{"activity_id":"annual_report_2026","material_id":"7724336599160340542","title":"[搜中间]26年报31-1全量","picture":"http://p6-novel.byteimg.com/origin/novel-static/74c7062e20b07be14bb4fd33d10d4d0d","url":"dragon8662://lynxview?activity_id=annual_report_2026&banner_material_id=7724336599160340542&banner_position=search_middle"}]}`

// hotFixtureListCells 是原有形态：猜你想搜 cell（video_data）与 624 cell
// （cell_data 里是热搜榜 video_data 与热点话题榜 video_topic）。
const hotFixtureListCells = `[{"cell_id":7379204038375505982,"cell_id_str":"7379204038375505982","cell_name":"猜你想搜","show_type":483,"next_offset":3,"session_id":"fixture-session","extra":null,"video_data":[{"series_id":"7432240966301404222","title":"长相思","episode_cnt":12,"content_type":1004,"vid":"fixture-vid","cover":"https://p3-reading-sign.fqnovelpic.com/novel-pic/9111ce06696141b143a38778c837e622~tplv-81nmtwyey9-superreso-aifit:400:0.heic?x-expires=1803956518","rec_text":"1689万热度","card_tips":null,"tag_info":null}]},{"cell_id":6976950893023330335,"cell_id_str":"6976950893023330335","cell_name":"","show_type":624,"cell_data":[{"cell_id":"fixture-board-0","cell_name":"热搜榜","show_type":388,"extra":{"type":"video_board"},"video_data":[{"series_id":"7722035945549089854","title":"河埠头定良缘，渔家夫妻闯新路","episode_cnt":96,"content_type":1004,"card_tips":"674万热搜值","rec_text":"4577万热度","tag_info":{"text":"新剧","bg_color":["#00AE83"],"dark_bg_color":["#00AE83"]},"cover":"https://p3-reading-sign.fqnovelpic.com/novel-pic/92f9029c1a18c4b2efe49b4072559bed~tplv-81nmtwyey9-superreso-aifit:400:0.heic?x-expires=1803956517"}]},{"cell_id":"fixture-board-1","cell_name":"热点话题榜","show_type":619,"extra":null,"video_topic":[{"topic_id":"7722820850967249443","title":"爱情剧天降强势追爱甜度超标","hg_topic_type":1,"url":"dragon8662://search?source=1&directQueryWord=%E7%88%B1%E6%83%85%E5%89%A7%E5%A4%A9%E9%99%8D%E5%BC%BA%E5%8A%BF%E8%BF%BD%E7%88%B1%E7%94%9C%E5%BA%A6%E8%B6%85%E6%A0%87","secondary_info_list":[{"content":"5.2万热度"}]}]}]}]`

// hotFixturePage 组装热搜页响应。bannerLynxData 是 cell1 的 lynx_data 原文
// （字符串化的 JSON，或内联 JSON）；传 nil 表示页面里没有 banner cell。
func hotFixturePage(bannerLynxData json.RawMessage) []byte {
	cells := []any{
		map[string]any{"cell_id": int64(7428567116611059774), "cell_id_str": "7428567116611059774", "cell_name": "", "show_type": 473},
	}
	if bannerLynxData != nil {
		cells = append(cells, map[string]any{
			"cell_id": int64(7443653946096222270), "cell_id_str": "7443653946096222270", "cell_name": "",
			"show_type": 486, "render_cell_type": 1,
			"picture_data": []any{map[string]any{
				"activity_id": "annual_report_2026", "material_id": "7724336599160340542",
				"title":   "[搜中间]26年报31-1全量",
				"picture": "http://p6-novel.byteimg.com/origin/novel-static/74c7062e20b07be14bb4fd33d10d4d0d",
			}},
			"lynx_data": bannerLynxData,
		})
	}
	cells = append(cells, map[string]any{
		"cell_id": 0, "cell_name": "", "show_type": 554, "lynx_data": hotFixtureListCells,
	})
	raw, err := json.Marshal(map[string]any{
		"message": "success", "data": cells, "log_id": "fixture-log-id", "code": 0,
	})
	if err != nil {
		panic(err)
	}
	return raw
}

// quoted 把一段 JSON 变成「字符串化的 JSON」，即线上 lynx_data 的真实写法。
func quoted(s string) json.RawMessage { return json.RawMessage(strconv.Quote(s)) }

func TestParseHotSearchObjectLynxData(t *testing.T) {
	// 新形态：banner cell 的 lynx_data 是字符串化的单个对象。修复前这里整页报
	// 「cannot unmarshal object into Go value of type []protocol.hotCell」。
	got, err := ParseHotSearch(hotFixturePage(quoted(hotFixtureBannerCell)))
	if err != nil {
		t.Fatalf("对象形态 lynx_data 应可解析: %v", err)
	}
	want := &model.HotSearch{
		Guesses: []model.HotItem{{
			Position: 1, SeriesID: "7432240966301404222", Title: "长相思",
			CoverURL:       "https://p3-reading-sign.fqnovelpic.com/novel-pic/9111ce06696141b143a38778c837e622~tplv-81nmtwyey9-superreso-aifit:400:0.heic?x-expires=1803956518",
			CoverExpiresAt: time.Unix(1803956518, 0),
			EpisodeCount:   12, ContentType: model.ContentMotionComic, Heat: "1689万热度",
		}},
		Boards: []model.HotBoard{
			{Name: "热搜榜", Items: []model.HotItem{{
				Position: 1, SeriesID: "7722035945549089854", Title: "河埠头定良缘，渔家夫妻闯新路",
				CoverURL:       "https://p3-reading-sign.fqnovelpic.com/novel-pic/92f9029c1a18c4b2efe49b4072559bed~tplv-81nmtwyey9-superreso-aifit:400:0.heic?x-expires=1803956517",
				CoverExpiresAt: time.Unix(1803956517, 0),
				EpisodeCount:   96, ContentType: model.ContentMotionComic,
				SearchScore: "674万热搜值", Heat: "4577万热度", Tag: "新剧",
			}}},
			{Name: "热点话题榜", Topics: []model.HotTopic{{
				ID: "7722820850967249443", Title: "爱情剧天降强势追爱甜度超标",
				Query: "爱情剧天降强势追爱甜度超标", Heat: "5.2万热度",
			}}},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("解析结果与预期不一致:\n got = %+v\nwant = %+v", got, want)
	}

	// 对象分支对结果零贡献：同一份 banner 内容以数组形态（原有写法）或内联 JSON
	// 下发，乃至整页没有 banner cell，解析结果都必须与上面一致。
	for name, page := range map[string][]byte{
		"array":  hotFixturePage(quoted("[" + hotFixtureBannerCell + "]")),
		"inline": hotFixturePage(json.RawMessage(hotFixtureBannerCell)),
		"none":   hotFixturePage(nil),
	} {
		alt, err := ParseHotSearch(page)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !reflect.DeepEqual(alt, got) {
			t.Fatalf("%s 形态的解析结果应与对象形态一致:\n got = %+v\n alt = %+v", name, got, alt)
		}
	}

	// 其它形态保持原错误路径：既不是数组也不是对象，整页照旧报 lynx_data 错误。
	for name, raw := range map[string]json.RawMessage{
		"number":  json.RawMessage(`42`),
		"boolean": json.RawMessage(`true`),
	} {
		if _, err := ParseHotSearch(hotFixturePage(raw)); err == nil || !strings.HasPrefix(err.Error(), "lynx_data:") {
			t.Fatalf("%s 形态应保持报错，实际: %v", name, err)
		}
	}
}
