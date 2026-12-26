package main

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// 酷狗歌词来源：搜索歌曲 hash → lyrics.kugou.com 搜歌词 → 下载 KRC（XOR + zlib 解密，逐字）。
type kugouProvider struct {
	client *http.Client
}

func newKugouProvider(cfg Config) *kugouProvider {
	return &kugouProvider{client: &http.Client{Timeout: 12 * time.Second}}
}

func (*kugouProvider) Name() string { return "kugou" }

var kugouXORKey = []byte{0x40, 0x47, 0x61, 0x77, 0x5e, 0x32, 0x74, 0x47, 0x51, 0x36, 0x31, 0x2d, 0xce, 0xd2, 0x6e, 0x69}

type kugouSong struct {
	Hash       string `json:"hash"`
	SongName   string `json:"songname"`
	SingerName string `json:"singername"`
	Duration   int64  `json:"duration"`
}

type kugouSearchResp struct {
	Status  int `json:"status"`
	Errcode int `json:"errcode"`
	Data    struct {
		Info []kugouSong `json:"info"`
	} `json:"data"`
}

func (p *kugouProvider) getJSON(ctx context.Context, rawURL string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", neUA)
	req.Header.Set("Accept", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("酷狗 HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	return json.Unmarshal(body, out)
}

func (p *kugouProvider) searchSongs(ctx context.Context, keyword string) ([]kugouSong, error) {
	q := url.Values{}
	q.Set("format", "json")
	q.Set("keyword", keyword)
	q.Set("page", "1")
	q.Set("pagesize", "20")
	var resp kugouSearchResp
	if err := p.getJSON(ctx, "http://mobilecdn.kugou.com/api/v3/search/song?"+q.Encode(), &resp); err != nil {
		return nil, err
	}
	if resp.Errcode != 0 {
		return nil, fmt.Errorf("酷狗搜索返回错误 %d", resp.Errcode)
	}
	return resp.Data.Info, nil
}

func kugouDecrypt(content string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(content))
	if err != nil {
		return "", err
	}
	if !bytes.HasPrefix(raw, []byte("krc1")) {
		return "", fmt.Errorf("不是 KRC 数据")
	}
	body := raw[4:]
	unmasked := make([]byte, len(body))
	for i, b := range body {
		unmasked[i] = b ^ kugouXORKey[i%len(kugouXORKey)]
	}
	zr, err := zlib.NewReader(bytes.NewReader(unmasked))
	if err != nil {
		return "", err
	}
	defer zr.Close()
	data, err := io.ReadAll(io.LimitReader(zr, 4<<20))
	if err != nil {
		return "", err
	}
	return strings.TrimPrefix(string(data), "\uFEFF"), nil
}

func parseKRC(krc string) []LyricLine {
	var lines []LyricLine
	for _, raw := range strings.Split(krc, "\n") {
		line := strings.TrimPrefix(strings.TrimSpace(strings.TrimSuffix(raw, "\r")), "\uFEFF")
		if !strings.HasPrefix(line, "[") {
			continue
		}
		closeIdx := strings.Index(line, "]")
		if closeIdx < 0 {
			continue
		}
		timing := strings.Split(line[1:closeIdx], ",")
		if len(timing) < 2 {
			continue
		}
		start, err1 := strconv.ParseInt(strings.TrimSpace(timing[0]), 10, 64)
		dur, err2 := strconv.ParseInt(strings.TrimSpace(timing[1]), 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		rest := line[closeIdx+1:]
		var words []Word
		var sb strings.Builder
		for len(rest) > 0 {
			i := strings.IndexByte(rest, '<')
			if i < 0 {
				sb.WriteString(rest)
				break
			}
			if i > 0 {
				sb.WriteString(rest[:i])
			}
			rest = rest[i+1:]
			j := strings.IndexByte(rest, '>')
			if j < 0 {
				break
			}
			tag := rest[:j]
			rest = rest[j+1:]
			next := strings.IndexByte(rest, '<')
			var text string
			if next < 0 {
				text = rest
				rest = ""
			} else {
				text = rest[:next]
				rest = rest[next:]
			}
			nums := strings.Split(tag, ",")
			if len(nums) < 2 {
				continue
			}
			off, e1 := strconv.ParseInt(strings.TrimSpace(nums[0]), 10, 64)
			wd, e2 := strconv.ParseInt(strings.TrimSpace(nums[1]), 10, 64)
			if e1 != nil || e2 != nil {
				continue
			}
			words = append(words, Word{T: start + off, D: maxInt64(wd, 1), Text: text})
			sb.WriteString(text)
		}
		text := strings.TrimSpace(sb.String())
		if text == "" || isNeteaseCreditLine(text) {
			continue
		}
		end := start + maxInt64(dur, 1)
		for _, w := range words {
			if w.T+w.D > end {
				end = w.T + w.D
			}
		}
		lines = append(lines, LyricLine{Start: start, End: end, Text: text, Words: words})
	}
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].Start < lines[j].Start })
	return lines
}

