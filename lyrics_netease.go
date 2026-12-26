package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// 网易云音乐歌词来源（参考 Fuyu 的 netease 实现思路，用 Go 重写）：
// 搜索：api/cloudsearch/pc，失败回退 api/search/get/web；
// 歌词：api/song/lyric/v1（带 yv=-1 可取 YRC 逐字），失败回退 api/song/lyric。
const (
	neSearchCloud = "https://music.163.com/api/cloudsearch/pc"
	neSearchWeb   = "https://music.163.com/api/search/get/web"
	neLyricV1URL  = "https://music.163.com/api/song/lyric/v1"
	neLyricURL    = "https://music.163.com/api/song/lyric"
	neReferer     = "https://music.163.com/"
	neUA          = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
)

type neteaseProvider struct {
	client *http.Client
}

func newNeteaseProvider(cfg Config) *neteaseProvider {
	return &neteaseProvider{client: &http.Client{Timeout: 12 * time.Second}}
}

func (*neteaseProvider) Name() string { return "netease" }

func (p *neteaseProvider) get(ctx context.Context, rawURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", neUA)
	req.Header.Set("Referer", neReferer)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("网易云 HTTP %d", resp.StatusCode)
	}
	return body, nil
}

type neArtist struct {
	Name string `json:"name"`
}

type neSong struct {
	ID       int64      `json:"id"`
	Name     string     `json:"name"`
	Ar       []neArtist `json:"ar"`
	Artists  []neArtist `json:"artists"`
	Dt       int64      `json:"dt"`
	Duration int64      `json:"duration"`
}

func (s neSong) artistNames() string {
	list := s.Ar
	if len(list) == 0 {
		list = s.Artists
	}
	names := make([]string, 0, len(list))
	for _, a := range list {
		if strings.TrimSpace(a.Name) != "" {
			names = append(names, strings.TrimSpace(a.Name))
		}
	}
	return strings.Join(names, ", ")
}

func (s neSong) durationMs() int64 {
	if s.Dt > 0 {
		return s.Dt
	}
	return s.Duration
}

type neSearchResp struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Msg     string `json:"msg"`
	Result  struct {
		Songs []neSong `json:"songs"`
	} `json:"result"`
}

func (p *neteaseProvider) search(ctx context.Context, keyword string) ([]neSong, error) {
	var lastErr error
	for _, endpoint := range []string{neSearchCloud, neSearchWeb} {
		q := url.Values{}
		q.Set("s", keyword)
		q.Set("type", "1")
		q.Set("offset", "0")
		q.Set("limit", "20")
		body, err := p.get(ctx, endpoint+"?"+q.Encode())
		if err != nil {
			lastErr = err
			continue
		}
		var resp neSearchResp
		if err := json.Unmarshal(body, &resp); err != nil {
			lastErr = fmt.Errorf("网易云搜索解析失败: %w", err)
			continue
		}
		if resp.Code != 0 && resp.Code != 200 {
			msg := resp.Message
			if msg == "" {
				msg = resp.Msg
			}
			lastErr = fmt.Errorf("网易云搜索返回 code=%d %s", resp.Code, strings.TrimSpace(msg))
			continue
		}
		return resp.Result.Songs, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("网易云搜索失败")
	}
	return nil, lastErr
}

type neLyricField struct {
	Lyric string `json:"lyric"`
}

type neLyricResp struct {
	Code      int          `json:"code"`
	PureMusic bool         `json:"pureMusic"`
	LRC       neLyricField `json:"lrc"`
	YRC       neLyricField `json:"yrc"`
	YTLRC     neLyricField `json:"ytlrc"`
	TLYRIC    neLyricField `json:"tlyric"`
}

func neLyricURLWith(endpoint string, id int64, extra bool) string {
	q := url.Values{}
	q.Set("id", strconv.FormatInt(id, 10))
	q.Set("lv", "-1")
	q.Set("kv", "-1")
	q.Set("tv", "-1")
	if extra {
		q.Set("yv", "-1")
		q.Set("ytv", "-1")
		q.Set("yrv", "-1")
	}
	return endpoint + "?" + q.Encode()
}

