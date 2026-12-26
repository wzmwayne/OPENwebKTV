package main

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Bilibili 无登录接口（参考 ~/date/vidlink 的 B 站提取器实现）：
// 搜索：x/web-interface/search/type（非签名，失败回退 WBI 签名）
// 取流：x/player/playurl（非签名 + try_look=1，失败回退 WBI 签名），DASH 选 720P 及以下 H.264 优先。
const (
	biliAPIView       = "https://api.bilibili.com/x/web-interface/view"
	biliAPISearch     = "https://api.bilibili.com/x/web-interface/search/type"
	biliAPISearchWBI  = "https://api.bilibili.com/x/web-interface/wbi/search/type"
	biliAPIPlayURL    = "https://api.bilibili.com/x/player/playurl"
	biliAPIPlayURLWBI = "https://api.bilibili.com/x/player/wbi/playurl"
	biliAPINav        = "https://api.bilibili.com/x/web-interface/nav"
	biliUA            = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
	biliReferer       = "https://www.bilibili.com/"
	biliQuality       = 64 // 720P
	biliMaxHeight     = 720
)

type biliAPIError struct {
	Code    int
	Message string
}

func (e *biliAPIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("B站接口返回 code=%d", e.Code)
	}
	return fmt.Sprintf("B站接口返回 code=%d: %s", e.Code, e.Message)
}

type biliClient struct {
	api *http.Client
	dl  *http.Client

	mu     sync.Mutex
	wbiImg string
	wbiSub string
	wbiAt  time.Time
}

func newBiliClient(cfg Config) *biliClient {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	return &biliClient{
		api: &http.Client{Timeout: 20 * time.Second, Transport: tr},
		dl:  &http.Client{Timeout: 0, Transport: tr},
	}
}

func (c *biliClient) newRequest(ctx context.Context, method, rawURL string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", biliUA)
	req.Header.Set("Referer", biliReferer)
	req.Header.Set("Origin", "https://www.bilibili.com")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	return req, nil
}

func (c *biliClient) getBytes(ctx context.Context, rawURL string) ([]byte, error) {
	req, err := c.newRequest(ctx, http.MethodGet, rawURL)
	if err != nil {
		return nil, err
	}
	resp, err := c.api.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("B站 HTTP %d", resp.StatusCode)
	}
	return body, nil
}

// ---------- 搜索 ----------

type biliSearchItem struct {
	Type        string          `json:"type"`
	BVID        string          `json:"bvid"`
	Aid         int64           `json:"aid"`
	Title       string          `json:"title"`
	Author      string          `json:"author"`
	Mid         int64           `json:"mid"`
	Duration    json.RawMessage `json:"duration"`
	Description string          `json:"description"`
	Pic         string          `json:"pic"`
	Pubdate     int64           `json:"pubdate"`
}

type biliSearchResponse struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    struct {
		NumResults int              `json:"numResults"`
		Result     []biliSearchItem `json:"result"`
	} `json:"data"`
}

var biliHTMLTagRe = regexp.MustCompile(`<[^>]*>`)

func cleanBiliText(s string) string {
	return strings.TrimSpace(html.UnescapeString(biliHTMLTagRe.ReplaceAllString(s, "")))
}

func cleanBiliTitle(s string) string {
	return sanitizeDisplayText(cleanBiliText(s))
}

func parseBiliDuration(raw json.RawMessage) int64 {
	if len(raw) == 0 {
		return 0
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		s = strings.TrimSpace(s)
		if s == "" {
			return 0
		}
		if strings.Contains(s, ":") {
			var total float64
			for _, part := range strings.Split(s, ":") {
				f, err := strconv.ParseFloat(strings.TrimSpace(part), 64)
				if err != nil {
					return 0
				}
				total = total*60 + f
			}
			return int64(total * 1000)
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return int64(f * 1000)
		}
		return 0
	}
	var n float64
	if err := json.Unmarshal(raw, &n); err == nil {
		return int64(n * 1000)
	}
	return 0
}

