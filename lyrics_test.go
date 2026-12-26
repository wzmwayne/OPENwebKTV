package main

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestParseYRC(t *testing.T) {
	yrc := "{\"t\":0,\"c\":[{\"tx\":\"作词: \"}]}\n[17518,1500](17518,300,0)Oh (17818,400,0)I (18218,800,0)believe\n[20000,500]\n"
	lines := parseYRC(yrc)
	if len(lines) != 1 {
		t.Fatalf("yrc lines = %d, want 1: %+v", len(lines), lines)
	}
	l := lines[0]
	if l.Start != 17518 || l.End != 19018 || l.Text != "Oh I believe" || len(l.Words) != 3 {
		t.Fatalf("bad yrc line: %+v", l)
	}
	if l.Words[0].T != 17518 || l.Words[0].D != 300 || l.Words[2].T != 18218 || l.Words[2].D != 800 {
		t.Fatalf("bad yrc words: %+v", l.Words)
	}
}

func TestParseNetEaseLRC(t *testing.T) {
	lrc := "{\"t\":0,\"c\":[{\"tx\":\"作词: \"}]}\n[00:00.00] 作词 : 林秋离\n[00:37.010] 风到这里就是粘\n[00:40.534] 粘住过客的思念\n[00:44.795]\n"
	lines := parseLRC(lrc)
	if len(lines) != 2 {
		t.Fatalf("lrc lines = %d, want 2: %+v", len(lines), lines)
	}
	if lines[0].Start != 37010 || lines[0].End != 40534 || lines[0].Text != "风到这里就是粘" {
		t.Fatalf("bad lrc line 0: %+v", lines[0])
	}
	if lines[1].Start != 40534 || lines[1].Text != "粘住过客的思念" {
		t.Fatalf("bad lrc line 1: %+v", lines[1])
	}
}

func TestNeteaseQueryExtraction(t *testing.T) {
	song := &Song{
		Title:      "【Hi-Res无损音质】｜《发如雪》- 周杰伦 -‘你发如雪 纷飞了眼泪 我等待苍老了谁’",
		Artist:     "VV音乐局",
		DurationMs: 300000,
		Source:     "bilibili",
	}
	q, keywords := buildNeteaseQuery(song)
	if q.title != "发如雪" || q.artist != "周杰伦" {
		t.Fatalf("query meta = %+v", q)
	}
	foundKeyword := false
	for _, k := range keywords {
		if k == "发如雪 周杰伦" {
			foundKeyword = true
		}
	}
	if !foundKeyword {
		t.Fatalf("keywords missing title+artist: %v", keywords)
	}
	q2, keywords2 := buildNeteaseQuery(&Song{Title: "孤勇者 陈奕迅", Artist: "某UP", DurationMs: 250000, Source: "bilibili"})
	if q2.title == "" || len(keywords2) == 0 {
		t.Fatalf("plain title query failed: %+v %v", q2, keywords2)
	}
}

func TestNeRankSongs(t *testing.T) {
	q := neQueryMeta{
		rawTitle: "【Hi-Res无损音质】｜《发如雪》- 周杰伦 -‘你发如雪’",
		title:    "发如雪",
		artist:   "周杰伦",
	}
	songs := []neSong{
		{ID: 1, Name: "发如雪", Ar: []neArtist{{Name: "Choiyl"}}, Dt: 240048},
		{ID: 2, Name: "发如雪 (钢琴版)", Ar: []neArtist{{Name: "贵族音乐"}}, Dt: 225414},
		{ID: 3, Name: "发如雪", Ar: []neArtist{{Name: "周杰伦"}}, Dt: 239000},
	}
	ranked := neRankSongs(songs, q, 240000)
	if len(ranked) == 0 || ranked[0].song.ID != 3 {
		t.Fatalf("ranked = %+v, want original Jay Chou first", ranked)
	}

	// 无书名号：候选歌名出现在 B 站标题中，艺人也在标题里时优先
	q2 := neQueryMeta{rawTitle: "孤勇者 陈奕迅", title: "孤勇者陈奕迅"}
	songs2 := []neSong{
		{ID: 11, Name: "孤勇者", Ar: []neArtist{{Name: "某人"}}, Dt: 250000},
		{ID: 12, Name: "孤勇者 (Live)", Ar: []neArtist{{Name: "陈奕迅"}}, Dt: 250000},
		{ID: 13, Name: "孤勇者", Ar: []neArtist{{Name: "陈奕迅"}}, Dt: 250000},
	}
	ranked2 := neRankSongs(songs2, q2, 250000)
	if len(ranked2) == 0 || ranked2[0].song.ID != 13 {
		t.Fatalf("ranked2 = %+v, want Eason original", ranked2)
	}
}

