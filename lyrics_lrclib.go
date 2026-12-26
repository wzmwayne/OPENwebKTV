package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// LRCLIB 歌词来源：开放 API，行级同步歌词为主（无需 Key）。
type lrclibProvider struct {
	client *http.Client
}

func newLrclibProvider(cfg Config) *lrclibProvider {
	return &lrclibProvider{client: &http.Client{Timeout: 12 * time.Second}}
}

func (*lrclibProvider) Name() string { return "lrclib" }

type lrclibItem struct {
	ID           int64   `json:"id"`
	TrackName    string  `json:"trackName"`
	ArtistName   string  `json:"artistName"`
	AlbumName    string  `json:"albumName"`
	Duration     float64 `json:"duration"`
	Instrumental bool    `json:"instrumental"`
	SyncedLyrics string  `json:"syncedLyrics"`
	PlainLyrics  string  `json:"plainLyrics"`
	HasWordSync  bool    `json:"hasWordSync"`
}

func (p *lrclibProvider) search(ctx context.Context, track, artist string) ([]lrclibItem, error) {
	u, _ := url.Parse("https://lrclib.net/api/search")
	q := u.Query()
	if strings.TrimSpace(track) != "" {
		q.Set("track_name", track)
	}
	if strings.TrimSpace(artist) != "" {
		q.Set("artist_name", artist)
	}
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "owk/1.0 (OpenWebKTV)")
	req.Header.Set("Accept", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("LRCLIB HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	var items []lrclibItem
	if err := json.Unmarshal(body, &items); err != nil {
		return nil, fmt.Errorf("LRCLIB 解析失败: %w", err)
	}
	return items, nil
}

func (p *lrclibProvider) Fetch(ctx context.Context, song *Song) ([]LyricTrack, error) {
	qs := buildLyricQuerySet(song)
	q := qs.Meta
	if len(qs.Queries) == 0 {
		return nil, nil
	}
	var lastErr error
	anySearchOK := false
	byID := map[int64]lrclibItem{}
	seenLyrics := map[string]bool{}
	songs := make([]neSong, 0)
	for _, sq := range qs.Queries {
		artist := ""
		if sq.UseArtist {
			artist = q.artist
		}
		items, err := p.search(ctx, sq.Text, artist)
		if err != nil {
			lastErr = err
			continue
		}
		anySearchOK = true
		for _, it := range items {
			if it.Instrumental || strings.TrimSpace(it.SyncedLyrics) == "" {
				continue
			}
			// LRCLIB 同一歌词常因专辑不同重复出现，按歌词文本去重
			key := strings.TrimSpace(it.SyncedLyrics)
			if seenLyrics[key] {
				continue
			}
			seenLyrics[key] = true
			if _, ok := byID[it.ID]; ok {
				continue
			}
			byID[it.ID] = it
			songs = append(songs, neSong{
				ID: it.ID, Name: it.TrackName,
				Ar: []neArtist{{Name: it.ArtistName}},
				Dt: int64(it.Duration * 1000),
			})
		}
	}
	if len(songs) == 0 {
		if anySearchOK {
			return nil, nil
		}
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, nil
	}
	build := func(cands []neCandidate) []LyricTrack {
		out := make([]LyricTrack, 0, 3)
		for idx, c := range cands {
			if len(out) >= 3 {
				break
			}
			it := byID[c.song.ID]
			lines := parseLRC(it.SyncedLyrics)
			if len(lines) == 0 {
				continue
			}
			label := it.TrackName
			if artist := strings.TrimSpace(it.ArtistName); artist != "" {
				label += " - " + artist
			}
			out = append(out, LyricTrack{
				ID: fmt.Sprintf("lrclib-%d", it.ID), Source: "LRCLIB · 逐行 · " + label,
				Kind: "line", Priority: idx, Lines: lines,
			})
		}
		return out
	}
	if out := build(neRankSongs(songs, q, song.DurationMs)); len(out) > 0 {
		return out, nil
	}
	return build(neRankFallbackSongs(songs, q, song.DurationMs)), nil
}