func parseBiliSearch(body []byte) ([]SearchResult, error) {
	var resp biliSearchResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("B站搜索响应解析失败: %w", err)
	}
	if resp.Code != 0 {
		return nil, &biliAPIError{Code: resp.Code, Message: resp.Message}
	}
	out := make([]SearchResult, 0, len(resp.Data.Result))
	for _, it := range resp.Data.Result {
		if it.BVID == "" {
			continue
		}
		out = append(out, SearchResult{
			ID:         it.BVID,
			Title:      cleanBiliTitle(it.Title),
			Artist:     strings.TrimSpace(it.Author),
			DurationMs: parseBiliDuration(it.Duration),
			Source:     "bilibili",
			Cover:      normalizeBiliURL(it.Pic),
		})
	}
	return out, nil
}

func (c *biliClient) Search(ctx context.Context, query string, page int) ([]SearchResult, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return []SearchResult{}, nil
	}
	if page < 1 {
		page = 1
	}
	params := url.Values{}
	params.Set("search_type", "video")
	params.Set("keyword", q)
	params.Set("page", strconv.Itoa(page))
	params.Set("page_size", "20")
	params.Set("order", "totalrank")
	body, err := c.getBytes(ctx, biliAPISearch+"?"+params.Encode())
	if err == nil {
		if res, perr := parseBiliSearch(body); perr == nil {
			return res, nil
		} else {
			err = perr
		}
	}
	signed, serr := c.wbiSign(ctx, params)
	if serr != nil {
		return nil, err
	}
	body2, err2 := c.getBytes(ctx, biliAPISearchWBI+"?"+signed)
	if err2 != nil {
		return nil, err2
	}
	res, err2 := parseBiliSearch(body2)
	if err2 != nil {
		return nil, err2
	}
	return res, nil
}

// ---------- WBI 签名（参考 vidlink internal/sign/wbi） ----------

var wbiMixinEncTab = [64]int{
	46, 47, 18, 2, 53, 8, 23, 32, 15, 50, 10, 31, 58, 3, 45, 35, 27, 43, 5, 49,
	33, 9, 42, 19, 29, 28, 14, 39, 12, 38, 41, 13, 37, 48, 7, 16, 24, 55, 40,
	61, 26, 17, 0, 1, 60, 51, 30, 4, 22, 25, 54, 21, 56, 59, 6, 63, 57, 62, 11,
	36, 20, 34, 44, 52,
}

func wbiMixinKey(img, sub string) string {
	raw := img + sub
	var b [32]byte
	for i := range b {
		idx := wbiMixinEncTab[i]
		if idx >= len(raw) {
			return ""
		}
		b[i] = raw[idx]
	}
	return string(b[:])
}

func wbiKeyFromURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if i := strings.IndexAny(raw, "?#"); i >= 0 {
		raw = raw[:i]
	}
	raw = strings.TrimRight(raw, "/")
	base := path.Base(raw)
	return strings.TrimSuffix(base, path.Ext(base))
}

