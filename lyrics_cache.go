package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	lyricCacheVersion  = 7
	lyricCacheFoundTTL = 7 * 24 * time.Hour
	lyricCacheMissTTL  = 12 * time.Hour
	lyricCacheErrorTTL = 10 * time.Minute
)

// lyricProvider 是单个歌词来源的实现。
type lyricProvider interface {
	Name() string
	Fetch(ctx context.Context, song *Song) ([]LyricTrack, error)
}

type lyricSourceState struct {
	Status    string `json:"status"` // ok | empty | error
	Error     string `json:"error,omitempty"`
	FetchedAt int64  `json:"fetchedAt"`
	ExpiresAt int64  `json:"expiresAt"`
}

// lyricCacheFile 是按 B 站 BV 号落盘的歌词缓存：data/lyrics/<bvid>.json。
type lyricCacheFile struct {
	Version   int                         `json:"version"`
	BVID      string                      `json:"bvid"`
	Page      int                         `json:"page"`
	Title     string                      `json:"title,omitempty"`
	Artist    string                      `json:"artist,omitempty"`
	FetchedAt int64                       `json:"fetchedAt"`
	ExpiresAt int64                       `json:"expiresAt"`
	Tracks    []LyricTrack                `json:"tracks,omitempty"`
	Sources   map[string]lyricSourceState `json:"sources,omitempty"`
}

type cachedLyricSource struct {
	dir       string
	providers []lyricProvider
	now       func() time.Time
	mu        sync.Mutex
	inflight  map[string]*lyricInflight
}

type lyricInflight struct {
	done   chan struct{}
	tracks []LyricTrack
	err    error
}

var bvidFileRe = regexp.MustCompile("[^A-Za-z0-9_-]")

func lyricCacheKey(song *Song) string {
	return fmt.Sprintf("%s-p%d", song.ID, songPageNumber(song))
}

func lyricCachePath(dir, key string) string {
	safe := bvidFileRe.ReplaceAllString(strings.TrimSpace(key), "_")
	if safe == "" {
		safe = "unknown"
	}
	return filepath.Join(dir, safe+".json")
}