func (p *neteaseProvider) fetchLyricByID(ctx context.Context, id int64) (*neLyricResp, error) {
	body, errV1 := p.get(ctx, neLyricURLWith(neLyricV1URL, id, true))
	if errV1 == nil {
		var resp neLyricResp
		if json.Unmarshal(body, &resp) == nil && (resp.Code == 0 || resp.Code == 200) {
			return &resp, nil
		}
		errV1 = fmt.Errorf("网易云歌词返回异常")
	}
	body2, err2 := p.get(ctx, neLyricURLWith(neLyricURL, id, false))
	if err2 != nil {
		if errV1 != nil {
			return nil, errV1
		}
		return nil, err2
	}
	var resp neLyricResp
	if err := json.Unmarshal(body2, &resp); err != nil {
		return nil, fmt.Errorf("网易云歌词解析失败: %w", err)
	}
	if resp.Code != 0 && resp.Code != 200 {
		return nil, fmt.Errorf("网易云歌词返回 code=%d", resp.Code)
	}
	return &resp, nil
}

// ---------- 歌曲元信息提取（B 站视频标题） ----------

type neQueryMeta struct {
	rawTitle string
	title    string
	artist   string
}

var neBracketRe = regexp.MustCompile("[（(\\[【][^）)\\]】]*[）)\\]】]")
var neBookRe = regexp.MustCompile("《([^《》]+)》")

func stripBracketGroups(s string) string {
	return strings.TrimSpace(neBracketRe.ReplaceAllString(s, " "))
}

func extractBookTitle(s string) (inner, before, after string, ok bool) {
	loc := neBookRe.FindStringSubmatchIndex(s)
	if loc == nil {
		return "", "", "", false
	}
	inner = strings.TrimSpace(s[loc[2]:loc[3]])
	if inner == "" {
		return "", "", "", false
	}
	before = strings.TrimSpace(s[:loc[0]])
	after = strings.TrimSpace(s[loc[1]:])
	return inner, before, after, true
}

func extractArtistCandidate(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimLeftFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune("-—–|｜:：·,，、/／", r)
	})
	if s == "" {
		return ""
	}
	cut := len(s)
	for _, sep := range []string{" - ", " — ", " – ", "|", "｜", "‘", "’", "“", "”", "\"", "'", "（", "(", "[", "【", "/", "／", "，", ",", "·"} {
		if i := strings.Index(s, sep); i >= 0 && i < cut {
			cut = i
		}
	}
	cand := strings.TrimSpace(s[:cut])
	if i := strings.IndexAny(cand, "-—–"); i >= 0 {
		cand = strings.TrimSpace(cand[:i])
	}
	cand = strings.TrimFunc(cand, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune("-—–|｜:：·,，、/／", r)
	})
	runes := []rune(cand)
	if len(runes) < 1 || len(runes) > 40 {
		return ""
	}
	lower := strings.ToLower(cand)
	for _, bad := range []string{"官方", "mv", "music", "音乐", "现场", "live", "完整版", "无损", "hi-res", "4k", "高清", "原唱", "翻唱"} {
		if lower == bad {
			return ""
		}
	}
	return cand
}

var neQualityRe = regexp.MustCompile("(?i)hi[- ]?res|无损|高音质|超清|高清|修复|完整版|官方|原版|纯享|动态歌词|歌词版|音质|4k|8k|1080p|720p|卡拉ok|ktv")

func cleanNeteaseKeyword(s string) string {
	s = stripBracketGroups(s)
	s = strings.NewReplacer("｜", " ", "|", " ", "‘", " ", "’", " ", "“", " ", "”", " ", "《", " ", "》", " ").Replace(s)
	s = neQualityRe.ReplaceAllString(s, " ")
	s = strings.Join(strings.Fields(s), " ")
	runes := []rune(s)
	if len(runes) > 60 {
		s = string(runes[:60])
	}
	return strings.TrimSpace(s)
}

type lyricSearchQuery struct {
	Text      string
	Kind      string // title | title_extracted | search_query | page_part
	UseArtist bool
}

type lyricQuerySet struct {
	Meta    neQueryMeta
	Queries []lyricSearchQuery
}

