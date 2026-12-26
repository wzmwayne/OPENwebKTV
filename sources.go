package main

import (
	"context"
	"log"
	"strings"
)

// MVProgress 是原始 MV 获取进度（0-100）。
type MVProgress struct {
	Stage   string
	Percent int
}

// MVSource 是原始 MV 的来源（下载 / 生成）。接入真实源：实现该接口并在 NewMVSource 中注册。
type MVSource interface {
	Name() string
	// FetchMV 把歌曲的原始 MV（不含歌词/二维码/片头片尾）写入 outPath（绝对路径），
	// 可选通过 progress 汇报阶段与 0-100 进度。
	FetchMV(ctx context.Context, song *Song, outPath string, progress func(MVProgress)) error
}

// songPagePart 返回当前选中分 P 的标题（用于歌词搜索关键词）。
func songPagePart(song *Song) string {
	if song == nil || len(song.Pages) == 0 {
		return ""
	}
	page := songPageNumber(song)
	if page < 1 || page > len(song.Pages) {
		return ""
	}
	return strings.TrimSpace(song.Pages[page-1].Part)
}

// MVPage 是 B 站多 P 视频的一个分 P。
type MVPage struct {
	Page       int    `json:"page"`
	CID        int64  `json:"cid,omitempty"`
	Part       string `json:"part,omitempty"`
	DurationMs int64  `json:"durationMs"`
}

// MVInfo 是原始 MV 的分 P 元信息。
type MVInfo struct {
	DurationMs int64    `json:"durationMs"`
	Pages      []MVPage `json:"pages,omitempty"`
}

// MVInfoSource 可选接口：获取视频分 P 元信息，用于分 P 选择与时长修正。
type MVInfoSource interface {
	FetchMVInfo(ctx context.Context, bvid string) (MVInfo, error)
}

// LyricSource 是歌词来源发现器：返回一首歌的全部候选歌词来源（每个来源一个 track）。
type LyricSource interface {
	Name() string
	FetchLyrics(ctx context.Context, song *Song) ([]LyricTrack, error)
}

// SearchSource 是搜索来源。返回的 SearchResult 交给 Core 注册进 Catalog。
type SearchSource interface {
	Name() string
	Search(ctx context.Context, query string, page int) ([]SearchResult, error)
}

type bilibiliSearchSource struct {
	client *biliClient
}

func (*bilibiliSearchSource) Name() string { return "bilibili" }

func (s *bilibiliSearchSource) Search(ctx context.Context, query string, page int) ([]SearchResult, error) {
	return s.client.Search(ctx, query, page)
}

func NewSearchSource(cfg Config, cat *Catalog) SearchSource {
	if strings.EqualFold(strings.TrimSpace(cfg.SearchSource), "bilibili") || strings.TrimSpace(cfg.SearchSource) == "" {
		return &bilibiliSearchSource{client: newBiliClient(cfg)}
	}
	log.Printf("[owk] 未知搜索源 %q，回退 bilibili", cfg.SearchSource)
	return &bilibiliSearchSource{client: newBiliClient(cfg)}
}

func NewMVSource(cfg Config) MVSource {
	if strings.EqualFold(strings.TrimSpace(cfg.MVSource), "bilibili") || strings.TrimSpace(cfg.MVSource) == "" {
		return bilibiliMVSource{cfg: cfg, client: newBiliClient(cfg)}
	}
	log.Printf("[owk] 未知 MV 源 %q，回退 bilibili", cfg.MVSource)
	return bilibiliMVSource{cfg: cfg, client: newBiliClient(cfg)}
}

type noLyricSource struct{}

func (noLyricSource) Name() string { return "none" }

func (noLyricSource) FetchLyrics(ctx context.Context, song *Song) ([]LyricTrack, error) {
	return nil, nil
}

func NewLyricSource(cfg Config) LyricSource {
	switch strings.ToLower(strings.TrimSpace(cfg.LyricSource)) {
	case "none", "off":
		return noLyricSource{}
	case "", "netease":
		return newCachedNeteaseLyricSource(cfg)
	default:
		log.Printf("[owk] 未知歌词源 %q，回退 netease", cfg.LyricSource)
		return newCachedNeteaseLyricSource(cfg)
	}
}
