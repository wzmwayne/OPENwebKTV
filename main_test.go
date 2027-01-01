package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testConfig(t *testing.T) Config {
	t.Helper()
	return Config{
		Addr:         ":0",
		PublicURL:    "http://127.0.0.1:8080",
		DataDir:      t.TempDir(),
		FFmpeg:       "ffmpeg",
		FFprobe:      "ffprobe",
		AssFont:      "Noto Sans CJK SC",
		Width:        1280,
		Height:       720,
		FPS:          30,
		IntroMs:      2000,
		MVSource:     "bilibili",
		LyricSource:  "none",
		SearchSource: "bilibili",
	}
}

func TestRankLyricsOrder(t *testing.T) {
	cat := newTestCatalog()
	s := cat.Get("test-01")
	if s == nil {
		t.Fatal("test-01 missing")
	}
	ranked := rankLyrics(s)
	if len(ranked) != 3 {
		t.Fatalf("want 3 tracks, got %d", len(ranked))
	}
	got := []string{ranked[0].Track.ID, ranked[1].Track.ID, ranked[2].Track.ID}
	want := []string{"src-a-word", "src-c-word", "src-b-line"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("rank order = %v, want %v", got, want)
		}
	}
	if !ranked[0].HasWord || ranked[0].DiffMs != 0 {
		t.Fatalf("auto best should be word-level diff 0, got %+v", ranked[0])
	}
	if ranked[1].DiffMs != 3000 {
		t.Fatalf("shifted word track diff = %d, want 3000", ranked[1].DiffMs)
	}
}

func TestAlignAndSelect(t *testing.T) {
	cat := newTestCatalog()
	s := cat.Get("test-01")
	tr, _, auto := resolveTrack(s, "")
	if auto != true || tr.ID != "src-a-word" {
		t.Fatalf("auto resolve got %v auto=%v", tr, auto)
	}
	trC, _, auto := resolveTrack(s, "src-c-word")
	if auto || trC.ID != "src-c-word" {
		t.Fatalf("explicit resolve got %v auto=%v", trC, auto)
	}
	aligned := trC.AlignedLines()
	if aligned[0].Start != trC.Lines[0].Start+trC.OffsetMs {
		t.Fatalf("aligned start mismatch: %d vs %d", aligned[0].Start, trC.Lines[0].Start+trC.OffsetMs)
	}
	if aligned[0].Words[0].T != trC.Lines[0].Words[0].T+trC.OffsetMs {
		t.Fatalf("aligned word shift mismatch")
	}
	// invalid setting falls back to auto
	trBad, _, auto := resolveTrack(s, "does-not-exist")
	if !auto || trBad.ID != "src-a-word" {
		t.Fatalf("invalid selection should fallback auto, got %v auto=%v", trBad, auto)
	}
}

func TestBuildASS(t *testing.T) {
	cat := newTestCatalog()
	s := cat.Get("test-01")
	tr := s.Track("src-a-word")
	ass := buildASS(tr, 0, s.DurationMs, 1280, 720, "Noto Sans CJK SC")
	if !strings.Contains(ass, "PlayResX: 1280") || !strings.Contains(ass, "Dialogue:") {
		t.Fatalf("ass header/dialogue missing")
	}
	if !strings.Contains(ass, "Style: Next") || !strings.Contains(ass, "\\an1\\pos(") || !strings.Contains(ass, "\\an3\\pos(") {
		t.Fatalf("left-right layout markers missing")
	}
	if !strings.Contains(ass, "{\\kf") || !strings.Contains(ass, "0:00:00.00") {
		t.Fatalf("karaoke tags or first lyric timing missing: %s", ass[:200])
	}
	if strings.Contains(ass, "预备唱") {
		t.Fatalf("pre-sing line should be removed")
	}
	trC := s.Track("src-c-word")
	assC := buildASS(trC, 0, s.DurationMs, 1280, 720, "")
	if !strings.Contains(assC, "0:00:01.20") {
		t.Fatalf("offset track should start at 1.20s")
	}
	lineOnly := buildASS(s.Track("src-b-line"), 0, s.DurationMs, 1280, 720, "")
	if strings.Contains(lineOnly, "{\\kf") {
		t.Fatalf("line-level track should not have karaoke tags")
	}
}

func TestSegmentText(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"星光洒落在这片海面", []string{"星光", "洒落", "在", "这片", "海面"}},
		{"风把心事吹成了涟漪", []string{"风", "把", "心事", "吹成", "了", "涟漪"}},
		{"每一颗星都在为你闪烁", []string{"每一", "颗", "星", "都", "在", "为", "你", "闪烁"}},
		{"把好心情写成一首歌", []string{"把", "好心情", "写成", "一首歌"}},
		{"等一班迟到的末班车", []string{"等", "一班", "迟到", "的", "末班车"}},
	}
	for _, c := range cases {
		got := SegmentText(c.in)
		if len(got) != len(c.want) {
			t.Fatalf("SegmentText(%q) = %v, want %v", c.in, got, c.want)
		}
		for i := range c.want {
			if got[i] != c.want[i] {
				t.Fatalf("SegmentText(%q) = %v, want %v", c.in, got, c.want)
			}
		}
		if strings.Join(got, "") != c.in {
			t.Fatalf("tokens do not reconstruct text for %q", c.in)
		}
	}
	mixed := "Hello, 我们 2026!"
	if strings.Join(SegmentText(mixed), "") != mixed {
		t.Fatalf("mixed text tokens should reconstruct input")
	}
}