type kugouLyricCandidate struct {
	ID        string `json:"id"`
	AccessKey string `json:"accesskey"`
	Duration  int64  `json:"duration"`
}

func (p *kugouProvider) fetchLyricForSong(ctx context.Context, item kugouSong, priority int) []LyricTrack {
	q := url.Values{}
	q.Set("ver", "1")
	q.Set("man", "yes")
	q.Set("client", "pc")
	q.Set("hash", item.Hash)
	q.Set("duration", strconv.FormatInt(item.Duration*1000, 10))
	var sr struct {
		Candidates []kugouLyricCandidate `json:"candidates"`
	}
	if err := p.getJSON(ctx, "https://lyrics.kugou.com/search?"+q.Encode(), &sr); err != nil {
		return nil
	}
	if len(sr.Candidates) == 0 {
		return nil
	}
	// 选时长最接近的歌词候选
	sort.SliceStable(sr.Candidates, func(i, j int) bool {
		return abs64(sr.Candidates[i].Duration-int64(item.Duration*1000)) < abs64(sr.Candidates[j].Duration-int64(item.Duration*1000))
	})
	cand := sr.Candidates[0]
	dq := url.Values{}
	dq.Set("ver", "1")
	dq.Set("client", "pc")
	dq.Set("id", cand.ID)
	dq.Set("accesskey", cand.AccessKey)
	dq.Set("fmt", "krc")
	dq.Set("charset", "utf8")
	var dr struct {
		Content string `json:"content"`
	}
	if err := p.getJSON(ctx, "https://lyrics.kugou.com/download?"+dq.Encode(), &dr); err != nil {
		return nil
	}
	if strings.TrimSpace(dr.Content) == "" {
		return nil
	}
	krc, err := kugouDecrypt(dr.Content)
	if err != nil {
		return nil
	}
	lines := parseKRC(krc)
	if len(lines) == 0 {
		return nil
	}
	label := item.SongName
	if s := strings.TrimSpace(item.SingerName); s != "" {
		label += " - " + s
	}
	runes := []rune(label)
	if len(runes) > 40 {
		label = string(runes[:40]) + "…"
	}
	return []LyricTrack{{
		ID: fmt.Sprintf("kugou-krc-%s", cand.ID), Source: "酷狗音乐 · 逐字 · " + label,
		Kind: "word", Priority: priority, Lines: lines,
	}}
}

func (p *kugouProvider) Fetch(ctx context.Context, song *Song) ([]LyricTrack, error) {
	q, keywords := buildNeteaseQuery(song)
	if len(keywords) == 0 {
		return nil, nil
	}
	type kc struct {
		item kugouSong
		cand neCandidate
	}
	var collected []kc
	var lastErr error
	anySearchOK := false
	seenHash := map[string]bool{}
	for _, kw := range keywords {
		items, err := p.searchSongs(ctx, kw)
		if err != nil {
			lastErr = err
			continue
		}
		anySearchOK = true
		neSongs := make([]neSong, 0, len(items))
		byID := map[int64]kugouSong{}
		for i, it := range items {
			if it.Hash == "" || strings.TrimSpace(it.SongName) == "" {
				continue
			}
			id := int64(i + 1)
			byID[id] = it
			neSongs = append(neSongs, neSong{
				ID: id, Name: it.SongName, Ar: []neArtist{{Name: it.SingerName}}, Dt: it.Duration * 1000,
			})
		}
		for _, c := range neRankSongs(neSongs, q, song.DurationMs) {
			it := byID[c.song.ID]
			if seenHash[it.Hash] {
				continue
			}
			seenHash[it.Hash] = true
			collected = append(collected, kc{item: it, cand: c})
			if len(collected) >= 6 {
				break
			}
		}
		if len(collected) >= 4 {
			break
		}
	}
	if len(collected) == 0 {
		if anySearchOK {
			return nil, nil
		}
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, nil
	}
	var tracks []LyricTrack
	fetched := 0
	for idx, c := range collected {
		if fetched >= 3 {
			break
		}
		ts := p.fetchLyricForSong(ctx, c.item, idx)
		if len(ts) > 0 {
			tracks = append(tracks, ts...)
			fetched++
		}
	}
	return tracks, nil
}