// buildLyricQuerySet 汇总一次歌词请求需要搜索的全部关键词：
// 1. 原始标题；2. 标题提取词；3. 用户当时的搜索词；4. 当前分P标题。
// 各歌词来源都应搜索这些关键词，再统一排序和自动选择。
func buildLyricQuerySet(song *Song) lyricQuerySet {
	q := neQueryMeta{}
	if song == nil {
		return lyricQuerySet{Meta: q}
	}
	raw := sanitizeDisplayText(song.Title)
	q.rawTitle = raw
	var queries []lyricSearchQuery
	seen := map[string]bool{}
	add := func(text, kind string, useArtist bool) {
		text = strings.TrimSpace(text)
		if text == "" {
			return
		}
		key := strings.ToLower(text)
		if seen[key] {
			return
		}
		seen[key] = true
		queries = append(queries, lyricSearchQuery{Text: text, Kind: kind, UseArtist: useArtist})
	}
	add(raw, "title", false)
	hasBookTitle := false
	if inner, before, after, ok := extractBookTitle(raw); ok {
		hasBookTitle = true
		q.title = sanitizeDisplayText(inner)
		artist := extractArtistCandidate(after)
		if artist == "" {
			artist = extractArtistCandidate(stripBracketGroups(before))
		}
		q.artist = sanitizeDisplayText(artist)
		if q.artist != "" {
			add(strings.TrimSpace(q.title+" "+q.artist), "title_extracted", false)
		}
		add(q.title, "title_extracted", q.artist != "")
	} else {
		cleaned := cleanNeteaseKeyword(raw)
		q.title = cleaned
		add(cleaned, "title_extracted", q.artist != "")
		if i := strings.Index(cleaned, " - "); i > 0 {
			first := strings.TrimSpace(cleaned[:i])
			if len([]rune(first)) >= 2 {
				add(first, "title_extracted", q.artist != "")
			}
		}
	}
	if !hasBookTitle {
		for i, name := range extractQuotedNames(raw) {
			if i >= 4 {
				break
			}
			add(cleanNeteaseKeyword(name), "title_extracted", q.artist != "")
		}
	}
	if sq := sanitizeDisplayText(strings.TrimSpace(song.SearchQuery)); sq != "" {
		add(sq, "search_query", false)
	}
	if part := cleanNeteaseKeyword(songPagePart(song)); part != "" {
		add(part, "page_part", false)
	}
	return lyricQuerySet{Meta: q, Queries: queries}
}

// buildNeteaseQuery 保留原有调用入口，返回标题元信息与全部搜索关键词。
func buildNeteaseQuery(song *Song) (neQueryMeta, []string) {
	qs := buildLyricQuerySet(song)
	out := make([]string, 0, len(qs.Queries))
	for _, q := range qs.Queries {
		out = append(out, q.Text)
	}
	return qs.Meta, out
}

// ---------- 候选匹配 ----------