// newCachedNeteaseLyricSource 构造“以网易云为主力”的多来源歌词源（按 BV 缓存）。
func newCachedNeteaseLyricSource(cfg Config) *cachedLyricSource {
	dir := filepath.Join(cfg.DataDir, "lyrics")
	if !filepath.IsAbs(dir) {
		if abs, err := filepath.Abs(dir); err == nil {
			dir = abs
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("[owk] 创建歌词缓存目录失败: %v", err)
	}
	return &cachedLyricSource{
		dir:       dir,
		providers: []lyricProvider{newNeteaseProvider(cfg), newLrclibProvider(cfg), newKugouProvider(cfg)},
		now:       time.Now,
		inflight:  map[string]*lyricInflight{},
	}
}

func (s *cachedLyricSource) Name() string { return "netease" }

func (s *cachedLyricSource) FetchLyrics(ctx context.Context, song *Song) ([]LyricTrack, error) {
	if song == nil {
		return nil, nil
	}
	if strings.TrimSpace(song.ID) == "" {
		return nil, nil
	}
	return s.fetchCached(ctx, song)
}

func (s *cachedLyricSource) fetchCached(ctx context.Context, song *Song) ([]LyricTrack, error) {
	page := songPageNumber(song)
	key := lyricCacheKey(song)
	path := lyricCachePath(s.dir, key)
	now := s.now()
	var old *lyricCacheFile
	if b, err := os.ReadFile(path); err == nil {
		var c lyricCacheFile
		if json.Unmarshal(b, &c) == nil && c.Version == lyricCacheVersion && c.BVID == song.ID && c.Page == page {
			old = &c
			if c.ExpiresAt > now.Unix() {
				return cloneLyricTracks(c.Tracks), nil
			}
		}
	}

	// 同一 BV 并发请求合并
	s.mu.Lock()
	if s.inflight == nil {
		s.inflight = map[string]*lyricInflight{}
	}
	if f := s.inflight[key]; f != nil {
		s.mu.Unlock()
		select {
		case <-f.done:
			return cloneLyricTracks(f.tracks), f.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	flight := &lyricInflight{done: make(chan struct{})}
	s.inflight[key] = flight
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.inflight, key)
		close(flight.done)
		s.mu.Unlock()
	}()

	var all []LyricTrack
	states := map[string]lyricSourceState{}
	var lastErr error
	searchOK := false
	for _, p := range s.providers {
		tracks, err := p.Fetch(ctx, song)
		st := lyricSourceState{FetchedAt: now.Unix()}
		if err != nil {
			st.Status = "error"
			st.Error = err.Error()
			lastErr = err
			log.Printf("[owk] 歌词来源 %s 获取 %s 失败: %v", p.Name(), song.ID, err)
		} else if len(tracks) == 0 {
			st.Status = "empty"
			searchOK = true
		} else {
			st.Status = "ok"
			searchOK = true
			for _, t := range tracks {
				if t.ID != "" && !hasLyricTrackID(all, t.ID) {
					all = append(all, t)
				}
			}
		}
		states[p.Name()] = st
	}

	if len(all) == 0 && !searchOK {
		// 全部来源都失败：有旧缓存先返回旧缓存；否则写入短 TTL 错误缓存，避免反复打挂掉的接口
		if old != nil && len(old.Tracks) > 0 {
			flight.tracks, flight.err = cloneLyricTracks(old.Tracks), nil
			return cloneLyricTracks(old.Tracks), nil
		}
		exp := now.Add(lyricCacheErrorTTL).Unix()
		for k, st := range states {
			st.ExpiresAt = exp
			states[k] = st
		}
		_ = s.writeCache(path, &lyricCacheFile{
			Version: lyricCacheVersion, BVID: song.ID, Page: page, Title: song.Title, Artist: song.Artist,
			FetchedAt: now.Unix(), ExpiresAt: exp, Sources: states,
		})
		if lastErr == nil {
			lastErr = errors.New("歌词获取失败")
		}
		flight.err = lastErr
		return nil, lastErr
	}

	ttl := lyricCacheFoundTTL
	if len(all) == 0 {
		ttl = lyricCacheMissTTL
	}
	exp := now.Add(ttl).Unix()
	for k, st := range states {
		st.ExpiresAt = exp
		states[k] = st
	}
	cache := &lyricCacheFile{
		Version: lyricCacheVersion, BVID: song.ID, Page: page, Title: song.Title, Artist: song.Artist,
		FetchedAt: now.Unix(), ExpiresAt: exp, Tracks: all, Sources: states,
	}
	if err := s.writeCache(path, cache); err != nil {
		log.Printf("[owk] 写入歌词缓存失败 %s: %v", path, err)
	}
	flight.tracks = cloneLyricTracks(all)
	return cloneLyricTracks(all), nil
}

func (s *cachedLyricSource) writeCache(path string, cache *lyricCacheFile) error {
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(cache, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, b)
}

func hasLyricTrackID(tracks []LyricTrack, id string) bool {
	for _, t := range tracks {
		if t.ID == id {
			return true
		}
	}
	return false
}

func cloneLyricTracks(in []LyricTrack) []LyricTrack {
	if len(in) == 0 {
		return nil
	}
	out := make([]LyricTrack, len(in))
	for i, t := range in {
		out[i] = t
		out[i].Lines = make([]LyricLine, len(t.Lines))
		for j, l := range t.Lines {
			nl := l
			if len(l.Words) > 0 {
				nl.Words = append([]Word(nil), l.Words...)
			}
			out[i].Lines[j] = nl
		}
	}
	return out
}

// InvalidateLyrics 删除某个 BV 号指定分 P 的歌词缓存（刷新歌词时调用）。
func (s *cachedLyricSource) InvalidateLyrics(bvid string, page int) error {
	if s == nil || strings.TrimSpace(bvid) == "" {
		return nil
	}
	if page <= 0 {
		page = 1
	}
	err := os.Remove(lyricCachePath(s.dir, fmt.Sprintf("%s-p%d", bvid, page)))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
