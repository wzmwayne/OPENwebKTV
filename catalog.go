package main

import (
	"context"
	"log"
	"strings"
	"sync"
)

type SearchResult struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Artist     string `json:"artist"`
	DurationMs int64  `json:"durationMs"`
	Pinned     bool   `json:"pinned,omitempty"`
	Source     string `json:"source,omitempty"`
	Cover      string `json:"cover,omitempty"`
}

type Catalog struct {
	mu    sync.RWMutex
	songs []*Song
	byID  map[string]*Song
}

func NewCatalog() *Catalog {
	return NewCatalogWithSource(demoLyricSource{})
}

// NewCatalogWithSource 构建歌曲目录并从歌词源拉取候选歌词（演示源 / 后续真实源）。
func NewCatalogWithSource(src LyricSource) *Catalog {
	songs := buildDemoSongs()
	byID := make(map[string]*Song, len(songs))
	for _, s := range songs {
		byID[s.ID] = s
		if src != nil && len(s.Lyrics) == 0 {
			if tracks, err := src.FetchLyrics(context.Background(), s); err != nil {
				log.Printf("[owk] 歌词源 %s 获取 %s 失败: %v", src.Name(), s.ID, err)
			} else if len(tracks) > 0 {
				s.Lyrics = tracks
			}
		}
	}
	return &Catalog{songs: songs, byID: byID}
}

func (c *Catalog) Get(id string) *Song {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.byID[id]
}

func (c *Catalog) All() []*Song {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]*Song, len(c.songs))
	copy(out, c.songs)
	return out
}

// RegisterSong 注册/更新一首动态发现的歌曲（如 B 站搜索结果）。已有歌曲保留其歌词。
func (c *Catalog) RegisterSong(s *Song) {
	if c == nil || s == nil || s.ID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if old, ok := c.byID[s.ID]; ok {
		if s.Title != "" {
			old.Title = s.Title
		}
		if s.Artist != "" {
			old.Artist = s.Artist
		}
		if s.DurationMs > 0 {
			old.DurationMs = s.DurationMs
		}
		if s.Source != "" {
			old.Source = s.Source
		}
		if s.SearchQuery != "" {
			old.SearchQuery = s.SearchQuery
		}
		if s.Cover != "" {
			old.Cover = s.Cover
		}
		return
	}
	if s.Source == "" {
		s.Source = "bilibili"
	}
	cp := *s
	cp.Lyrics = append([]LyricTrack(nil), s.Lyrics...)
	c.songs = append(c.songs, &cp)
	c.byID[cp.ID] = &cp
}

// Search 演示搜索：空查询返回全部；否则按空白分词，所有词需出现在 标题/歌手/ID 中。
func (c *Catalog) Search(query string) []SearchResult {
	c.mu.RLock()
	defer c.mu.RUnlock()
	q := strings.ToLower(strings.TrimSpace(query))
	tokens := strings.Fields(q)
	out := make([]SearchResult, 0, len(c.songs))
	for _, s := range c.songs {
		// Catalog.Search 仅用于 demo 搜索源；真实 B 站歌曲由 bilibili 搜索源返回。
		if s.Source != "" && s.Source != "demo" {
			continue
		}
		if len(tokens) > 0 {
			hay := strings.ToLower(s.Title + " " + s.Artist + " " + s.ID)
			ok := true
			for _, tok := range tokens {
				if !strings.Contains(hay, tok) {
					ok = false
					break
				}
			}
			if !ok {
				continue
			}
		}
		out = append(out, SearchResult{ID: s.ID, Title: s.Title, Artist: s.Artist, DurationMs: s.DurationMs, Source: s.Source, Cover: s.Cover})
	}
	return out
}

type demoSeed struct {
	ID     string
	Title  string
	Artist string
	DurMs  int64
	Color  string
	Freq   int
	Lyrics []string
}

