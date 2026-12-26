package main

import (
	"strings"
	"testing"
)

func testConfig(t *testing.T) Config {
	t.Helper()
	return Config{
		Addr:      ":0",
		PublicURL: "http://127.0.0.1:8080",
		DataDir:   t.TempDir(),
		FFmpeg:    "ffmpeg",
		FFprobe:   "ffprobe",
		AssFont:   "Noto Sans CJK SC",
		Width:     1280,
		Height:    720,
		FPS:       30,
		IntroMs:   2000,
		OutroMs:   2000,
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
	ass := buildASS(tr, 0, s.DurationMs, 1280, 720, "Noto Sans CJK SC")
	if !strings.Contains(ass, "PlayResX: 1280") || !strings.Contains(ass, "Dialogue:") {
		t.Fatalf("ass header/dialogue missing")
	}
	if strings.Count(ass, "Dialogue:") != len(tr.Lines) {
		t.Fatalf("dialogue count = %d, want %d", strings.Count(ass, "Dialogue:"), len(tr.Lines))
	}
	if !strings.Contains(ass, "{\\kf") || !strings.Contains(ass, "0:00:01.20") {
		t.Fatalf("karaoke tags or timing missing")
	}
	trC := s.Track("src-c-word")
	assC := buildASS(trC, 0, s.DurationMs, 1280, 720, "")
	if !strings.Contains(assC, "0:00:02.40") {
		t.Fatalf("offset track should start at 2.40s")
	}
	lineOnly := buildASS(s.Track("src-b-line"), 0, s.DurationMs, 1280, 720, "")
	if strings.Contains(lineOnly, "{\\kf") {
		t.Fatalf("line-level track should not have karaoke tags")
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
	res := core.searchLocked("")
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