func neCompactKey(s string) string {
	s = sanitizeDisplayText(s)
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if r >= 0xFF01 && r <= 0xFF5E {
			r -= 0xFEE0
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func neTitleRank(rawTitle, queryTitle, candName string) (int, bool) {
	rawKey := neCompactKey(rawTitle)
	candKey := neCompactKey(candName)
	queryKey := neCompactKey(queryTitle)
	baseCandKey := neCompactKey(neBaseName(candName))
	if queryKey != "" && (candKey == queryKey || baseCandKey == queryKey) {
		return 0, true
	}
	if baseCandKey != "" && len([]rune(baseCandKey)) >= 2 && strings.Contains(rawKey, baseCandKey) {
		return 1, true
	}
	if candKey != "" && len([]rune(candKey)) >= 2 && strings.Contains(rawKey, candKey) {
		return 1, true
	}
	return 0, false
}

func neBaseName(s string) string {
	return string(neBracketRe.ReplaceAllString(s, " "))
}

var neVariantGroups = [][]string{
	{"live", "现场", "演唱会"},
	{"remix", "雷米克斯", "混音", "dj"},
	{"伴奏"},
	{"纯音乐", "instrumental", "karaoke"},
	{"cover", "翻唱"},
	{"钢琴版", "钢琴"},
	{"女声版", "男声版", "童声版", "童声", "女声", "男声", "学生版"},
	{"加速", "降调", "慢摇", "sped up", "slowed"},
	{"片段", "剪辑", "铃声"},
	{"acoustic", "吉他版", "八音盒"},
	{"remaster", "remastered", "重制"},
	{"粤语版", "国语版", "粤语", "国语", "方言版", "特别版", "改编", "网友改编", "网友自制", "自制"},
}

func neVariantConflict(rawTitle, candName string) bool {
	raw := strings.ToLower(rawTitle)
	cand := strings.ToLower(candName)
	for _, grp := range neVariantGroups {
		candHas := false
		rawHas := false
		for _, w := range grp {
			if strings.Contains(cand, w) {
				candHas = true
			}
			if strings.Contains(raw, w) {
				rawHas = true
			}
		}
		if candHas && !rawHas {
			return true
		}
	}
	return false
}

func neSplitArtists(s string) []string {
	s = strings.ToLower(sanitizeDisplayText(s))
	s = strings.NewReplacer(" feat. ", ",", " ft. ", ",", " & ", ",", "/", ",", "、", ",", "；", ",", ";", ",", "，", ",").Replace(s)
	var out []string
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func neArtistMatches(queryArtist, candArtist string) bool {
	qn := neSplitArtists(queryArtist)
	cn := neSplitArtists(candArtist)
	if len(qn) == 0 || len(cn) == 0 {
		return false
	}
	for _, q := range qn {
		for _, c := range cn {
			if q == c || strings.Contains(c, q) || strings.Contains(q, c) {
				return true
			}
		}
	}
	return false
}

type neCandidate struct {
	song        neSong
	titleRank   int
	artistRank  int
	durRank     int
	variantRank int
	diff        int64
	index       int
}

func neRankSongs(songs []neSong, q neQueryMeta, songDurMs int64) []neCandidate {
	rawKey := neCompactKey(q.rawTitle)
	var out []neCandidate
	for idx, s := range songs {
		if s.ID == 0 || strings.TrimSpace(s.Name) == "" {
			continue
		}
		if neVariantConflict(q.rawTitle, s.Name) {
			continue
		}
		tr, ok := neTitleRank(q.rawTitle, q.title, s.Name)
		if !ok {
			continue
		}
		candArtist := s.artistNames()
		artistRank := 1
		if q.artist != "" {
			if !neArtistMatches(q.artist, candArtist) {
				continue
			}
			artistRank = 0
		} else if ck := neCompactKey(candArtist); ck != "" && strings.Contains(rawKey, ck) {
			artistRank = 0
		}
		dur := s.durationMs()
		diff := int64(-1)
		if songDurMs > 0 && dur > 0 {
			diff = abs64(songDurMs - dur)
			if diff > 15000 {
				continue
			}
			if q.artist == "" && artistRank > 0 && diff > 15000 {
				continue
			}
		} else if q.artist == "" && artistRank > 0 {
			continue
		}
		durRank := 2
		if diff >= 0 {
			if diff <= 5000 {
				durRank = 0
			} else {
				durRank = 1
			}
		}
		out = append(out, neCandidate{song: s, titleRank: tr, artistRank: artistRank, durRank: durRank, diff: diff, index: idx})
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.titleRank != b.titleRank {
			return a.titleRank < b.titleRank
		}
		if a.artistRank != b.artistRank {
			return a.artistRank < b.artistRank
		}
		if a.variantRank != b.variantRank {
			return a.variantRank < b.variantRank
		}
		if a.durRank != b.durRank {
			return a.durRank < b.durRank
		}
		da, db := a.diff, b.diff
		if da < 0 {
			da = 1 << 60
		}
		if db < 0 {
			db = 1 << 60
		}
		if da != db {
			return da < db
		}
		return a.index < b.index
	})
	return out
}

// neRankFallbackSongs 用于“未找到匹配歌词”后的兜底搜索：放宽艺人/时长/版本限制，
// 但把艺人匹配、非变体版本、时长接近的排在前面；同一来源可能返回多首候选歌词。
func neRankFallbackSongs(songs []neSong, q neQueryMeta, songDurMs int64) []neCandidate {
	rawKey := neCompactKey(q.rawTitle)
	var out []neCandidate
	for idx, s := range songs {
		if s.ID == 0 || strings.TrimSpace(s.Name) == "" {
			continue
		}
		tr, ok := neTitleRank(q.rawTitle, q.title, s.Name)
		if !ok {
			continue
		}
		candArtist := s.artistNames()
		artistRank := 1
		if q.artist != "" && neArtistMatches(q.artist, candArtist) {
			artistRank = 0
		} else if ck := neCompactKey(candArtist); ck != "" && strings.Contains(rawKey, ck) {
			artistRank = 0
		}
		variantRank := 0
		if neVariantConflict(q.rawTitle, s.Name) {
			variantRank = 1
		}
		dur := s.durationMs()
		diff := int64(-1)
		durRank := 2
		if songDurMs > 0 && dur > 0 {
			diff = abs64(songDurMs - dur)
			if diff <= 5000 {
				durRank = 0
			} else if diff <= 15000 {
				durRank = 1
			} else if diff > 60000 {
				durRank = 3
			} else {
				durRank = 2
			}
		}
		out = append(out, neCandidate{song: s, titleRank: tr, artistRank: artistRank, durRank: durRank, variantRank: variantRank, diff: diff, index: idx})
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.titleRank != b.titleRank {
			return a.titleRank < b.titleRank
		}
		if a.artistRank != b.artistRank {
			return a.artistRank < b.artistRank
		}
		if a.variantRank != b.variantRank {
			return a.variantRank < b.variantRank
		}
		if a.durRank != b.durRank {
			return a.durRank < b.durRank
		}
		da, db := a.diff, b.diff
		if da < 0 {
			da = 1 << 60
		}
		if db < 0 {
			db = 1 << 60
		}
		if da != db {
			return da < db
		}
		return a.index < b.index
	})
	return out
}

var neQuotePairs = [][2]string{
	{"《", "》"}, {"〈", "〉"}, {"<", ">"}, {"＜", "＞"},
	{"「", "」"}, {"『", "』"}, {"“", "”"}, {"‘", "’"}, {"\"", "\""}, {"'", "'"},
}

var neNoiseQuoted = map[string]bool{
	"高清": true, "无损": true, "mv": true, "4k": true, "8k": true, "hi-res": true, "hires": true,
	"纯音乐": true, "完整版": true, "官方": true, "演唱会": true, "现场": true, "live": true,
	"伴奏": true, "翻唱": true, "动态歌词": true, "歌词版": true, "1080p": true, "720p": true,
	"超清": true, "重制": true, "remix": true, "dj": true, "钢琴版": true, "钢琴": true,
}

// extractQuotedNames 提取标题中被书名号、尖括号、各种引号包裹的名称（用于网易云无匹配时的逐个兜底搜索）。
func extractQuotedNames(raw string) []string {
	seen := map[string]bool{}
	var out []string
	for _, pr := range neQuotePairs {
		rest := raw
		for len(out) < 8 {
			i := strings.Index(rest, pr[0])
			if i < 0 {
				break
			}
			rest = rest[i+len(pr[0]):]
			j := strings.Index(rest, pr[1])
			if j < 0 {
				break
			}
			name := strings.TrimSpace(rest[:j])
			rest = rest[j+len(pr[1]):]
			if name == "" {
				continue
			}
			runes := []rune(name)
			if len(runes) < 2 || len(runes) > 60 {
				continue
			}
			key := neCompactKey(name)
			if key == "" || seen[key] || neNoiseQuoted[strings.ToLower(strings.TrimSpace(name))] {
				continue
			}
			seen[key] = true
			out = append(out, name)
		}
	}
	return out
}

func neCandidateLabel(s neSong) string {
	name := strings.TrimSpace(s.Name)
	artist := strings.TrimSpace(s.artistNames())
	label := name
	if artist != "" {
		label = name + " - " + artist
	}
	runes := []rune(label)
	if len(runes) > 40 {
		label = string(runes[:40]) + "…"
	}
	return label
}

// ---------- 歌词解析 ----------

var neCreditRe = regexp.MustCompile("(?i)^\\s*(作词|作曲|编曲|制作人|制作|监制|混音|母带|录音|和声|出品|发行|填词|谱曲|词|曲|op|sp|lyrics|lyricist|composer|arranger|producer|written by)\\s*[:：]")
var nePureLineRe = regexp.MustCompile("^\\s*(纯音乐[，,]?\\s*请欣赏|此歌曲为没有填词的纯音乐)")

var neCreditParts = []string{"作词", "作曲", "编曲", "录音", "混音", "母带", "制作", "监制", "和声", "吉他", "贝斯", "键盘", "弦乐", "出品", "发行", "版权", "统筹", "策划", "企划", "鸣谢", "配唱", "人声", "填词", "谱曲"}

func isNeteaseCreditLine(text string) bool {
	t := strings.TrimSpace(text)
	if t == "" {
		return false
	}
	if neCreditRe.MatchString(t) || nePureLineRe.MatchString(t) {
		return true
	}
	head := t
	i := strings.IndexAny(t, ":：")
	if i <= 0 {
		return false
	}
	head = strings.TrimSpace(t[:i])
	if len([]rune(head)) > 12 {
		return false
	}
	for _, part := range neCreditParts {
		if strings.Contains(head, part) {
			return true
		}
	}
	return false
}

// parseYRC 解析网易云逐字 YRC：每行 [行开始ms,行时长ms](字开始ms,字时长ms,0)字...
func parseYRC(s string) []LyricLine {
	var lines []LyricLine
	for _, raw := range strings.Split(s, "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if line == "" || !strings.HasPrefix(line, "[") {
			continue
		}
		closeIdx := strings.Index(line, "]")
		if closeIdx < 0 {
			continue
		}
		timing := strings.TrimSpace(line[1:closeIdx])
		parts := strings.Split(timing, ",")
		if len(parts) < 2 {
			continue
		}
		start, err1 := strconv.ParseInt(strings.TrimSpace(parts[0]), 10, 64)
		dur, err2 := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		rest := line[closeIdx+1:]
		var words []Word
		for strings.TrimSpace(rest) != "" {
			rest = strings.TrimLeft(rest, " \t")
			if !strings.HasPrefix(rest, "(") {
				break
			}
			cp := strings.Index(rest, ")")
			if cp < 0 {
				break
			}
			nums := strings.Split(rest[1:cp], ",")
			if len(nums) < 2 {
				break
			}
			ws, e1 := strconv.ParseInt(strings.TrimSpace(nums[0]), 10, 64)
			wd, e2 := strconv.ParseInt(strings.TrimSpace(nums[1]), 10, 64)
			if e1 != nil || e2 != nil {
				break
			}
			after := rest[cp+1:]
			next := strings.Index(after, "(")
			var text string
			if next < 0 {
				text = after
				rest = ""
			} else {
				text = after[:next]
				rest = after[next:]
			}
			words = append(words, Word{T: ws, D: wd, Text: text})
		}
		if len(words) == 0 {
			continue
		}
		var tb strings.Builder
		for _, w := range words {
			tb.WriteString(w.Text)
		}
		text := strings.TrimSpace(tb.String())
		if text == "" || isNeteaseCreditLine(text) {
			continue
		}
		end := start + dur
		for _, w := range words {
			if w.T+w.D > end {
				end = w.T + w.D
			}
		}
		if end <= start {
			end = start + 1
		}
		lines = append(lines, LyricLine{Start: start, End: end, Text: text, Words: words})
	}
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].Start < lines[j].Start })
	return lines
}