func TestPresentLines(t *testing.T) {
	cat := newTestCatalog()
	s := cat.Get("test-01")
	tr := s.Track("src-a-word")
	lines := presentLines(tr)
	if len(lines) != len(tr.Lines) {
		t.Fatalf("presentLines len = %d, want %d", len(lines), len(tr.Lines))
	}
	if strings.Contains(lines[0].Text, "预备唱") {
		t.Fatalf("pre-sing line should be removed: %+v", lines[0])
	}
	if lines[0].Start != tr.Lines[0].Start {
		t.Fatalf("first lyric start = %d, want %d", lines[0].Start, tr.Lines[0].Start)
	}
}

func TestLyricWordsUseSegmentation(t *testing.T) {
	cat := newTestCatalog()
	s := cat.Get("test-01")
	tr := s.Track("src-a-word")
	line := tr.Lines[0]
	if len(line.Words) == 0 {
		t.Fatal("word track has no words")
	}
	var joined strings.Builder
	multi := false
	for _, w := range line.Words {
		joined.WriteString(w.Text)
		if len([]rune(w.Text)) > 1 {
			multi = true
		}
	}
	if !multi {
		t.Fatalf("words are still per-character: %+v", line.Words)
	}
	if joined.String() != line.Text {
		t.Fatalf("words %q do not reconstruct line %q", joined.String(), line.Text)
	}
}

