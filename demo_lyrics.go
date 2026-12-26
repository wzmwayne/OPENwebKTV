package main

import "context"

// demoLyricSource 返回演示曲库的占位歌词来源（逐字/逐行/带偏移各一份）。
type demoLyricSource struct{}

func (demoLyricSource) Name() string { return "demo" }

func (demoLyricSource) FetchLyrics(ctx context.Context, song *Song) ([]LyricTrack, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if song == nil {
		return nil, nil
	}
	for _, seed := range demoSeeds {
		if seed.ID == song.ID {
			return buildDemoLyrics(song, seed.Lyrics), nil
		}
	}
	return nil, nil
}