func (c *biliClient) wbiKeys(ctx context.Context) (string, string, error) {
	c.mu.Lock()
	if c.wbiImg != "" && c.wbiSub != "" && time.Since(c.wbiAt) < 6*time.Hour {
		img, sub := c.wbiImg, c.wbiSub
		c.mu.Unlock()
		return img, sub, nil
	}
	c.mu.Unlock()
	body, err := c.getBytes(ctx, biliAPINav)
	if err != nil {
		return "", "", err
	}
	var resp struct {
		Data struct {
			WbiImg struct {
				ImgURL string `json:"img_url"`
				SubURL string `json:"sub_url"`
			} `json:"wbi_img"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", "", err
	}
	img := wbiKeyFromURL(resp.Data.WbiImg.ImgURL)
	sub := wbiKeyFromURL(resp.Data.WbiImg.SubURL)
	if img == "" || sub == "" {
		return "", "", errors.New("B站 nav 未返回 WBI 密钥")
	}
	c.mu.Lock()
	c.wbiImg, c.wbiSub, c.wbiAt = img, sub, time.Now()
	c.mu.Unlock()
	return img, sub, nil
}

func (c *biliClient) wbiSign(ctx context.Context, params url.Values) (string, error) {
	img, sub, err := c.wbiKeys(ctx)
	if err != nil {
		return "", err
	}
	mixin := wbiMixinKey(img, sub)
	if mixin == "" {
		return "", errors.New("WBI mixin key 为空")
	}
	cleaned := make(url.Values, len(params)+2)
	for k, vs := range params {
		for _, v := range vs {
			cleaned.Add(k, stripWBIValue(v))
		}
	}
	cleaned.Set("wts", strconv.FormatInt(time.Now().Unix(), 10))
	keys := make([]string, 0, len(cleaned))
	for k := range cleaned {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		vals := append([]string(nil), cleaned[k]...)
		sort.Strings(vals)
		for _, v := range vals {
			if b.Len() > 0 {
				b.WriteByte('&')
			}
			b.WriteString(wbiEncode(k))
			b.WriteByte('=')
			b.WriteString(wbiEncode(v))
		}
	}
	query := b.String()
	sum := md5.Sum([]byte(query + mixin))
	return query + "&w_rid=" + hex.EncodeToString(sum[:]), nil
}

func stripWBIValue(s string) string {
	if !strings.ContainsAny(s, "!'()*") {
		return s
	}
	return strings.NewReplacer("!", "", "'", "", "(", "", ")", "", "*", "").Replace(s)
}

func wbiEncode(s string) string {
	const upperhex = "0123456789ABCDEF"
	var b strings.Builder
	b.Grow(len(s) + 8)
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') {
			b.WriteByte(ch)
			continue
		}
		switch ch {
		case '-', '_', '.', '!', '~', '*', '\'', '(', ')':
			b.WriteByte(ch)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(upperhex[ch>>4])
		b.WriteByte(upperhex[ch&0x0f])
	}
	return b.String()
}

// ---------- 视频信息与取流 ----------

type biliPage struct {
	CID      int64  `json:"cid"`
	Page     int    `json:"page"`
	Part     string `json:"part"`
	Duration int64  `json:"duration"`
}

type biliView struct {
	BVID     string `json:"bvid"`
	AID      int64  `json:"aid"`
	CID      int64  `json:"cid"`
	Title    string `json:"title"`
	Duration int64  `json:"duration"`
	Owner    struct {
		Name string `json:"name"`
	} `json:"owner"`
	Pages []biliPage `json:"pages"`
}

func (c *biliClient) fetchView(ctx context.Context, id string) (*biliView, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, errors.New("B站视频 ID 为空")
	}
	params := url.Values{}
	low := strings.ToLower(id)
	switch {
	case strings.HasPrefix(low, "bv"):
		params.Set("bvid", id)
	case strings.HasPrefix(low, "av"):
		params.Set("aid", id[2:])
	default:
		if _, err := strconv.ParseInt(id, 10, 64); err == nil {
			params.Set("aid", id)
		} else {
			params.Set("bvid", id)
		}
	}
	body, err := c.getBytes(ctx, biliAPIView+"?"+params.Encode())
	if err != nil {
		return nil, err
	}
	var resp struct {
		Code    int      `json:"code"`
		Message string   `json:"message"`
		Data    biliView `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("B站视频信息解析失败: %w", err)
	}
	if resp.Code != 0 {
		return nil, &biliAPIError{Code: resp.Code, Message: resp.Message}
	}
	if resp.Data.BVID == "" && resp.Data.AID == 0 {
		return nil, errors.New("B站视频不存在")
	}
	return &resp.Data, nil
}

type biliStream struct {
	ID           int      `json:"id"`
	BaseURL      string   `json:"baseUrl"`
	BaseURLAlt   string   `json:"base_url"`
	BackupURL    []string `json:"backupUrl"`
	BackupURLAlt []string `json:"backup_url"`
	Bandwidth    int64    `json:"bandwidth"`
	Width        int      `json:"width"`
	Height       int      `json:"height"`
	Codecid      int      `json:"codecid"`
	Codecs       string   `json:"codecs"`
	MimeType     string   `json:"mimeType"`
}

func (s biliStream) urls() []string {
	out := make([]string, 0, 4)
	add := func(u string) {
		u = normalizeBiliURL(strings.TrimSpace(u))
		if u == "" {
			return
		}
		for _, x := range out {
			if x == u {
				return
			}
		}
		out = append(out, u)
	}
	add(s.BaseURL)
	add(s.BaseURLAlt)
	for _, u := range s.BackupURL {
		add(u)
	}
	for _, u := range s.BackupURLAlt {
		add(u)
	}
	return out
}

func isAvcStream(s biliStream) bool {
	c := strings.ToLower(s.Codecs)
	return s.Codecid == 7 || strings.HasPrefix(c, "avc") || strings.HasPrefix(c, "h264")
}

type biliDASH struct {
	Video []biliStream `json:"video"`
	Audio []biliStream `json:"audio"`
}

type biliDurl struct {
	URL       string   `json:"url"`
	BackupURL []string `json:"backup_url"`
	Length    int64    `json:"length"`
	Size      int64    `json:"size"`
}

type biliPlayData struct {
	Quality int        `json:"quality"`
	DASH    *biliDASH  `json:"dash"`
	Durl    []biliDurl `json:"durl"`
}

func (p *biliPlayData) hasStreams() bool {
	if p == nil {
		return false
	}
	if p.DASH != nil && len(p.DASH.Video) > 0 {
		return true
	}
	return len(p.Durl) > 0
}

func (c *biliClient) fetchPlayURL(ctx context.Context, bvid string, aid, cid int64) (*biliPlayData, error) {
	params := url.Values{}
	if bvid != "" {
		params.Set("bvid", bvid)
	}
	if aid != 0 {
		params.Set("avid", strconv.FormatInt(aid, 10))
	}
	params.Set("cid", strconv.FormatInt(cid, 10))
	params.Set("qn", strconv.Itoa(biliQuality))
	params.Set("fnval", "4048")
	params.Set("fnver", "0")
	params.Set("otype", "json")
	params.Set("fourk", "1")
	params.Set("platform", "pc")
	params.Set("try_look", "1")
	try := func(rawURL string) (*biliPlayData, error) {
		body, err := c.getBytes(ctx, rawURL)
		if err != nil {
			return nil, err
		}
		var resp struct {
			Code    int          `json:"code"`
			Message string       `json:"message"`
			Data    biliPlayData `json:"data"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			return nil, fmt.Errorf("B站 playurl 解析失败: %w", err)
		}
		if resp.Code != 0 {
			return nil, &biliAPIError{Code: resp.Code, Message: resp.Message}
		}
		return &resp.Data, nil
	}
	p, err := try(biliAPIPlayURL + "?" + params.Encode())
	if err == nil && p.hasStreams() {
		return p, nil
	}
	signed, serr := c.wbiSign(ctx, params)
	if serr != nil {
		if err != nil {
			return nil, err
		}
		return nil, serr
	}
	p2, err2 := try(biliAPIPlayURLWBI + "?" + signed)
	if err2 != nil {
		if err != nil {
			return nil, err
		}
		return nil, err2
	}
	if !p2.hasStreams() {
		return nil, errors.New("B站 playurl 未返回可用视频流（可能需要登录/付费/地区限制）")
	}
	return p2, nil
}

func chooseVideoStream(videos []biliStream) (biliStream, bool) {
	cands := make([]biliStream, 0, len(videos))
	for _, v := range videos {
		if v.Height > 0 && v.Height <= biliMaxHeight && len(v.urls()) > 0 {
			cands = append(cands, v)
		}
	}
	if len(cands) == 0 {
		return biliStream{}, false
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].Height != cands[j].Height {
			return cands[i].Height > cands[j].Height
		}
		ai, aj := isAvcStream(cands[i]), isAvcStream(cands[j])
		if ai != aj {
			return ai
		}
		return cands[i].Bandwidth > cands[j].Bandwidth
	})
	return cands[0], true
}

func chooseAudioStream(audios []biliStream) (biliStream, bool) {
	cands := make([]biliStream, 0, len(audios))
	for _, a := range audios {
		if len(a.urls()) > 0 {
			cands = append(cands, a)
		}
	}
	if len(cands) == 0 {
		return biliStream{}, false
	}
	sort.SliceStable(cands, func(i, j int) bool {
		ai := strings.HasPrefix(strings.ToLower(cands[i].Codecs), "mp4a")
		aj := strings.HasPrefix(strings.ToLower(cands[j].Codecs), "mp4a")
		if ai != aj {
			return ai
		}
		return cands[i].Bandwidth > cands[j].Bandwidth
	})
	return cands[0], true
}

func normalizeBiliURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "//") {
		return "https:" + raw
	}
	if strings.HasPrefix(raw, "http://") {
		return "https://" + strings.TrimPrefix(raw, "http://")
	}
	return raw
}

func (c *biliClient) download(ctx context.Context, urls []string, dst string, onProgress func(done, total int64)) error {
	var lastErr error
	for _, rawURL := range urls {
		req, err := c.newRequest(ctx, http.MethodGet, rawURL)
		if err != nil {
			lastErr = err
			continue
		}
		resp, err := c.dl.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			resp.Body.Close()
			lastErr = fmt.Errorf("下载 HTTP %d", resp.StatusCode)
			continue
		}
		f, err := os.Create(dst)
		if err != nil {
			resp.Body.Close()
			return err
		}
		cw := &progressWriter{w: f, total: resp.ContentLength, cb: onProgress}
		_, cpErr := io.Copy(cw, resp.Body)
		closeErr := f.Close()
		resp.Body.Close()
		if cpErr != nil {
			os.Remove(dst)
			lastErr = cpErr
			continue
		}
		if closeErr != nil {
			os.Remove(dst)
			lastErr = closeErr
			continue
		}
		if onProgress != nil && resp.ContentLength > 0 {
			onProgress(resp.ContentLength, resp.ContentLength)
		}
		return nil
	}
	if lastErr == nil {
		lastErr = errors.New("没有可用的媒体流地址")
	}
	return lastErr
}

type progressWriter struct {
	w     io.Writer
	done  int64
	total int64
	cb    func(done, total int64)
	last  time.Time
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	if n > 0 {
		p.done += int64(n)
		now := time.Now()
		if p.cb != nil && now.Sub(p.last) >= 200*time.Millisecond {
			p.last = now
			p.cb(p.done, p.total)
		}
	}
	return n, err
}

type bilibiliMVSource struct {
	cfg    Config
	client *biliClient
}

func (bilibiliMVSource) Name() string { return "bilibili" }

// chooseBiliPageCID 选择指定分 P 的 cid；分 P 不存在时回退到 P1。
func chooseBiliPageCID(view *biliView, wantPage int) int64 {
	if view == nil {
		return 0
	}
	if wantPage <= 0 {
		wantPage = 1
	}
	if len(view.Pages) == 0 {
		return view.CID
	}
	for i, pg := range view.Pages {
		page := pg.Page
		if page == 0 {
			page = i + 1
		}
		if page == wantPage && pg.CID != 0 {
			return pg.CID
		}
	}
	for _, pg := range view.Pages {
		if pg.CID != 0 {
			return pg.CID
		}
	}
	return view.CID
}

// FetchMVInfo 返回 B 站视频的分 P 列表与各分 P 时长。
func (s bilibiliMVSource) FetchMVInfo(ctx context.Context, bvid string) (MVInfo, error) {
	client := s.client
	if client == nil {
		client = newBiliClient(s.cfg)
	}
	apiCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	view, err := client.fetchView(apiCtx, bvid)
	if err != nil {
		return MVInfo{}, fmt.Errorf("B站视频信息获取失败: %w", err)
	}
	info := MVInfo{DurationMs: view.Duration * 1000}
	for i, pg := range view.Pages {
		page := pg.Page
		if page == 0 {
			page = i + 1
		}
		dur := pg.Duration * 1000
		if dur <= 0 {
			dur = info.DurationMs
		}
		info.Pages = append(info.Pages, MVPage{Page: page, CID: pg.CID, Part: strings.TrimSpace(pg.Part), DurationMs: dur})
	}
	if len(info.Pages) == 0 && view.CID != 0 {
		info.Pages = []MVPage{{Page: 1, CID: view.CID, DurationMs: info.DurationMs}}
	}
	return info, nil
}

func (s bilibiliMVSource) FetchMV(ctx context.Context, song *Song, outPath string, progress func(MVProgress)) error {
	report := func(stage string, pct int) {
		if progress != nil {
			progress(MVProgress{Stage: stage, Percent: pct})
		}
	}
	report("解析 B 站视频", 1)
	if song == nil {
		return errors.New("song 为空")
	}
	if abs, err := filepath.Abs(outPath); err == nil {
		outPath = abs
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	client := s.client
	if client == nil {
		client = newBiliClient(s.cfg)
	}
	apiCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	view, err := client.fetchView(apiCtx, song.ID)
	cancel()
	if err != nil {
		return fmt.Errorf("B站视频信息获取失败: %w", err)
	}
	cid := chooseBiliPageCID(view, songPageNumber(song))
	if cid == 0 {
		return errors.New("B站视频信息缺少 cid")
	}
	report("解析 B 站视频", 3)
	apiCtx2, cancel2 := context.WithTimeout(ctx, 20*time.Second)
	play, err := client.fetchPlayURL(apiCtx2, view.BVID, view.AID, cid)
	cancel2()
	if err != nil {
		return fmt.Errorf("B站播放地址获取失败: %w", err)
	}
	report("获取播放地址完成", 5)
	workDir, err := os.MkdirTemp("", "owk-bili-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(workDir)
	dlCtx, dlCancel := context.WithTimeout(ctx, 10*time.Minute)
	defer dlCancel()
	if play.DASH != nil && len(play.DASH.Video) > 0 {
		v, ok := chooseVideoStream(play.DASH.Video)
		if !ok {
			return errors.New("B站未返回 720P 及以下可用视频流（可能受登录/付费/地区限制）")
		}
		vPath := filepath.Join(workDir, "video.m4s")
		report("下载视频流", 5)
		if err := client.download(dlCtx, v.urls(), vPath, func(done, total int64) {
			if total > 0 {
				report("下载视频流", 5+int(done*55/total))
			} else {
				report("下载视频流", 30)
			}
		}); err != nil {
			return fmt.Errorf("B站视频流下载失败: %w", err)
		}
		report("下载视频流完成", 60)
		args := []string{"-y", "-hide_banner", "-loglevel", "error", "-i", vPath}
		if a, ok := chooseAudioStream(play.DASH.Audio); ok {
			aPath := filepath.Join(workDir, "audio.m4s")
			if err := client.download(dlCtx, a.urls(), aPath, func(done, total int64) {
				if total > 0 {
					report("下载音频流", 60+int(done*32/total))
				} else {
					report("下载音频流", 75)
				}
			}); err != nil {
				return fmt.Errorf("B站音频流下载失败: %w", err)
			}
			report("下载音频流完成", 92)
			args = append(args, "-i", aPath, "-map", "0:v:0", "-map", "1:a:0")
		} else {
			args = append(args, "-map", "0:v:0")
		}
		args = append(args, "-c", "copy", "-movflags", "+faststart", outPath)
		report("混流音视频", 93)
		if err := runFFmpegCmd(s.cfg, workDir, args...); err != nil {
			return fmt.Errorf("B站音视频混流失败: %w", err)
		}
		report("混流完成", 100)
		if st, err := os.Stat(outPath); err != nil || st.Size() == 0 {
			return errors.New("B站 MV 下载后文件为空")
		}
		return nil
	}
	if len(play.Durl) > 0 {
		urls := make([]string, 0, 4)
		for _, d := range play.Durl {
			if d.URL != "" {
				urls = append(urls, normalizeBiliURL(d.URL))
			}
			for _, u := range d.BackupURL {
				if u != "" {
					urls = append(urls, normalizeBiliURL(u))
				}
			}
		}
		if len(urls) == 0 {
			return errors.New("B站 durl 无可用地址")
		}
		tmpPath := filepath.Join(workDir, "single.mp4")
		if err := client.download(dlCtx, urls, tmpPath, func(done, total int64) {
			if total > 0 {
				report("下载视频", 5+int(done*85/total))
			} else {
				report("下载视频", 40)
			}
		}); err != nil {
			return fmt.Errorf("B站视频下载失败: %w", err)
		}
		report("封装视频", 93)
		args := []string{"-y", "-hide_banner", "-loglevel", "error", "-i", tmpPath, "-c", "copy", "-movflags", "+faststart", outPath}
		if err := runFFmpegCmd(s.cfg, workDir, args...); err != nil {
			return fmt.Errorf("B站视频封装失败: %w", err)
		}
		report("封装完成", 100)
		if st, err := os.Stat(outPath); err != nil || st.Size() == 0 {
			return errors.New("B站 MV 下载后文件为空")
		}
		return nil
	}
	return errors.New("B站 playurl 未返回可用视频流")
}