func TestRelativeDataDirBecomesAbsolute(t *testing.T) {
	oldwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(oldwd)
	cat := newTestCatalog()
	m, err := NewMedia(Config{DataDir: "rel-data", PublicURL: "http://127.0.0.1:6780", FFmpeg: "ffmpeg", FFprobe: "ffprobe", Width: 1280, Height: 720, FPS: 30, IntroMs: 2000}, cat, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(m.tmpDir) || !filepath.IsAbs(m.mvDir) || !filepath.IsAbs(m.qrPath) {
		t.Fatalf("media paths should be absolute: tmp=%q mv=%q qr=%q", m.tmpDir, m.mvDir, m.qrPath)
	}
}

func TestComposeContext(t *testing.T) {
	cfg := testConfig(t)
	core, err := NewCore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	registerTestSongs(core)
	core.mu.Lock()
	core.playlist = []string{"test-01", "test-02", "test-03"}
	c0 := core.composeContextAtLocked(0)
	c1 := core.composeContextAtLocked(1)
	c2 := core.composeContextAtLocked(2)
	core.mu.Unlock()
	if len(c0.List) != 3 || c0.List[0] != "星海漫游" || c0.List[1] != "夏夜微风" || c0.Next != "夏夜微风" {
		t.Fatalf("context 0 bad: %+v", c0)
	}
	if len(c1.List) != 2 || c1.List[0] != "夏夜微风" || c1.Next != "霓虹街角" {
		t.Fatalf("context 1 bad: %+v", c1)
	}
	if c2.Next != "" || len(c2.List) != 1 {
		t.Fatalf("context 2 bad: %+v", c2)
	}
	if c0.Key == c1.Key {
		t.Fatalf("different positions should have different context keys: %q", c0.Key)
	}
}

func TestControllerIdentityPersistence(t *testing.T) {
	cfg := testConfig(t)
	core, err := NewCore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	registerTestSongs(core)
	tok1, id1, isNew := core.AssignController("")
	if !isNew || tok1 == "" || id1 != 1 {
		t.Fatalf("first controller = %q %d new=%v", tok1, id1, isNew)
	}
	tokAgain, idAgain, isNew2 := core.AssignController(tok1)
	if isNew2 || tokAgain != tok1 || idAgain != id1 {
		t.Fatalf("same cookie should keep identity")
	}
	tok2, id2, isNew3 := core.AssignController("")
	if !isNew3 || tok2 == tok1 || id2 != 2 {
		t.Fatalf("second controller = %q %d new=%v", tok2, id2, isNew3)
	}
	// reload from disk
	core2, err := NewCore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	_, idReload, isNewReload := core2.AssignController(tok2)
	if isNewReload || idReload != 2 {
		t.Fatalf("identity not persisted: id=%d new=%v", idReload, isNewReload)
	}
	_, idNew, _ := core2.AssignController("")
	if idNew != 3 {
		t.Fatalf("next controller id = %d, want 3", idNew)
	}
}

func TestSearchPinsHistory(t *testing.T) {
	cfg := testConfig(t)
	core, err := NewCore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	registerTestSongs(core)
	core.mu.Lock()
	core.markHistoryLocked("test-02")
	core.markHistoryLocked("test-04")
	res := core.mergePinnedResultsLocked("", core.cat.Search(""))
	core.mu.Unlock()
	// 没有本地成片缓存时，历史不应显示为“点过”
	for _, r := range res {
		if r.Pinned {
			t.Fatalf("history without composed cache must not be pinned: %+v", r)
		}
	}
	// 只有真实存在本地成片缓存才显示“点过”
	for _, id := range []string{"test-02", "test-04"} {
		p := filepath.Join(core.media.finalDir, id+".mp4")
		if err := os.WriteFile(p, []byte("fake"), 0o644); err != nil {
			t.Fatal(err)
		}
		core.media.mu.Lock()
		core.media.final[id] = &FinalState{SongID: id, Status: "ready", Path: p}
		core.media.mu.Unlock()
	}
	core.mu.Lock()
	res = core.mergePinnedResultsLocked("", core.cat.Search(""))
	core.mu.Unlock()
	if len(res) < 2 {
		t.Fatalf("search results too short")
	}
	if !res[0].Pinned || res[0].ID != "test-04" || !res[1].Pinned || res[1].ID != "test-02" {
		t.Fatalf("history pin order wrong: %+v %+v", res[0], res[1])
	}
	for _, r := range res[2:] {
		if r.Pinned {
			t.Fatalf("unexpected pinned result: %+v", r)
		}
	}
}

func TestBiliSearchParseAndSelection(t *testing.T) {
	body := `{"code":0,"message":"OK","data":{"numResults":2,"result":[
		{"type":"video","bvid":"BV1xx411c7mD","title":"【测试】<em class=\"keyword\">周杰伦</em> &amp; 现场","author":"UP主","duration":"04:03","pic":"//i0.hdslb.com/a.jpg"},
		{"type":"video","bvid":"","title":"skip","author":"x","duration":"1:00"}
	]}}`
	res, err := parseBiliSearch([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 {
		t.Fatalf("result count = %d, want 1", len(res))
	}
	r := res[0]
	if r.ID != "BV1xx411c7mD" || r.Title != "【测试】周杰伦 & 现场" || r.Source != "bilibili" {
		t.Fatalf("bad parsed result: %+v", r)
	}
	if r.DurationMs != 243000 {
		t.Fatalf("duration = %d, want 243000", r.DurationMs)
	}
	if r.Cover != "https://i0.hdslb.com/a.jpg" {
		t.Fatalf("cover = %q", r.Cover)
	}
	if got := parseBiliDuration([]byte(`"1:02:03"`)); got != 3723000 {
		t.Fatalf("clock duration = %d", got)
	}
	if got := parseBiliDuration([]byte(`123`)); got != 123000 {
		t.Fatalf("numeric duration = %d", got)
	}
}

func TestChooseBiliVideo720AVC(t *testing.T) {
	mk := func(h, codecid int, codecs string, bw int64) biliStream {
		return biliStream{Height: h, Codecid: codecid, Codecs: codecs, Bandwidth: bw, BaseURL: "https://example.invalid/v.m4s"}
	}
	videos := []biliStream{
		mk(1080, 7, "avc1.640032", 5000000),
		mk(720, 12, "hev1.1.6.L120.90", 1500000),
		mk(720, 7, "avc1.640028", 1200000),
		mk(480, 7, "avc1.64001F", 800000),
	}
	v, ok := chooseVideoStream(videos)
	if !ok {
		t.Fatal("no stream chosen")
	}
	if v.Height != 720 || v.Codecid != 7 {
		t.Fatalf("chosen stream = %+v, want 720p AVC", v)
	}
	if _, ok := chooseVideoStream([]biliStream{mk(1080, 7, "avc1", 1)}); ok {
		t.Fatal("should not choose stream above 720p")
	}
}

func TestNoLyricsSentinel(t *testing.T) {
	cfg := testConfig(t)
	core, err := NewCore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	registerTestSongs(core)
	realSong := &Song{ID: "BV1test", Title: "real", Artist: "up", DurationMs: 10000, Source: "bilibili"}
	core.cat.RegisterSong(realSong)
	core.mu.Lock()
	gotReal := core.desiredTrackIDLocked(core.cat.Get("BV1test"))
	gotTest := core.desiredTrackIDLocked(core.cat.Get("test-01"))
	core.mu.Unlock()
	if gotReal != noLyricsTrackID {
		t.Fatalf("real song with no lyrics desired track = %q, want %q", gotReal, noLyricsTrackID)
	}
	if gotTest == "" || gotTest == noLyricsTrackID {
		t.Fatalf("test song should resolve a real lyric track, got %q", gotTest)
	}
}

func TestSanitizeDisplayTextAndFit(t *testing.T) {
	got := sanitizeDisplayText("【𝐇𝐢-𝐑𝐞𝐬无损】🎵 测试")
	if got != "【Hi-Res无损】 测试" {
		t.Fatalf("sanitize = %q", got)
	}
	long := "这是一个非常非常非常非常非常非常长的标题需要截断"
	fit := fitDisplayText(long, 200, 40)
	if !strings.HasSuffix(fit, "…") || len([]rune(fit)) >= len([]rune(long)) {
		t.Fatalf("fit = %q, want truncated with ellipsis", fit)
	}
	if fitDisplayText("短标题", 400, 40) != "短标题" {
		t.Fatal("short title should not be truncated")
	}
}

func TestManualLyricOffset(t *testing.T) {
	cfg := testConfig(t)
	core, err := NewCore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	registerTestSongs(core)
	ctl := &Ctl{ID: 1}
	core.mu.Lock()
	defer core.mu.Unlock()
	core.handleSetLyricOffsetLocked(ctl, "test-01", "src-b-line", 500)
	tr := core.cat.Get("test-01").Track("src-b-line")
	if tr.OffsetMs != 500 || core.lyricOffsets["test-01"]["src-b-line"] != 500 {
		t.Fatalf("offset +0.5s not applied: offset=%d map=%v", tr.OffsetMs, core.lyricOffsets)
	}
	core.handleSetLyricOffsetLocked(ctl, "test-01", "src-b-line", 30000)
	if tr.OffsetMs != 20000 {
		t.Fatalf("offset should clamp to +20s, got %d", tr.OffsetMs)
	}
	core.handleSetLyricOffsetLocked(ctl, "test-01", "src-b-line", -30000)
	if tr.OffsetMs != -20000 {
		t.Fatalf("offset should clamp to -20s, got %d", tr.OffsetMs)
	}
	core.handleSetLyricOffsetLocked(ctl, "test-01", "src-b-line", 0)
	if tr.OffsetMs != 0 {
		t.Fatalf("offset should return to 0, got %d", tr.OffsetMs)
	}
	if _, ok := core.lyricOffsets["test-01"]; ok {
		t.Fatalf("zero offsets should be cleaned: %v", core.lyricOffsets)
	}
}

func TestBiliChoosePage(t *testing.T) {
	view := &biliView{CID: 1, Pages: []biliPage{
		{CID: 10, Page: 1, Part: "原版", Duration: 198},
		{CID: 20, Page: 2, Part: "Acoustic", Duration: 196},
	}}
	cases := []struct {
		want int
		cid  int64
	}{{1, 10}, {2, 20}, {0, 10}, {9, 10}}
	for _, c := range cases {
		if got := chooseBiliPageCID(view, c.want); got != c.cid {
			t.Fatalf("chooseBiliPageCID(%d) = %d, want %d", c.want, got, c.cid)
		}
	}
}

func TestCorePageSwitch(t *testing.T) {
	cfg := testConfig(t)
	cat := newTestCatalog()
	song := cat.Get("test-01")
	song.DurationMs = 3251000
	ctl := &Ctl{ID: 1, State: CtlState{Tab: "search", Results: []SearchResult{{ID: song.ID, DurationMs: 3251000}}}, conns: map[*wsClient]struct{}{}}
	c := &Core{
		cfg: cfg, cat: cat, curIdx: -1,
		lyricSel: map[string]string{}, lyricOffsets: map[string]map[string]int64{},
		lyricState: map[string]string{}, lyricAt: map[string]time.Time{},
		songInfoState: map[string]string{}, songInfoAt: map[string]time.Time{},
		tokens: map[string]int{}, ctls: map[int]*Ctl{ctl.ID: ctl},
	}
	info := MVInfo{Pages: []MVPage{{Page: 1, Part: "原版", DurationMs: 198000}, {Page: 2, Part: "Acoustic", DurationMs: 196000}}}
	c.applySongInfoLocked(song, info)
	if song.Page != 1 || song.DurationMs != 198000 || len(song.Pages) != 2 {
		t.Fatalf("apply info failed: page=%d dur=%d pages=%d", song.Page, song.DurationMs, len(song.Pages))
	}
	if ctl.State.Results[0].DurationMs != 198000 {
		t.Fatalf("result duration not updated: %d", ctl.State.Results[0].DurationMs)
	}
	c.handleSelectPageLocked(ctl, song.ID, 2)
	if song.Page != 2 || song.DurationMs != 196000 || song.Lyrics != nil {
		t.Fatalf("select page failed: page=%d dur=%d lyrics=%d", song.Page, song.DurationMs, len(song.Lyrics))
	}
	if ctl.State.Results[0].DurationMs != 196000 {
		t.Fatalf("result duration not updated after page switch: %d", ctl.State.Results[0].DurationMs)
	}
}

type testLyricSource struct {
	calls       int
	invalidated string
	invPage     int
}

func (*testLyricSource) Name() string { return "test" }

func (s *testLyricSource) FetchLyrics(ctx context.Context, song *Song) ([]LyricTrack, error) {
	s.calls++
	return nil, nil
}

func (s *testLyricSource) InvalidateLyrics(bvid string, page int) error {
	s.invalidated = bvid
	s.invPage = page
	return nil
}

func TestAutoSelectionStickyAfterOffset(t *testing.T) {
	cfg := testConfig(t)
	core, err := NewCore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	registerTestSongs(core)
	core.mu.Lock()
	defer core.mu.Unlock()
	song := core.cat.Get("test-01")
	first := core.desiredTrackIDLocked(song)
	if first != "src-a-word" || core.autoLyricSel[song.ID] != first {
		t.Fatalf("initial auto = %q map=%q", first, core.autoLyricSel[song.ID])
	}
	// 把另一个来源调到时间差更好，固定后的最优也不能变化
	core.handleSetLyricOffsetLocked(&Ctl{ID: 1}, song.ID, "src-c-word", 3000)
	if got := core.desiredTrackIDLocked(song); got != first {
		t.Fatalf("auto changed after offset: %q -> %q", first, got)
	}
	// 显式选择后恢复自动，仍回到之前固定的最优
	core.lyricSel[song.ID] = "src-c-word"
	if got := core.desiredTrackIDLocked(song); got != "src-c-word" {
		t.Fatalf("explicit selection ignored: %q", got)
	}
	delete(core.lyricSel, song.ID)
	if got := core.desiredTrackIDLocked(song); got != first {
		t.Fatalf("auto decision not restored: %q", got)
	}
}

func TestRefreshLyricsClearsCardsAndCache(t *testing.T) {
	cfg := testConfig(t)
	core, err := NewCore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	registerTestSongs(core)
	src := &testLyricSource{}
	core.lyricSrc = src
	song := core.cat.Get("test-01")
	song.Pages = []MVPage{{Page: 1, Part: "test", DurationMs: song.DurationMs}}
	song.Page = 1
	ctl := &Ctl{ID: 1, State: CtlState{DetailSong: song.ID}, conns: map[*wsClient]struct{}{}}
	core.mu.Lock()
	core.autoLyricSel[song.ID] = "src-a-word"
	core.lyricOrder[song.ID] = []string{"src-a-word"}
	core.handleRefreshLyricsLocked(ctl, song.ID)
	if src.invalidated != song.ID || src.invPage != songPageNumber(song) {
		t.Fatalf("cache not invalidated: %q page %d", src.invalidated, src.invPage)
	}
	if song.Lyrics != nil {
		t.Fatalf("lyrics should be cleared immediately")
	}
	if _, ok := core.autoLyricSel[song.ID]; ok {
		t.Fatalf("auto selection should be reset on refresh")
	}
	if _, ok := core.lyricOrder[song.ID]; ok {
		t.Fatalf("lyric order should be reset on refresh")
	}
	det := core.detailViewLocked(ctl)
	if len(det.Options) != 0 || det.LyricStatus != "loading" {
		t.Fatalf("cards should be empty while refreshing: options=%d status=%q", len(det.Options), det.LyricStatus)
	}
	core.mu.Unlock()
}

func TestBuildASSKeepsLineInGap(t *testing.T) {
	tr := &LyricTrack{ID: "gap", Kind: "line", Lines: []LyricLine{
		{Start: 1000, End: 2000, Text: "第一句"},
		{Start: 3000, End: 4000, Text: "第二句"},
	}}
	ass := buildASS(tr, 0, 6000, 1280, 720, "")
	if !strings.Contains(ass, "0:00:01.00,0:00:02.00,Lyric") {
		t.Fatalf("active interval missing: %s", ass)
	}
	// 第一句唱完后（2s-3s 空隙）用暗色保持显示，不应为空
	if !strings.Contains(ass, "0:00:02.00,0:00:03.00,Next,,0,0,0,,{\\fs100\\an1\\pos(40,345)\\fad(80,80)}第一句") {
		t.Fatalf("gap hold line missing: %s", ass)
	}
	// 第二句唱完后保持到结尾
	if !strings.Contains(ass, "0:00:04.00,0:00:06.00,Next") {
		t.Fatalf("last line hold missing: %s", ass)
	}
}

func TestNoLyricsSelection(t *testing.T) {
	cfg := testConfig(t)
	core, err := NewCore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	registerTestSongs(core)
	song := core.cat.Get("test-01")
	song.Pages = []MVPage{{Page: 1, Part: "test", DurationMs: song.DurationMs}}
	song.Page = 1
	core.mu.Lock()
	defer core.mu.Unlock()
	core.lyricSel[song.ID] = noLyricsTrackID
	if got := core.desiredTrackIDLocked(song); got != noLyricsTrackID {
		t.Fatalf("no-lyrics desired = %q, want %q", got, noLyricsTrackID)
	}
	tr, _ := core.resolveTrackLocked(song)
	if tr != nil {
		t.Fatalf("no-lyrics should resolve nil track, got %+v", tr)
	}
	// 即使歌词仍在加载，选择无歌词后也应允许直接合成无歌词成片
	song.Lyrics = nil
	core.lyricState[song.ID] = "loading"
	if !core.prepareLyricsForComposeLocked(song) {
		t.Fatalf("no-lyrics selection should not wait for lyric loading")
	}
}

func TestLyricOrderFrozenAfterFirstSort(t *testing.T) {
	cfg := testConfig(t)
	core, err := NewCore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	registerTestSongs(core)
	song := core.cat.Get("test-01")
	core.mu.Lock()
	defer core.mu.Unlock()
	core.desiredTrackIDLocked(song)
	before := append([]string(nil), core.lyricOrder[song.ID]...)
	if len(before) == 0 {
		t.Fatal("order not captured")
	}
	// 让另一个来源在重新排序时胜出，验证卡片顺序不变
	song.Track("src-a-word").OffsetMs += 6000
	if got := rankLyrics(song)[0].Track.ID; got == before[0] {
		t.Fatalf("test setup: pure ranking did not change, got %q", got)
	}
	ranked := core.orderedRankedLocked(song)
	for i, r := range ranked {
		if r.Track.ID != before[i] || r.Rank != i+1 {
			t.Fatalf("order changed after offset: got %+v want %v", r, before)
		}
	}
}

func TestNoLyricsCardAtBottom(t *testing.T) {
	cfg := testConfig(t)
	core, err := NewCore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	registerTestSongs(core)
	song := core.cat.Get("test-01")
	song.Pages = []MVPage{{Page: 1, DurationMs: song.DurationMs}}
	song.Page = 1
	ctl := &Ctl{ID: 1, State: CtlState{DetailSong: song.ID}}
	core.mu.Lock()
	core.lyricSel[song.ID] = noLyricsTrackID
	det := core.detailViewLocked(ctl)
	core.mu.Unlock()
	if det == nil || len(det.Options) == 0 {
		t.Fatalf("detail options empty")
	}
	last := det.Options[len(det.Options)-1]
	if last.ID != noLyricsTrackID || last.Kind != "none" || !last.Selected {
		t.Fatalf("no-lyrics card should be last and selected: %+v", last)
	}
}

func TestPrepareDisplayShowsDownloadStage(t *testing.T) {
	song := &Song{ID: "test-raw", Title: "raw", DurationMs: 10000, Source: "bilibili",
		Lyrics: []LyricTrack{{ID: "t", Kind: "line", Lines: []LyricLine{{Start: 0, End: 1000, Text: "x"}}}}}
	m := &Media{raw: map[string]*RawState{song.ID: {SongID: song.ID, Status: "processing", Stage: "下载视频流", Progress: 50}}}
	c := &Core{media: m, lyricSel: map[string]string{}, lyricState: map[string]string{}}
	status, stage, progress := c.prepareDisplayLocked(song, FinalState{Status: "pending", Stage: "排队中"})
	if status != "processing" || stage != "元数据准备 · 下载视频流" || progress != 6 {
		t.Fatalf("download stage not shown: %q %q %d", status, stage, progress)
	}
	m.raw[song.ID] = &RawState{SongID: song.ID, Status: "ready", Stage: "完成", Progress: 100}
	status, stage, progress = c.prepareDisplayLocked(song, FinalState{Status: "pending", Stage: "排队中"})
	if status != "pending" || stage != "排队中" || progress != 0 {
		t.Fatalf("queued state should stay pending: %q %q %d", status, stage, progress)
	}
}

func TestCancelFinalIfComposing(t *testing.T) {
	cfg := testConfig(t)
	core, err := NewCore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	m := core.media
	id := "test-01"
	paths := []string{
		filepath.Join(m.finalDir, id+".mp4"),
		filepath.Join(m.finalDir, id+".json"),
		filepath.Join(m.compDir, id+".mp4"),
		filepath.Join(m.compDir, id+".json"),
		filepath.Join(m.introDir, id+".mp4"),
		filepath.Join(m.introDir, id+".json"),
	}
	for _, p := range paths {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	jobCtx, cancel := context.WithCancel(context.Background())
	m.mu.Lock()
	m.gen[id] = 7
	m.finalCancel[id] = finalCancelEntry{gen: 7, cancel: cancel}
	m.final[id] = &FinalState{SongID: id, Status: "processing", Gen: 7}
	m.comp[id] = &CompState{SongID: id, Path: paths[2]}
	m.intro[id] = &IntroState{SongID: id, Path: paths[4]}
	m.mu.Unlock()

	m.CancelFinalIfComposing(id)
	select {
	case <-jobCtx.Done():
	default:
		t.Fatal("composing job context should be cancelled")
	}
	m.mu.Lock()
	_, hasFinal := m.final[id]
	_, hasComp := m.comp[id]
	_, hasIntro := m.intro[id]
	_, hasCancel := m.finalCancel[id]
	m.mu.Unlock()
	if hasFinal || hasComp || hasIntro || hasCancel {
		t.Fatalf("states should be cleared: final=%v comp=%v intro=%v cancel=%v", hasFinal, hasComp, hasIntro, hasCancel)
	}
	for _, p := range paths {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("file should be removed: %s (%v)", p, err)
		}
	}
}

func TestVideoEncodeArgsDefaultModerate(t *testing.T) {
	cfg := testConfig(t)
	args := strings.Join(videoEncodeArgs("libx264", cfg), " ")
	if !strings.Contains(args, "-preset superfast") || !strings.Contains(args, "-crf 28") {
		t.Fatalf("unexpected software encoder args: %s", args)
	}
	if args := strings.Join(videoEncodeArgs("h264_nvenc", cfg), " "); !strings.Contains(args, "h264_nvenc") || !strings.Contains(args, "-maxrate 2M") {
		t.Fatalf("unexpected nvenc args: %s", args)
	}
	va := strings.Join(videoEncodeArgs("h264_vaapi", cfg), " ")
	if !strings.Contains(va, "h264_vaapi") || !strings.Contains(va, "-qp 28") {
		t.Fatalf("unexpected vaapi args: %s", va)
	}
	p := encoderProfileFor(encoderSelection{Kind: "h264_vaapi", Device: "/dev/dri/card0", Driver: "i965"}, cfg)
	if p.FilterTail != "format=nv12,hwupload" || !strings.Contains(strings.Join(p.DecodeInputArgs, " "), "-hwaccel vaapi") || !strings.Contains(strings.Join(p.SoftwareInputArgs, " "), "-vaapi_device /dev/dri/card0") {
		t.Fatalf("unexpected vaapi profile: %+v", p)
	}
}

func TestResolveToolPathPrefersLocalBin(t *testing.T) {
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ff := filepath.Join(binDir, "ffmpeg")
	if err := os.WriteFile(ff, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OWK_FFMPEG", "")
	if got := resolveToolPathFrom("OWK_FFMPEG", "ffmpeg", dir, ""); got != ff {
		t.Fatalf("local bin ffmpeg = %q, want %q", got, ff)
	}
	t.Setenv("OWK_FFMPEG", "/custom/ffmpeg")
	if got := resolveToolPathFrom("OWK_FFMPEG", "ffmpeg", dir, ""); got != "/custom/ffmpeg" {
		t.Fatalf("env ffmpeg = %q", got)
	}
	t.Setenv("OWK_FFMPEG", "")
	if got := resolveToolPathFrom("OWK_FFMPEG", "ffmpeg", t.TempDir(), ""); got != "ffmpeg" {
		t.Fatalf("fallback ffmpeg = %q", got)
	}
}

func TestStartupClearsPlaylist(t *testing.T) {
	cfg := testConfig(t)
	core1, err := NewCore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	registerTestSongs(core1)
	core1.mu.Lock()
	core1.playlist = []string{"test-01"}
	core1.saveLocked()
	core1.mu.Unlock()
	core2, err := NewCore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	core2.mu.Lock()
	defer core2.mu.Unlock()
	if len(core2.playlist) != 0 {
		t.Fatalf("playlist should be cleared on startup, got %v", core2.playlist)
	}
}

func TestLegalPageEmbedded(t *testing.T) {
	b, err := webFS.ReadFile("web/legal/index.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "github.com/wzmwayne/OPENwebKTV") {
		t.Fatalf("legal page missing source URL")
	}
}

func TestLegalAcceptancePerControllerAndPersist(t *testing.T) {
	cfg := testConfig(t)
	core1, err := NewCore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	core1.mu.Lock()
	core1.tokens["tokA"] = 1
	core1.tokens["tokB"] = 2
	ctlA := core1.ensureCtlLocked(1, "tokA")
	ctlB := core1.ensureCtlLocked(2, "tokB")
	core1.mu.Unlock()

	core1.HandleCtlMsg(ctlA, ctlMsg{Type: "set_tab", Tab: "control"})
	if ctlA.State.Tab != "search" {
		t.Fatalf("unaccepted controller should be blocked, tab=%q", ctlA.State.Tab)
	}
	core1.HandleCtlMsg(ctlA, ctlMsg{Type: "accept_legal"})
	core1.HandleCtlMsg(ctlA, ctlMsg{Type: "set_tab", Tab: "control"})
	if ctlA.State.Tab != "control" {
		t.Fatalf("accepted controller should be allowed, tab=%q", ctlA.State.Tab)
	}
	if ctlB.LegalAccepted {
		t.Fatal("acceptance must be per controller")
	}

	core2, err := NewCore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctlA2, ok := core2.ControllerByToken("tokA")
	if !ok || !ctlA2.LegalAccepted {
		t.Fatalf("accepted controller should persist: ok=%v accepted=%v", ok, ctlA2 != nil && ctlA2.LegalAccepted)
	}
	ctlB2, ok := core2.ControllerByToken("tokB")
	if !ok || ctlB2.LegalAccepted {
		t.Fatalf("other controller must still require acceptance")
	}
}

func TestASSWordOnlyLongWrap(t *testing.T) {
	words := make([]Word, 0, 30)
	var text string
	for i := 0; i < 30; i++ {
		words = append(words, Word{T: int64(i * 100), D: 100, Text: "字"})
		text += "字"
	}
	wordTrack := &LyricTrack{ID: "w", Kind: "word", Lines: []LyricLine{{Start: 0, End: 3000, Text: text, Words: words}}}
	wordASS := buildASS(wordTrack, 0, 3000, 1280, 720, "")
	if !strings.Contains(wordASS, "\\N") {
		t.Fatalf("word-synced long lyric should auto-wrap: %s", wordASS)
	}
	lineTrack := &LyricTrack{ID: "l", Kind: "line", Lines: []LyricLine{{Start: 0, End: 3000, Text: text}}}
	lineASS := buildASS(lineTrack, 0, 3000, 1280, 720, "")
	if strings.Contains(lineASS, "\\N") {
		t.Fatalf("line-synced lyric must not auto-wrap")
	}
}

func TestFinalQueueFIFO(t *testing.T) {
	m := &Media{
		final:       map[string]*FinalState{},
		gen:         map[string]int{},
		finalCancel: map[string]finalCancelEntry{},
		finalWake:   make(chan struct{}, 1),
	}
	m.finalWorkerOnce.Do(func() {}) // 防止测试期间启动真实 worker
	a := &Song{ID: "a"}
	b := &Song{ID: "b"}
	m.EnsureFinal(a, "t", ComposeContext{Key: "a"})
	m.EnsureFinal(b, "t", ComposeContext{Key: "b"})
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.finalQueue) != 2 || m.finalQueue[0].song.ID != "a" || m.finalQueue[1].song.ID != "b" {
		t.Fatalf("final jobs must stay in enqueue order: %+v", m.finalQueue)
	}
	for _, ent := range m.finalCancel {
		ent.cancel()
	}
}

func TestFinalIgnoresPlaylistContext(t *testing.T) {
	cfg := testConfig(t)
	core, err := NewCore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	m := core.media
	path := filepath.Join(m.finalDir, "ctx-test.mp4")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	m.final["ctx-test"] = &FinalState{SongID: "ctx-test", TrackID: "track", ContextKey: "old", Status: "ready", Path: path, ComposeKey: m.composeKey(), Rev: "rev"}
	m.mu.Unlock()
	m.EnsureFinal(&Song{ID: "ctx-test"}, "track", ComposeContext{Key: "new"})
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.finalQueue) != 0 {
		t.Fatalf("playlist context change must not requeue final: %+v", m.finalQueue)
	}
	if got := m.final["ctx-test"]; got == nil || got.Rev != "rev" || got.ContextKey != "old" {
		t.Fatalf("existing final should be reused: %+v", got)
	}
}

func TestPlayIndexRemovesSkippedSongs(t *testing.T) {
	core, err := NewCore(testConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	registerTestSongs(core)
	core.mu.Lock()
	defer core.mu.Unlock()
	core.playlist = []string{"test-01", "test-02", "test-03", "test-04"}
	core.curIdx = 0
	core.status = "playing"
	core.playIndexLocked(2)
	if len(core.playlist) != 2 || core.playlist[0] != "test-03" || core.playlist[1] != "test-04" {
		t.Fatalf("skipped songs should be removed: %v", core.playlist)
	}
	if core.curIdx != 0 {
		t.Fatalf("selected song should become first: curIdx=%d", core.curIdx)
	}
}

func TestSearchResultsRefreshWhenComposed(t *testing.T) {
	core, err := NewCore(testConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	registerTestSongs(core)
	core.mu.Lock()
	defer core.mu.Unlock()
	ctl := core.ensureCtlLocked(1, "tok")
	path := filepath.Join(core.media.finalDir, "test-02.mp4")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	core.media.mu.Lock()
	core.media.final["test-02"] = &FinalState{SongID: "test-02", TrackID: "src-a-word", Status: "ready", Path: path, Rev: "rev"}
	core.media.mu.Unlock()
	core.markComposedIfReadyLocked("test-02")
	if len(ctl.State.Results) == 0 || !ctl.State.Results[0].Pinned || ctl.State.Results[0].ID != "test-02" {
		t.Fatalf("existing search results should gain pinned flag: %+v", ctl.State.Results)
	}
}

func newTestMVClient() *wsClient {
	return &wsClient{send: make(chan []byte, 64), closed: make(chan struct{})}
}

func TestMultiMVSyncAuthority(t *testing.T) {
	core, err := NewCore(testConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	registerTestSongs(core)
	core.mu.Lock()
	core.playlist = []string{"test-01"}
	core.curIdx = 0
	core.status = "playing"
	core.loadedSong = "test-01"
	core.loadedURL = "/media/final/test-01.mp4"
	core.dur = 20000
	core.mu.Unlock()
	c1, c2 := newTestMVClient(), newTestMVClient()
	core.AttachMV(c1)
	core.AttachMV(c2)
	core.HandleMVTime(c1, 5000, 20000, true, false)
	core.HandleMVTime(c2, 0, 20000, false, true)
	core.mu.Lock()
	if core.position != 5000 || core.mvLeader != c1 || core.mvBlocked {
		core.mu.Unlock()
		t.Fatalf("blocked MV must not reset progress: position=%d leader=%p blocked=%v", core.position, core.mvLeader, core.mvBlocked)
	}
	core.mu.Unlock()
	core.HandleMVTime(c2, 0, 20000, true, false)
	deadline := time.After(2 * time.Second)
	found := false
	for !found {
		select {
		case b := <-c2.send:
			var m map[string]any
			if json.Unmarshal(b, &m) == nil && m["type"] == "sync" {
				if m["positionMs"] != float64(5000) || m["playing"] != true {
					t.Fatalf("unexpected sync payload: %+v", m)
				}
				found = true
			}
		case <-deadline:
			t.Fatal("no sync message sent to out-of-sync MV")
		}
	}
	core.HandleMVTime(c2, 5000, 20000, true, false)
	core.HandleMVTime(c1, 0, 20000, false, true)
	core.mu.Lock()
	defer core.mu.Unlock()
	if core.position != 5000 || core.mvLeader != c2 || core.mvBlocked {
		t.Fatalf("leader should be replaced by playing MV without resetting progress: position=%d leader=%p blocked=%v", core.position, core.mvLeader, core.mvBlocked)
	}
}