type mockLyricProvider struct {
	calls  int
	tracks []LyricTrack
	err    error
}

func (m *mockLyricProvider) Name() string { return "mock" }

func (m *mockLyricProvider) Fetch(ctx context.Context, song *Song) ([]LyricTrack, error) {
	m.calls++
	if m.err != nil {
		return nil, m.err
	}
	return cloneLyricTracks(m.tracks), nil
}

func TestLyricCacheByBVID(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1000, 0)
	p := &mockLyricProvider{tracks: []LyricTrack{{
		ID: "netease-yrc", Source: "网易云音乐 · 逐字", Kind: "word",
		Lines: []LyricLine{{Start: 1000, End: 2000, Text: "测试", Words: []Word{{T: 1000, D: 1000, Text: "测试"}}}},
	}}}
	s := &cachedLyricSource{dir: dir, providers: []lyricProvider{p}, now: func() time.Time { return now }}
	song := &Song{ID: "BV1cacheTest", Title: "测试歌", Artist: "UP", DurationMs: 2000, Source: "bilibili"}
	got, err := s.FetchLyrics(context.Background(), song)
	if err != nil || len(got) != 1 || got[0].ID != "netease-yrc" {
		t.Fatalf("first fetch = %+v err=%v", got, err)
	}
	path := lyricCachePath(dir, lyricCacheKey(song))
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("cache file not created at %s: %v", path, err)
	}
	b, _ := os.ReadFile(path)
	var c lyricCacheFile
	if err := json.Unmarshal(b, &c); err != nil || c.BVID != song.ID || len(c.Tracks) != 1 || c.Version != lyricCacheVersion {
		t.Fatalf("bad cache file: %+v err=%v", c, err)
	}
	if _, err := s.FetchLyrics(context.Background(), song); err != nil {
		t.Fatal(err)
	}
	if p.calls != 1 {
		t.Fatalf("cache hit should not re-fetch, calls=%d", p.calls)
	}
	now = now.Add(lyricCacheFoundTTL + time.Hour)
	if _, err := s.FetchLyrics(context.Background(), song); err != nil {
		t.Fatal(err)
	}
	if p.calls != 2 {
		t.Fatalf("expired cache should re-fetch, calls=%d", p.calls)
	}
}

func TestNeteaseCreditFilter(t *testing.T) {
	if !isNeteaseCreditLine("词版权管理方：北京梦织音传媒有限公司") {
		t.Fatal("credit line with 版权 should be filtered")
	}
	if !isNeteaseCreditLine("作词 : 卡夫") {
		t.Fatal("作词 line should be filtered")
	}
	if isNeteaseCreditLine("风到这里就是粘") {
		t.Fatal("normal lyric should not be filtered")
	}
}

func TestExtractQuotedNames(t *testing.T) {
	raw := "【4K】《发如雪》- 周杰伦 <晴雅集> 「晴天」 『七里香』 “稻香” ‘夜曲’ \"黑色幽默\" '以父之名'"
	names := extractQuotedNames(raw)
	joined := strings.Join(names, "|")
	for _, want := range []string{"发如雪", "晴雅集", "晴天", "七里香", "稻香", "夜曲", "黑色幽默", "以父之名"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("quoted names missing %q: %v", want, names)
		}
	}
	if strings.Contains(joined, "4K") {
		t.Fatalf("bracket prefix not extracted: %v", names)
	}
}

