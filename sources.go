package main

import (
	"context"
	"log"
	"strings"
)

// MVSource 是原始 MV 的来源（下载 / 生成）。接入真实源：实现该接口并在 NewMVSource 中注册。
type MVSource interface {
	Name() string
	// FetchMV 把歌曲的原始 MV（不含歌词/二维码/片头片尾）写入 outPath（绝对路径）。
	FetchMV(ctx context.Context, song *Song, outPath string) error
}

// LyricSource 是歌词来源发现器：返回一首歌的全部候选歌词来源（每个来源一个 track）。
type LyricSource interface {
	Name() string
	FetchLyrics(ctx context.Context, song *Song) ([]LyricTrack, error)
}

func NewMVSource(cfg Config) MVSource {
	switch strings.ToLower(strings.TrimSpace(cfg.MVSource)) {
	case "", "demo":
		return demoMVSource{cfg: cfg}
	default:
		log.Printf("[owk] 未知 MV 源 %q，回退 demo", cfg.MVSource)
		return demoMVSource{cfg: cfg}
	}
}

func NewLyricSource(cfg Config) LyricSource {
	switch strings.ToLower(strings.TrimSpace(cfg.LyricSource)) {
	case "", "demo":
		return demoLyricSource{}
	default:
		log.Printf("[owk] 未知歌词源 %q，回退 demo", cfg.LyricSource)
		return demoLyricSource{}
	}
}
