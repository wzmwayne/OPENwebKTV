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

type demoSearchSource struct {
	cat *Catalog
}

func (demoSearchSource) Name() string { return "demo" }

func (s demoSearchSource) Search(ctx context.Context, query string, page int) ([]SearchResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return s.cat.Search(query), nil
}

type bilibiliSearchSource struct {
	client *biliClient
}

func (*bilibiliSearchSource) Name() string { return "bilibili" }

func (s *bilibiliSearchSource) Search(ctx context.Context, query string, page int) ([]SearchResult, error) {
	return s.client.Search(ctx, query, page)
}

func NewSearchSource(cfg Config, cat *Catalog) SearchSource {
	switch strings.ToLower(strings.TrimSpace(cfg.SearchSource)) {
	case "demo":
		return demoSearchSource{cat: cat}
	case "", "bilibili":
		return &bilibiliSearchSource{client: newBiliClient(cfg)}
	default:
		log.Printf("[owk] 未知搜索源 %q，回退 bilibili", cfg.SearchSource)
		return &bilibiliSearchSource{client: newBiliClient(cfg)}
	}
}

// routingMVSource 根据歌曲的 Source 字段路由到具体 MV 源；未标注时使用默认源。
// 这样旧的 demo 歌曲与新的 B 站歌曲可以在同一个播放列表共存。
type routingMVSource struct {
	def  string
	demo MVSource
	bili MVSource
}

func (r routingMVSource) Name() string { return r.def }

func (r routingMVSource) FetchMV(ctx context.Context, song *Song, outPath string, progress func(MVProgress)) error {
	src := song.Source
	if src == "" {
		src = r.def
	}
	if src == "demo" {
		return r.demo.FetchMV(ctx, song, outPath, progress)
	}
	if src == "bilibili" {
		return r.bili.FetchMV(ctx, song, outPath, progress)
	}
	return r.demo.FetchMV(ctx, song, outPath, progress)
}

func NewMVSource(cfg Config) MVSource {
	demo := demoMVSource{cfg: cfg}
	bili := bilibiliMVSource{cfg: cfg, client: newBiliClient(cfg)}
	switch strings.ToLower(strings.TrimSpace(cfg.MVSource)) {
	case "demo":
		return demo
	case "", "bilibili":
		return routingMVSource{def: "bilibili", demo: demo, bili: bili}
	default:
		log.Printf("[owk] 未知 MV 源 %q，回退 bilibili", cfg.MVSource)
		return routingMVSource{def: "bilibili", demo: demo, bili: bili}
	}
}

type noLyricSource struct{}

func (noLyricSource) Name() string { return "none" }

func (noLyricSource) FetchLyrics(ctx context.Context, song *Song) ([]LyricTrack, error) {
	return nil, nil
}

func NewLyricSource(cfg Config) LyricSource {
	switch strings.ToLower(strings.TrimSpace(cfg.LyricSource)) {
	case "demo":
		return demoLyricSource{}
	case "none", "off":
		return noLyricSource{}
	case "", "netease":
		return newCachedNeteaseLyricSource(cfg)
	default:
		log.Printf("[owk] 未知歌词源 %q，回退 netease", cfg.LyricSource)
		return newCachedNeteaseLyricSource(cfg)
	}
}
