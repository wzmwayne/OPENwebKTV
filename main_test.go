package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
		OutroMs:      2000,
		LeadInMs:     5000,
		MVSource:     "demo",
		LyricSource:  "demo",
		SearchSource: "demo",
	}
}

func TestRankLyricsOrder(t *testing.T) {
	cat := NewCatalog()
	s := cat.Get("demo-01")
	if s == nil {
		t.Fatal("demo-01 missing")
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
	cat := NewCatalog()
	s := cat.Get("demo-01")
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
	cat := NewCatalog()
	s := cat.Get("demo-01")
	tr := s.Track("src-a-word")
	ass := buildASS(tr, 0, s.DurationMs, 1280, 720, "Noto Sans CJK SC", 5000)
	if !strings.Contains(ass, "PlayResX: 1280") || !strings.Contains(ass, "Dialogue:") {
		t.Fatalf("ass header/dialogue missing")
	}
	if !strings.Contains(ass, "Style: Next") || !strings.Contains(ass, "\\an1\\pos(") || !strings.Contains(ass, "\\an3\\pos(") {
		t.Fatalf("left-right layout markers missing")
	}
	if !strings.Contains(ass, "{\\kf") || !strings.Contains(ass, "0:00:05.00") {
		t.Fatalf("karaoke tags or first lyric timing missing: %s", ass[:200])
	}
	if !strings.Contains(ass, "预备唱") || !strings.Contains(ass, "0:00:00.00,0:00:05.00") {
		t.Fatalf("lead-in pre-sing line missing")
	}
	trC := s.Track("src-c-word")
	assC := buildASS(trC, 0, s.DurationMs, 1280, 720, "", 5000)
	if !strings.Contains(assC, "0:00:06.20") {
		t.Fatalf("offset track should start at 6.20s")
	}
	lineOnly := buildASS(s.Track("src-b-line"), 0, s.DurationMs, 1280, 720, "", 0)
	if strings.Contains(lineOnly, "{\\kf") {
		t.Fatalf("line-level track without lead-in should not have karaoke tags")
	}
	lineWithLeadIn := buildASS(s.Track("src-b-line"), 0, s.DurationMs, 1280, 720, "", 5000)
	if !strings.Contains(lineWithLeadIn, "预备唱") {
		t.Fatalf("lead-in missing on line-level track")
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

func TestPresentLinesLeadIn(t *testing.T) {
	cat := NewCatalog()
	s := cat.Get("demo-01")
	tr := s.Track("src-a-word")
	lines := presentLines(tr, 5000)
	if len(lines) != len(tr.Lines)+1 {
		t.Fatalf("presentLines len = %d, want %d", len(lines), len(tr.Lines)+1)
	}
	lead := lines[0]
	if lead.Start != 0 || lead.End != 5000 || !strings.Contains(lead.Text, "预备唱") || len(lead.Words) != 6 {
		t.Fatalf("bad lead-in line: %+v", lead)
	}
	lastW := lead.Words[len(lead.Words)-1]
	if lastW.T+lastW.D != 5000 {
		t.Fatalf("lead-in words end at %d, want 5000", lastW.T+lastW.D)
	}
	if lines[1].Start != tr.Lines[0].Start {
		t.Fatalf("first lyric start = %d, want %d", lines[1].Start, tr.Lines[0].Start)
	}
}

func TestDemoWordsUseSegmentation(t *testing.T) {
	cat := NewCatalog()
	s := cat.Get("demo-01")
	tr := s.Track("src-a-word")
	line := tr.Lines[0]
	if len(line.Words) == 0 {
		t.Fatal("demo word track has no words")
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
		t.Fatalf("demo words are still per-character: %+v", line.Words)
	}
	if joined.String() != line.Text {
		t.Fatalf("words %q do not reconstruct line %q", joined.String(), line.Text)
	}
	if line.Start < 5000 {
		t.Fatalf("demo lyrics should start after 5s lead-in, got %dms", line.Start)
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
	cat := NewCatalog()
	m, err := NewMedia(Config{DataDir: "rel-data", PublicURL: "http://127.0.0.1:6780", FFmpeg: "ffmpeg", FFprobe: "ffprobe", Width: 1280, Height: 720, FPS: 30, IntroMs: 2000, OutroMs: 2000, LeadInMs: 5000}, cat, nil)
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
	core.mu.Lock()
	core.playlist = []string{"demo-01", "demo-02", "demo-03"}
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
	core.mu.Lock()
	core.markHistoryLocked("demo-02")
	core.markHistoryLocked("demo-04")
	res := core.mergePinnedResultsLocked("", core.cat.Search(""))
	core.mu.Unlock()
	// 没有本地成片缓存时，历史不应显示为“点过”
	for _, r := range res {
		if r.Pinned {
			t.Fatalf("history without composed cache must not be pinned: %+v", r)
		}
	}
	// 只有真实存在本地成片缓存才显示“点过”
	for _, id := range []string{"demo-02", "demo-04"} {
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
	if !res[0].Pinned || res[0].ID != "demo-04" || !res[1].Pinned || res[1].ID != "demo-02" {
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
	realSong := &Song{ID: "BV1test", Title: "real", Artist: "up", DurationMs: 10000, Source: "bilibili"}
	core.cat.RegisterSong(realSong)
	core.mu.Lock()
	gotReal := core.desiredTrackIDLocked(core.cat.Get("BV1test"))
	gotDemo := core.desiredTrackIDLocked(core.cat.Get("demo-01"))
	core.mu.Unlock()
	if gotReal != noLyricsTrackID {
		t.Fatalf("real song with no lyrics desired track = %q, want %q", gotReal, noLyricsTrackID)
	}
	if gotDemo == "" || gotDemo == noLyricsTrackID {
		t.Fatalf("demo song should resolve a real lyric track, got %q", gotDemo)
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
