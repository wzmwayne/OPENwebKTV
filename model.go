package main

import (
	"sort"
)

// Word 是一个逐字/逐词歌词片段；T 为相对歌词源起点的时间（毫秒），D 为时长。
type Word struct {
	T    int64  `json:"t"`
	D    int64  `json:"d"`
	Text string `json:"text"`
}

// LyricLine 一行歌词；Words 为空表示只有行级时间轴。
type LyricLine struct {
	Start int64  `json:"start"`
	End   int64  `json:"end"`
	Words []Word `json:"words,omitempty"`
	Text  string `json:"text"`
}

// LyricTrack 一个歌词来源。OffsetMs 为该来源整体相对 MV 的时间偏移：
// 实际时间 = 源内时间 + OffsetMs。
type LyricTrack struct {
	ID       string      `json:"id"`
	Source   string      `json:"source"`
	Kind     string      `json:"kind"` // word | line
	OffsetMs int64       `json:"offsetMs"`
	Priority int         `json:"priority,omitempty"` // 来源内部匹配优先级，越小越优
	Lines    []LyricLine `json:"lines"`
}

func (t *LyricTrack) HasWord() bool {
	if t.Kind == "word" {
		return true
	}
	for _, l := range t.Lines {
		if len(l.Words) > 0 {
			return true
		}
	}
	return false
}

// EndMs 返回该来源自身时间轴上的结束时间（未应用 OffsetMs）。
func (t *LyricTrack) EndMs() int64 {
	var end int64
	for _, l := range t.Lines {
		if l.End > end {
			end = l.End
		}
		for _, w := range l.Words {
			if w.T+w.D > end {
				end = w.T + w.D
			}
		}
	}
	return end
}

// AlignedLines 返回应用了 OffsetMs 的歌词副本，时间相对 MV 起点。
func (t *LyricTrack) AlignedLines() []LyricLine {
	out := make([]LyricLine, len(t.Lines))
	for i, l := range t.Lines {
		nl := LyricLine{Start: l.Start + t.OffsetMs, End: l.End + t.OffsetMs, Text: l.Text}
		if len(l.Words) > 0 {
			nl.Words = make([]Word, len(l.Words))
			for j, w := range l.Words {
				nl.Words[j] = Word{T: w.T + t.OffsetMs, D: w.D, Text: w.Text}
			}
		}
		out[i] = nl
	}
	return out
}

// presentLines 返回用于展示/烧录的歌词行（已应用偏移）。
func presentLines(track *LyricTrack) []LyricLine {
	if track == nil {
		return nil
	}
	return track.AlignedLines()
}

type Song struct {
	ID          string       `json:"id"`
	Title       string       `json:"title"`
	Artist      string       `json:"artist"`
	DurationMs  int64        `json:"durationMs"`
	Source      string       `json:"source,omitempty"`
	SearchQuery string       `json:"searchQuery,omitempty"`
	Page        int          `json:"page,omitempty"`
	Pages       []MVPage     `json:"pages,omitempty"`
	Cover       string       `json:"cover,omitempty"`
	Color       string       `json:"color,omitempty"`
	Freq        int          `json:"freq,omitempty"`
	Lyrics      []LyricTrack `json:"lyrics,omitempty"`
}

// songPageNumber 返回当前选择的分 P（默认 P1）。
func songPageNumber(song *Song) int {
	if song == nil || song.Page <= 0 {
		return 1
	}
	return song.Page
}

func (s *Song) Track(id string) *LyricTrack {
	if s == nil {
		return nil
	}
	for i := range s.Lyrics {
		if s.Lyrics[i].ID == id {
			return &s.Lyrics[i]
		}
	}
	return nil
}

type rankedTrack struct {
	Track   *LyricTrack
	DiffMs  int64
	HasWord bool
	EndMs   int64
	Rank    int
}

// rankLyrics 按“有无按字时间轴优先，再按与 MV 时间差更小，再按偏移更小”排序。
func rankLyrics(song *Song) []rankedTrack {
	if song == nil {
		return nil
	}
	out := make([]rankedTrack, 0, len(song.Lyrics))
	for i := range song.Lyrics {
		tr := &song.Lyrics[i]
		hasWord := tr.HasWord()
		end := tr.EndMs() + tr.OffsetMs
		diff := end - song.DurationMs
		if diff < 0 {
			diff = -diff
		}
		out = append(out, rankedTrack{Track: tr, DiffMs: diff, HasWord: hasWord, EndMs: end})
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.HasWord != b.HasWord {
			return a.HasWord
		}
		if a.DiffMs != b.DiffMs {
			return a.DiffMs < b.DiffMs
		}
		if a.Track.Priority != b.Track.Priority {
			return a.Track.Priority < b.Track.Priority
		}
		ao, bo := abs64(a.Track.OffsetMs), abs64(b.Track.OffsetMs)
		if ao != bo {
			return ao < bo
		}
		return a.Track.ID < b.Track.ID
	})
	for i := range out {
		out[i].Rank = i + 1
	}
	return out
}

// resolveTrack 解析歌曲当前应使用的歌词；setting 为空或无效时自动选最优。
func resolveTrack(song *Song, setting string) (track *LyricTrack, ranked []rankedTrack, auto bool) {
	ranked = rankLyrics(song)
	if setting != "" {
		for _, r := range ranked {
			if r.Track.ID == setting {
				return r.Track, ranked, false
			}
		}
	}
	if len(ranked) > 0 {
		return ranked[0].Track, ranked, true
	}
	return nil, ranked, true
}

// noLyricsTrackID 表示该歌曲当前没有任何可用歌词来源（例如尚未接入歌词源的真实视频）。
const noLyricsTrackID = "__none__"

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}