var neLRCTimeRe = regexp.MustCompile("\\[(\\d{1,3}):(\\d{1,2})(?:[.:](\\d{1,3}))?\\]")
var neLRCWordRe = regexp.MustCompile("<(\\d{1,3}):(\\d{1,2})(?:[.:](\\d{1,3}))?>")

func neTagMs(min, sec, frac string) int64 {
	var ms int64
	switch len(frac) {
	case 1:
		ms = int64(frac[0]-'0') * 100
	case 2:
		ms = int64((frac[0]-'0')*10+(frac[1]-'0')) * 10
	case 3:
		ms = int64(frac[0]-'0')*100 + int64(frac[1]-'0')*10 + int64(frac[2]-'0')
	}
	m, _ := strconv.ParseInt(min, 10, 64)
	s, _ := strconv.ParseInt(sec, 10, 64)
	return m*60000 + s*1000 + ms
}

func parseLRC(s string) []LyricLine {
	type entry struct {
		ms   int64
		text string
		idx  int
	}
	var entries []entry
	idx := 0
	for _, raw := range strings.Split(s, "\n") {
		line := strings.TrimRight(raw, "\r")
		loc := neLRCTimeRe.FindAllStringSubmatchIndex(line, -1)
		if loc == nil {
			continue
		}
		text := neLRCTimeRe.ReplaceAllString(line, "")
		text = strings.TrimSpace(text)
		if text == "" || isNeteaseCreditLine(text) {
			continue
		}
		for _, l := range loc {
			ms := neTagMs(line[l[2]:l[3]], line[l[4]:l[5]], func() string {
				if l[6] >= 0 {
					return line[l[6]:l[7]]
				}
				return ""
			}())
			entries = append(entries, entry{ms: ms, text: text, idx: idx})
			idx++
		}
	}
	if len(entries) == 0 {
		return nil
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].ms != entries[j].ms {
			return entries[i].ms < entries[j].ms
		}
		return entries[i].idx < entries[j].idx
	})
	// 同一时间戳去重
	dedup := entries[:0]
	for _, e := range entries {
		if len(dedup) > 0 && dedup[len(dedup)-1].ms == e.ms {
			continue
		}
		dedup = append(dedup, e)
	}
	entries = dedup
	lines := make([]LyricLine, 0, len(entries))
	for i, e := range entries {
		start := e.ms
		end := start + 5000
		if i+1 < len(entries) {
			end = entries[i+1].ms
		}
		if end <= start {
			end = start + 500
		}
		var words []Word
		lineText := e.text
		// 增强 LRC 词标签 <mm:ss.xx>
		tags := neLRCWordRe.FindAllStringSubmatchIndex(e.text, -1)
		if len(tags) > 0 {
			lineText = strings.TrimSpace(neLRCWordRe.ReplaceAllString(e.text, ""))
			tagMs := func(tag []int) int64 {
				frac := ""
				if tag[6] >= 0 {
					frac = e.text[tag[6]:tag[7]]
				}
				return neTagMs(e.text[tag[2]:tag[3]], e.text[tag[4]:tag[5]], frac)
			}
			// 第一个标签之前的文字归到行首
			first := tags[0]
			lead := strings.TrimSpace(e.text[:first[0]])
			if lead != "" {
				words = append(words, Word{T: start, D: maxInt64(tagMs(first)-start, 1), Text: lead})
			}
			for j, tag := range tags {
				tms := tagMs(tag)
				segStart := tag[1]
				segEnd := len(e.text)
				if j+1 < len(tags) {
					segEnd = tags[j+1][0]
				}
				wt := e.text[segStart:segEnd]
				if wt == "" {
					continue
				}
				we := end
				if j+1 < len(tags) {
					we = tagMs(tags[j+1])
					if we < tms {
						we = tms
					}
				}
				words = append(words, Word{T: tms, D: maxInt64(we-tms, 1), Text: wt})
			}
		}
		lines = append(lines, LyricLine{Start: start, End: end, Text: lineText, Words: words})
	}
	return lines
}