func TestParseAMLLTTML(t *testing.T) {
	ttml := "<tt xmlns=\"http://www.w3.org/ns/ttml\"><body><div>" +
		"<p begin=\"00:10.000\" end=\"00:14.000\"><span begin=\"00:10.000\" end=\"00:11.000\">孤</span><span begin=\"00:11.000\" end=\"00:12.000\">勇</span><span begin=\"00:12.000\" end=\"00:14.000\">者</span></p>" +
		"<p begin=\"00:10.000\" end=\"00:14.000\" ttm:role=\"x-translation\" xmlns:ttm=\"http://www.w3.org/ns/ttml#metadata\"><span begin=\"00:10.000\" end=\"00:14.000\">Translation</span></p>" +
		"</div></body></tt>"
	lines := parseAMLLTTML([]byte(ttml))
	if len(lines) != 1 {
		t.Fatalf("amll lines = %d, want 1: %+v", len(lines), lines)
	}
	if lines[0].Text != "孤勇者" || len(lines[0].Words) != 3 || lines[0].Start != 10000 || lines[0].End != 14000 {
		t.Fatalf("bad amll line: %+v", lines[0])
	}
}

func TestParseKRC(t *testing.T) {
	krc := "[ar:陈奕迅]\n[17518,4956]<0,285,0>Oh <285,407,0>I <692,1542,0>believe\n"
	lines := parseKRC(krc)
	if len(lines) != 1 {
		t.Fatalf("krc lines = %d, want 1: %+v", len(lines), lines)
	}
	if lines[0].Start != 17518 || lines[0].Text != "Oh I believe" || len(lines[0].Words) != 3 || lines[0].Words[1].T != 17803 || lines[0].Words[1].D != 407 {
		t.Fatalf("bad krc line: %+v", lines[0])
	}
}

func TestNeRankFallbackSongs(t *testing.T) {
	q := neQueryMeta{rawTitle: "发如雪", title: "发如雪", artist: "周杰伦"}
	songs := []neSong{
		{ID: 1, Name: "发如雪", Ar: []neArtist{{Name: "周杰伦"}}, Dt: 240000},
		{ID: 2, Name: "发如雪 (钢琴版)", Ar: []neArtist{{Name: "贵族音乐"}}, Dt: 225000},
	}
	ranked := neRankFallbackSongs(songs, q, 240000)
	if len(ranked) != 2 || ranked[0].song.ID != 1 || ranked[0].variantRank != 0 || ranked[1].variantRank != 1 {
		t.Fatalf("fallback ranking wrong: %+v", ranked)
	}
}

func TestLyricCacheKeyIncludesPage(t *testing.T) {
	s := &Song{ID: "BV1key", Page: 1}
	if got := lyricCacheKey(s); got != "BV1key-p1" {
		t.Fatalf("cache key = %q", got)
	}
	s.Page = 3
	if got := lyricCacheKey(s); got != "BV1key-p3" {
		t.Fatalf("cache key = %q", got)
	}
}

func TestLyricQuerySetAllSources(t *testing.T) {
	song := &Song{
		Title:       "【Hi-Res无损音质】｜《发如雪》- 周杰伦 -‘你发如雪 纷飞了眼泪’",
		Artist:      "VV音乐局",
		DurationMs:  300000,
		Source:      "bilibili",
		SearchQuery: "发如雪 现场",
		Page:        1,
		Pages:       []MVPage{{Page: 1, Part: "P1 发如雪 周杰伦"}},
	}
	qs := buildLyricQuerySet(song)
	kinds := map[string]bool{}
	texts := map[string]bool{}
	for _, q := range qs.Queries {
		kinds[q.Kind] = true
		texts[q.Text] = true
	}
	for _, k := range []string{"title", "title_extracted", "search_query", "page_part"} {
		if !kinds[k] {
			t.Fatalf("query set missing kind %s: %+v", k, qs.Queries)
		}
	}
	for _, want := range []string{
		sanitizeDisplayText(song.Title),
		"发如雪 周杰伦",
		"发如雪 现场",
		"P1 发如雪 周杰伦",
	} {
		if !texts[want] {
			t.Fatalf("query set missing %q: %+v", want, qs.Queries)
		}
	}
}
