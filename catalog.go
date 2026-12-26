package main

import (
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
	return NewCatalogWithSource(nil)
}

// NewCatalogWithSource 创建空歌曲目录；真实歌曲由搜索或状态恢复动态注册。
func NewCatalogWithSource(src LyricSource) *Catalog {
	return &Catalog{byID: map[string]*Song{}}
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
		// 搜索结果的时长是多 P 合计时长；若已经解析过当前分 P，则不要用搜索时长覆盖。
		if s.DurationMs > 0 && (len(s.Pages) > 0 || len(old.Pages) == 0 || s.Page > 0) {
			old.DurationMs = s.DurationMs
		}
		if s.Page > 0 {
			old.Page = s.Page
		}
		if len(s.Pages) > 0 {
			old.Pages = s.Pages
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