func linesHaveWords(lines []LyricLine) bool {
	for _, l := range lines {
		if len(l.Words) > 0 {
			return true
		}
	}
	return false
}

func parseNeteaseLyricsFor(resp *neLyricResp, cand neSong, priority int) []LyricTrack {
	if resp == nil || resp.PureMusic {
		return nil
	}
	label := neCandidateLabel(cand)
	var tracks []LyricTrack
	if yLines := parseYRC(resp.YRC.Lyric); len(yLines) > 0 {
		tracks = append(tracks, LyricTrack{
			ID: fmt.Sprintf("netease-yrc-%d", cand.ID), Source: "网易云音乐 · 逐字 · " + label,
			Kind: "word", Priority: priority, Lines: yLines,
		})
	}
	if lLines := parseLRC(resp.LRC.Lyric); len(lLines) > 0 {
		kind := "line"
		source := "网易云音乐 · 逐行 · " + label
		id := fmt.Sprintf("netease-lrc-%d", cand.ID)
		if linesHaveWords(lLines) {
			kind = "word"
			source = "网易云音乐 · 逐字（LRC） · " + label
			id = fmt.Sprintf("netease-lrc-word-%d", cand.ID)
		}
		tracks = append(tracks, LyricTrack{ID: id, Source: source, Kind: kind, Priority: priority, Lines: lLines})
	}
	return tracks
}