var demoSeeds = []demoSeed{
	{
		ID: "demo-01", Title: "星海漫游", Artist: "夜航乐队", DurMs: 24000, Color: "0x1b2440", Freq: 330,
		Lyrics: []string{
			"星光洒落在这片海面",
			"我们乘着夜色慢慢向前",
			"风把心事吹成了涟漪",
			"每一颗星都在为你闪烁",
			"就让时间停在这一刻",
			"和你一起走过漫长星河",
		},
	},
	{
		ID: "demo-02", Title: "夏夜微风", Artist: "蓝调小屋", DurMs: 21000, Color: "0x16302a", Freq: 392,
		Lyrics: []string{
			"夏夜的风轻轻吹过窗前",
			"蝉鸣藏进月光里面",
			"你笑着说起从前的夏天",
			"汽水的气泡慢慢升腾",
			"我们坐在屋顶数着星星",
			"把烦恼都留在昨天",
		},
	},
	{
		ID: "demo-03", Title: "霓虹街角", Artist: "纸飞机乐团", DurMs: 27000, Color: "0x2a1a30", Freq: 440,
		Lyrics: []string{
			"霓虹亮起的街角",
			"人群在雨声里穿行",
			"我听见熟悉的旋律",
			"从橱窗那边飘来",
			"城市把夜晚点亮",
			"而我在等你回头",
		},
	},
	{
		ID: "demo-04", Title: "雨后车站", Artist: "白噪音计划", DurMs: 23000, Color: "0x1f2a33", Freq: 294,
		Lyrics: []string{
			"雨停了以后车站很安静",
			"列车带走昨天的风景",
			"我数着水洼里的倒影",
			"等一班迟到的末班车",
			"风铃在檐下轻轻响",
			"把思念捎给远方的你",
		},
	},
	{
		ID: "demo-05", Title: "晴空回声", Artist: "木吉他小组", DurMs: 20000, Color: "0x2b2418", Freq: 349,
		Lyrics: []string{
			"晴空下传来风的声音",
			"云朵慢慢越过山顶",
			"我抱着吉他轻声哼唱",
			"把好心情写成一首歌",
			"飞鸟掠过田野的上空",
			"阳光落在明天的路上",
		},
	},
}

func buildDemoSongs() []*Song {
	out := make([]*Song, 0, len(demoSeeds))
	for _, seed := range demoSeeds {
		s := &Song{
			ID:         seed.ID,
			Title:      seed.Title,
			Artist:     seed.Artist,
			DurationMs: seed.DurMs,
			Color:      seed.Color,
			Freq:       seed.Freq,
			Source:     "demo",
		}
		out = append(out, s)
	}
	return out
}

// buildDemoLyrics 为演示歌曲生成三个歌词来源：
//   - 逐字 + 与 MV 完美对齐（默认最优）
//   - 逐行 + 与 MV 对齐
//   - 逐字 + 带偏移，结束时间比 MV 早 3 秒（用来演示时间差排序）
func buildDemoLyrics(song *Song, texts []string) []LyricTrack {
	d := song.DurationMs
	const leadInMs int64 = 5000
	wordBase := makeDemoLines(texts, leadInMs, d, true)
	lineBase := makeDemoLines(texts, leadInMs, d, false)
	shifted := makeDemoLines(texts, leadInMs, d-4200, true)
	return []LyricTrack{
		{ID: "src-a-word", Source: "歌词来源 A · 逐字", Kind: "word", OffsetMs: 0, Lines: wordBase},
		{ID: "src-b-line", Source: "歌词来源 B · 逐行", Kind: "line", OffsetMs: 0, Lines: lineBase},
		{ID: "src-c-word", Source: "歌词来源 C · 逐字（偏移）", Kind: "word", OffsetMs: 1200, Lines: shifted},
	}
}

func makeDemoLines(texts []string, start, totalEnd int64, withWords bool) []LyricLine {
	n := int64(len(texts))
	if n == 0 || totalEnd <= start {
		return nil
	}
	span := (totalEnd - start) / n
	out := make([]LyricLine, 0, len(texts))
	for i, text := range texts {
		ls := start + int64(i)*span
		le := ls + span
		if i == len(texts)-1 {
			le = totalEnd
		}
		contentEnd := le - 240
		if i == len(texts)-1 {
			contentEnd = le
		}
		if contentEnd <= ls+50 {
			contentEnd = le
		}
		line := LyricLine{Start: ls, End: le, Text: text}
		if withWords {
			tokens := SegmentText(text)
			totalRunes := int64(len([]rune(text)))
			if totalRunes < 1 {
				totalRunes = 1
			}
			avail := contentEnd - ls
			if avail < 50 {
				avail = 50
			}
			cursor := ls
			for j, tok := range tokens {
				runes := int64(len([]rune(tok)))
				if runes < 1 {
					runes = 1
				}
				dur := int64(float64(avail)*float64(runes)/float64(totalRunes) + 0.5)
				if j == len(tokens)-1 {
					dur = contentEnd - cursor
				}
				if dur < 20 {
					dur = 20
				}
				line.Words = append(line.Words, Word{T: cursor, D: dur, Text: tok})
				cursor += dur
			}
			if n := len(line.Words); n > 0 {
				last := &line.Words[n-1]
				if contentEnd > last.T {
					last.D = contentEnd - last.T
				} else {
					last.D = 20
				}
			}
		}
		out = append(out, line)
	}
	return out
}