// ---------- 提供者入口 ----------

func dedupeCandidates(in []neCandidate) []neCandidate {
	seen := map[int64]bool{}
	out := make([]neCandidate, 0, len(in))
	for _, c := range in {
		if c.song.ID == 0 || seen[c.song.ID] {
			continue
		}
		seen[c.song.ID] = true
		out = append(out, c)
	}
	return out
}

func (p *neteaseProvider) fetchTracks(ctx context.Context, cands []neCandidate) (tracks []LyricTrack, fetchErr error) {
	anyLyricOK := false
	fetched := 0
	for idx, cand := range cands {
		if fetched >= 4 {
			break
		}
		resp, err := p.fetchLyricByID(ctx, cand.song.ID)
		if err != nil {
			fetchErr = err
			continue
		}
		anyLyricOK = true
		ts := parseNeteaseLyricsFor(resp, cand.song, idx)
		// 网易云只有逐行、没有逐字时，尝试 AMLL TTML DB 补充逐字来源（同一网易云 ID）。
		if !tracksHaveWord(ts) {
			if amll := p.fetchAMLLTTML(ctx, cand.song.ID); len(amll) > 0 {
				ts = append(ts, LyricTrack{
					ID: fmt.Sprintf("amll-%d", cand.song.ID), Source: "AMLL TTML DB · 逐字 · " + neCandidateLabel(cand.song),
					Kind: "word", Priority: idx, Lines: amll,
				})
			}
		}
		if len(ts) > 0 {
			tracks = append(tracks, ts...)
			fetched++
		}
	}
	if len(tracks) == 0 && fetchErr != nil && !anyLyricOK {
		return nil, fetchErr
	}
	return tracks, nil
}

func tracksHaveWord(tracks []LyricTrack) bool {
	for _, t := range tracks {
		if t.Kind == "word" && len(t.Lines) > 0 && linesHaveWords(t.Lines) {
			return true
		}
	}
	return false
}

func dedupeNeSongs(in []neSong) []neSong {
	seen := map[int64]bool{}
	out := make([]neSong, 0, len(in))
	for _, s := range in {
		if s.ID == 0 || seen[s.ID] {
			continue
		}
		seen[s.ID] = true
		out = append(out, s)
	}
	return out
}

func (p *neteaseProvider) Fetch(ctx context.Context, song *Song) ([]LyricTrack, error) {
	qs := buildLyricQuerySet(song)
	q := qs.Meta
	if len(qs.Queries) == 0 {
		return nil, nil
	}
	var songs []neSong
	var lastErr error
	anySearchOK := false
	for _, sq := range qs.Queries {
		got, err := p.search(ctx, sq.Text)
		if err != nil {
			lastErr = err
			continue
		}
		anySearchOK = true
		songs = append(songs, got...)
		songs = dedupeNeSongs(songs)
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
	tryFetch := func(cands []neCandidate) ([]LyricTrack, error) {
		if len(cands) > 8 {
			cands = cands[:8]
		}
		if len(cands) == 0 {
			return nil, nil
		}
		return p.fetchTracks(ctx, cands)
	}
	// 先走严格匹配；若没有可用歌词，再从同一批全量搜索结果中放宽匹配。
	ranked := neRankSongs(songs, q, song.DurationMs)
	if tracks, err := tryFetch(ranked); len(tracks) > 0 {
		return tracks, nil
	} else if err != nil {
		lastErr = err
	}
	fallback := neRankFallbackSongs(songs, q, song.DurationMs)
	if tracks, err := tryFetch(fallback); len(tracks) > 0 {
		return tracks, nil
	} else if err != nil {
		lastErr = err
	}
	if anySearchOK {
		return nil, nil
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, nil
}
