package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type CtlState struct {
	Tab          string
	Query        string
	Results      []SearchResult
	Searching    bool
	SearchError  string
	DetailSong   string
	PreviewLyric string
}

type Ctl struct {
	ID            int
	Token         string
	State         CtlState
	LegalAccepted bool
	conns         map[*wsClient]struct{}
}

type LyricOption struct {
	ID             string      `json:"id"`
	Source         string      `json:"source"`
	Kind           string      `json:"kind"`
	HasWord        bool        `json:"hasWord"`
	OffsetMs       int64       `json:"offsetMs"`
	ManualOffsetMs int64       `json:"manualOffsetMs"`
	DiffMs         int64       `json:"diffMs"`
	EndMs          int64       `json:"endMs"`
	Rank           int         `json:"rank"`
	Lines          []LyricLine `json:"lines"`
	Auto           bool        `json:"auto"`
	Selected       bool        `json:"selected"`
}

type DetailView struct {
	SongID           string        `json:"songId"`
	Title            string        `json:"title"`
	Artist           string        `json:"artist"`
	DurationMs       int64         `json:"durationMs"`
	Page             int           `json:"page"`
	Pages            []MVPage      `json:"pages,omitempty"`
	Options          []LyricOption `json:"options"`
	AutoID           string        `json:"autoId"`
	SelectedTrackID  string        `json:"selectedTrackId"`
	SelectionSetting string        `json:"selectionSetting"`
	PreviewTrackID   string        `json:"previewTrackId"`
	MVStatus         string        `json:"mvStatus"`
	MVProgress       int           `json:"mvProgress,omitempty"`
	MVURL            string        `json:"mvUrl,omitempty"`
	MVError          string        `json:"mvError,omitempty"`
	LyricStatus      string        `json:"lyricStatus,omitempty"`
	InPlaylist       bool          `json:"inPlaylist"`
}

type PlaylistView struct {
	Index       int    `json:"index"`
	SongID      string `json:"songId"`
	Title       string `json:"title"`
	Artist      string `json:"artist"`
	DurationMs  int64  `json:"durationMs"`
	MediaStatus string `json:"mediaStatus"`
	MediaStage  string `json:"mediaStage,omitempty"`
	MediaError  string `json:"mediaError,omitempty"`
	Progress    int    `json:"progress"`
	FinalDurMs  int64  `json:"finalDurMs,omitempty"`
}

type CurrentView struct {
	SongID   string `json:"songId"`
	Title    string `json:"title"`
	Artist   string `json:"artist"`
	TrackID  string `json:"trackId"`
	Index    int    `json:"index"`
	FinalURL string `json:"finalUrl,omitempty"`
}

type PlayerView struct {
	Status          string       `json:"status"`
	PositionMs      int64        `json:"positionMs"`
	DurationMs      int64        `json:"durationMs"`
	MVMs            int64        `json:"mvMs"`
	IntroMs         int64        `json:"introMs"`
	QueueLen        int          `json:"queueLen"`
	Index           int          `json:"index"`
	Current         *CurrentView `json:"current"`
	MVConnected     bool         `json:"mvConnected"`
	MVBlocked       bool         `json:"mvBlocked"`
	PrepareStage    string       `json:"prepareStage,omitempty"`
	PrepareProgress int          `json:"prepareProgress"`
	Error           string       `json:"error,omitempty"`
}

type CtlSnapshot struct {
	Type          string         `json:"type"`
	CtlID         int            `json:"ctlId"`
	Tab           string         `json:"tab"`
	Query         string         `json:"query"`
	Results       []SearchResult `json:"results"`
	Searching     bool           `json:"searching"`
	SearchError   string         `json:"searchError,omitempty"`
	SearchSource  string         `json:"searchSource,omitempty"`
	LegalAccepted bool           `json:"legalAccepted"`
	Detail        *DetailView    `json:"detail"`
	Player        PlayerView     `json:"player"`
	Playlist      []PlaylistView `json:"playlist"`
}

type playerMsg struct {
	Type   string     `json:"type"`
	Player PlayerView `json:"player"`
}

type noticeMsg struct {
	Type  string `json:"type"`
	Text  string `json:"text"`
	Level string `json:"level"`
}

type mvLoadMsg struct {
	Type            string   `json:"type"`
	SongID          string   `json:"songId"`
	URL             string   `json:"url"`
	PositionMs      int64    `json:"positionMs"`
	Playing         bool     `json:"playing"`
	IntroMs         int64    `json:"introMs"`
	Title           string   `json:"title,omitempty"`
	IntroPlaylist   []string `json:"introPlaylist,omitempty"`
	IntroLegal      []string `json:"introLegal,omitempty"`
	IntroPrompt     string   `json:"introPrompt,omitempty"`
	QRURL           string   `json:"qrUrl,omitempty"`
	WatermarkTop    string   `json:"watermarkTop,omitempty"`
	WatermarkBottom string   `json:"watermarkBottom,omitempty"`
}

type ctlMsg struct {
	Type       string `json:"type"`
	Tab        string `json:"tab"`
	Query      string `json:"query"`
	SongID     string `json:"songId"`
	SourceID   string `json:"sourceId"`
	Index      *int   `json:"index"`
	Action     string `json:"action"`
	PositionMs int64  `json:"positionMs"`
	OffsetMs   int64  `json:"offsetMs"`
	Page       int    `json:"page"`
}

type persistedSong struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Artist      string   `json:"artist"`
	DurationMs  int64    `json:"durationMs"`
	Source      string   `json:"source"`
	SearchQuery string   `json:"searchQuery,omitempty"`
	Page        int      `json:"page,omitempty"`
	Pages       []MVPage `json:"pages,omitempty"`
	Cover       string   `json:"cover,omitempty"`
}

type persistState struct {
	NextCtlID     int                         `json:"nextCtlId"`
	Controllers   map[string]int              `json:"controllers"`
	Playlist      []string                    `json:"playlist"`
	LyricSel      map[string]string           `json:"lyricSel"`
	AutoLyricSel  map[string]string           `json:"autoLyricSel,omitempty"`
	LyricOrder    map[string][]string         `json:"lyricOrder,omitempty"`
	LyricOffsets  map[string]map[string]int64 `json:"lyricOffsets,omitempty"`
	LegalAccepted map[int]bool                `json:"legalAccepted,omitempty"`
	History       []string                    `json:"history,omitempty"`
	Songs         map[string]persistedSong    `json:"songs,omitempty"`
}

type mvClientState struct {
	positionMs int64
	playing    bool
	blocked    bool
	seen       bool
	lastSyncAt time.Time
}

const mvSyncThresholdMs int64 = 1000

type Core struct {
	mu            sync.Mutex
	cfg           Config
	cat           *Catalog
	media         *Media
	searchSrc     SearchSource
	searchSeq     map[int]int64
	lyricSrc      LyricSource
	lyricState    map[string]string
	lyricAt       map[string]time.Time
	songInfoState map[string]string
	songInfoAt    map[string]time.Time

	nextCtlID     int
	tokens        map[string]int
	playlist      []string
	lyricSel      map[string]string
	autoLyricSel  map[string]string
	lyricOrder    map[string][]string
	lyricOffsets  map[string]map[string]int64
	legalAccepted map[int]bool
	history       []string

	ctls     map[int]*Ctl
	mvConns  map[*wsClient]struct{}
	mvStates map[*wsClient]*mvClientState
	mvLeader *wsClient

	curIdx      int
	status      string
	position    int64
	dur         int64
	mvBlocked   bool
	mvConnected bool
	loadedURL   string
	loadedRev   string
	loadedSong  string
	loadErr     string
}

func NewCore(cfg Config) (*Core, error) {
	if !filepath.IsAbs(cfg.DataDir) {
		if abs, err := filepath.Abs(cfg.DataDir); err == nil {
			cfg.DataDir = abs
		}
	}
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return nil, err
	}
	lyricSrc := NewLyricSource(cfg)
	cat := NewCatalogWithSource(lyricSrc)
	c := &Core{
		cfg:           cfg,
		cat:           cat,
		lyricSrc:      lyricSrc,
		lyricState:    map[string]string{},
		lyricAt:       map[string]time.Time{},
		songInfoState: map[string]string{},
		songInfoAt:    map[string]time.Time{},
		tokens:        map[string]int{},
		lyricSel:      map[string]string{},
		autoLyricSel:  map[string]string{},
		lyricOrder:    map[string][]string{},
		lyricOffsets:  map[string]map[string]int64{},
		legalAccepted: map[int]bool{},
		ctls:          map[int]*Ctl{},
		mvConns:       map[*wsClient]struct{}{},
		mvStates:      map[*wsClient]*mvClientState{},
		curIdx:        -1,
		status:        "idle",
		nextCtlID:     1,
		searchSeq:     map[int]int64{},
	}
	c.searchSrc = NewSearchSource(cfg, cat)
	c.loadState()
	c.applySavedOffsetsToCatalog()
	media, err := NewMedia(cfg, cat, c.notifyMedia)
	if err != nil {
		return nil, err
	}
	c.media = media
	c.mu.Lock()
	c.pruneHistoryLocked()
	c.ensureTopLocked()
	c.mu.Unlock()
	return c, nil
}

func (c *Core) Close() {}

func (c *Core) loadState() {
	path := filepath.Join(c.cfg.DataDir, "state.json")
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var st persistState
	if err := json.Unmarshal(b, &st); err != nil {
		log.Printf("[owk] 读取 state.json 失败，将使用空状态: %v", err)
		return
	}
	if st.NextCtlID > 1 {
		c.nextCtlID = st.NextCtlID
	}
	if st.Controllers != nil {
		c.tokens = st.Controllers
	}
	if st.LyricSel != nil {
		c.lyricSel = st.LyricSel
	}
	if st.AutoLyricSel != nil {
		c.autoLyricSel = st.AutoLyricSel
	}
	if st.LyricOrder != nil {
		c.lyricOrder = st.LyricOrder
	}
	if st.LyricOffsets != nil {
		c.lyricOffsets = st.LyricOffsets
	}
	if st.LegalAccepted != nil {
		c.legalAccepted = st.LegalAccepted
	}
	for _, ps := range st.Songs {
		if ps.ID != "" {
			c.cat.RegisterSong(&Song{
				ID: ps.ID, Title: ps.Title, Artist: ps.Artist,
				DurationMs: ps.DurationMs, Source: ps.Source, SearchQuery: ps.SearchQuery,
				Page: ps.Page, Pages: ps.Pages, Cover: ps.Cover,
			})
		}
	}
	// 启动时始终清空播放列表：保留歌曲目录、历史、歌词选择与偏移等持久状态。
	hadPlaylist := len(st.Playlist) > 0
	c.playlist = nil
	c.curIdx = -1
	for _, id := range st.History {
		if c.cat.Get(id) != nil {
			found := false
			for _, h := range c.history {
				if h == id {
					found = true
					break
				}
			}
			if !found {
				c.history = append(c.history, id)
			}
		}
	}
	for _, id := range c.tokens {
		if id >= c.nextCtlID {
			c.nextCtlID = id + 1
		}
	}
	if hadPlaylist {
		c.saveLocked()
	}
}

func (c *Core) saveLocked() {
	ids := map[string]bool{}
	for _, id := range c.playlist {
		ids[id] = true
	}
	for _, id := range c.history {
		ids[id] = true
	}
	for id := range c.lyricSel {
		ids[id] = true
	}
	for id := range c.autoLyricSel {
		ids[id] = true
	}
	for id := range c.lyricOrder {
		ids[id] = true
	}
	for id := range c.lyricOffsets {
		ids[id] = true
	}
	for _, ctl := range c.ctls {
		if ctl.State.DetailSong != "" {
			ids[ctl.State.DetailSong] = true
		}
	}
	songs := map[string]persistedSong{}
	for id := range ids {
		s := c.cat.Get(id)
		if s == nil || s.Source == "" {
			continue
		}
		songs[id] = persistedSong{
			ID: s.ID, Title: s.Title, Artist: s.Artist,
			DurationMs: s.DurationMs, Source: s.Source, SearchQuery: s.SearchQuery,
			Page: s.Page, Pages: s.Pages, Cover: s.Cover,
		}
	}
	st := persistState{
		NextCtlID:     c.nextCtlID,
		Controllers:   c.tokens,
		Playlist:      c.playlist,
		LyricSel:      c.lyricSel,
		AutoLyricSel:  c.autoLyricSel,
		LyricOrder:    c.lyricOrder,
		LyricOffsets:  c.lyricOffsets,
		LegalAccepted: c.legalAccepted,
		History:       c.history,
		Songs:         songs,
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		log.Printf("[owk] 序列化 state 失败: %v", err)
		return
	}
	if err := writeFileAtomic(filepath.Join(c.cfg.DataDir, "state.json"), b); err != nil {
		log.Printf("[owk] 保存 state.json 失败: %v", err)
	}
}

func randomToken() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

func (c *Core) AssignController(cookieVal string) (token string, id int, isNew bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if cookieVal != "" {
		if cid, ok := c.tokens[cookieVal]; ok {
			c.ensureCtlLocked(cid, cookieVal)
			return cookieVal, cid, false
		}
	}
	tok := randomToken()
	id = c.nextCtlID
	if id < 1 {
		id = 1
	}
	c.nextCtlID = id + 1
	c.tokens[tok] = id
	c.ensureCtlLocked(id, tok)
	c.saveLocked()
	return tok, id, true
}

func (c *Core) ensureCtlLocked(id int, token string) *Ctl {
	ctl := c.ctls[id]
	if ctl == nil {
		ctl = &Ctl{
			ID:            id,
			Token:         token,
			State:         CtlState{Tab: "search", Results: c.mergePinnedResultsLocked("", nil)},
			LegalAccepted: c.legalAccepted[id],
			conns:         map[*wsClient]struct{}{},
		}
		c.ctls[id] = ctl
	}
	return ctl
}

func (c *Core) ControllerByToken(token string) (*Ctl, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	id, ok := c.tokens[token]
	if !ok {
		return nil, false
	}
	return c.ensureCtlLocked(id, token), true
}

func (c *Core) markHistoryLocked(songID string) {
	next := make([]string, 0, len(c.history)+1)
	next = append(next, songID)
	for _, id := range c.history {
		if id != songID {
			next = append(next, id)
		}
	}
	if len(next) > 100 {
		next = next[:100]
	}
	c.history = next
}

func (c *Core) refreshPinnedSearchResultsLocked() {
	for _, ctl := range c.ctls {
		if ctl == nil {
			continue
		}
		ctl.State.Results = c.mergePinnedResultsLocked(ctl.State.Query, ctl.State.Results)
	}
}

// markComposedIfReadyLocked 在本地成片真正可用时记录“点过”并刷新已打开的搜索列表。
func (c *Core) markComposedIfReadyLocked(songID string) {
	if !c.hasComposedCacheLocked(songID) {
		return
	}
	if len(c.history) == 0 || c.history[0] != songID {
		c.markHistoryLocked(songID)
		c.saveLocked()
	}
	c.refreshPinnedSearchResultsLocked()
}

func (c *Core) hasComposedCacheLocked(songID string) bool {
	if c.media == nil {
		return false
	}
	fs := c.media.FinalState(songID)
	return fs.Status == "ready" && fs.Path != "" && fileExists(fs.Path)
}

func (c *Core) pruneHistoryLocked() {
	if len(c.history) == 0 {
		return
	}
	kept := make([]string, 0, len(c.history))
	for _, id := range c.history {
		if c.hasComposedCacheLocked(id) {
			kept = append(kept, id)
		}
	}
	c.history = kept
}

// mergePinnedResultsLocked 把命中查询的“点过”歌曲置顶（最近点过的在前），再去重追加普通结果。
func (c *Core) mergePinnedResultsLocked(query string, results []SearchResult) []SearchResult {
	q := strings.ToLower(strings.TrimSpace(query))
	tokens := strings.Fields(q)
	matches := func(s *Song) bool {
		if s == nil {
			return false
		}
		if len(tokens) == 0 {
			return true
		}
		hay := strings.ToLower(s.Title + " " + s.Artist + " " + s.ID)
		for _, tok := range tokens {
			if !strings.Contains(hay, tok) {
				return false
			}
		}
		return true
	}
	out := make([]SearchResult, 0, len(results)+8)
	seen := map[string]bool{}
	pinnedCount := 0
	for _, hid := range c.history {
		if pinnedCount >= 20 {
			break
		}
		if seen[hid] {
			continue
		}
		s := c.cat.Get(hid)
		if s == nil || !matches(s) || !c.hasComposedCacheLocked(hid) {
			continue
		}
		out = append(out, SearchResult{
			ID: s.ID, Title: s.Title, Artist: s.Artist, DurationMs: s.DurationMs,
			Pinned: true, Source: s.Source, Cover: s.Cover,
		})
		seen[hid] = true
		pinnedCount++
	}
	for _, r := range results {
		if r.ID == "" || seen[r.ID] {
			continue
		}
		seen[r.ID] = true
		out = append(out, r)
	}
	return out
}

// runSearch 在锁外执行网络搜索，完成后回写控制端状态（世代号防止旧请求覆盖新搜索）。
func (c *Core) runSearch(ctl *Ctl, query string, seq int64) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	results, err := c.searchSrc.Search(ctx, query, 1)
	if err == nil {
		for _, r := range results {
			src := r.Source
			if src == "" {
				src = "bilibili"
			}
			c.cat.RegisterSong(&Song{
				ID: r.ID, Title: r.Title, Artist: r.Artist,
				DurationMs: r.DurationMs, Source: src, SearchQuery: query, Cover: r.Cover,
			})
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.searchSeq[ctl.ID] != seq {
		return
	}
	ctl.State.Searching = false
	if err != nil {
		ctl.State.SearchError = err.Error()
		ctl.State.Results = []SearchResult{}
		c.pushCtlLocked(ctl)
		return
	}
	ctl.State.SearchError = ""
	ctl.State.Results = c.mergePinnedResultsLocked(query, results)
	c.pushCtlLocked(ctl)
}

func (c *Core) detailSongLocked(ctl *Ctl) *Song {
	if ctl == nil || ctl.State.DetailSong == "" {
		return nil
	}
	return c.cat.Get(ctl.State.DetailSong)
}

func (c *Core) inPlaylistLocked(songID string) bool {
	for _, id := range c.playlist {
		if id == songID {
			return true
		}
	}
	return false
}

func (c *Core) desiredTrackIDLocked(song *Song) string {
	if song == nil {
		return ""
	}
	tr, _ := c.resolveTrackLocked(song)
	if tr == nil {
		return noLyricsTrackID
	}
	return tr.ID
}

// orderedRankedLocked 返回首次排序后固定下来的歌词来源顺序。手动调整偏移只更新时间差数据，
// 不会改变卡片顺序和序号；刷新歌词或切换分P时会清空该顺序并重新排序。
func (c *Core) orderedRankedLocked(song *Song) []rankedTrack {
	if song == nil || len(song.Lyrics) == 0 {
		if song != nil && c.lyricOrder != nil {
			delete(c.lyricOrder, song.ID)
		}
		return nil
	}
	ranked := rankLyrics(song)
	if order := c.lyricOrder[song.ID]; len(order) == len(ranked) {
		byID := make(map[string]rankedTrack, len(ranked))
		for _, r := range ranked {
			byID[r.Track.ID] = r
		}
		out := make([]rankedTrack, 0, len(order))
		used := make(map[string]bool, len(order))
		ok := true
		for _, id := range order {
			r, exists := byID[id]
			if !exists || used[id] {
				ok = false
				break
			}
			used[id] = true
			out = append(out, r)
		}
		if ok && len(out) == len(ranked) {
			for i := range out {
				out[i].Rank = i + 1
			}
			return out
		}
	}
	ids := make([]string, len(ranked))
	for i := range ranked {
		ranked[i].Rank = i + 1
		ids[i] = ranked[i].Track.ID
	}
	if c.lyricOrder == nil {
		c.lyricOrder = map[string][]string{}
	}
	c.lyricOrder[song.ID] = ids
	c.saveLocked()
	return ranked
}

// resolveTrackLocked 解析歌曲当前使用的歌词来源：显式选择优先；自动最优一旦决定就固定下来，
// 之后手动调整偏移或卡片排序变化都不会改变，直到刷新歌词/切换分P/自动来源失效。
func (c *Core) resolveTrackLocked(song *Song) (*LyricTrack, []rankedTrack) {
	if song == nil {
		return nil, nil
	}
	ranked := c.orderedRankedLocked(song)
	if sel := c.lyricSel[song.ID]; sel != "" {
		if sel == noLyricsTrackID {
			return nil, ranked
		}
		for _, r := range ranked {
			if r.Track.ID == sel {
				return r.Track, ranked
			}
		}
	}
	if id := c.autoLyricSel[song.ID]; id != "" {
		for _, r := range ranked {
			if r.Track.ID == id {
				return r.Track, ranked
			}
		}
	}
	if len(ranked) == 0 {
		if c.autoLyricSel != nil {
			delete(c.autoLyricSel, song.ID)
		}
		return nil, ranked
	}
	id := ranked[0].Track.ID
	if c.autoLyricSel == nil {
		c.autoLyricSel = map[string]string{}
	}
	if c.autoLyricSel[song.ID] != id {
		c.autoLyricSel[song.ID] = id
		c.saveLocked()
	}
	return ranked[0].Track, ranked
}

// composeContextAtLocked 计算播放列表第 idx 位的片头上下文：
// 列表前 5 首从该歌曲开始（含当前歌曲及其后最多 4 首），下一首为其后一首（无则为空）；片尾已取消。
func (c *Core) composeContextAtLocked(idx int) ComposeContext {
	if idx < 0 || idx >= len(c.playlist) {
		return ComposeContext{Key: "none|"}
	}
	titles := make([]string, 0, 5)
	ids := make([]string, 0, 5)
	for j := idx; j < len(c.playlist) && len(titles) < 5; j++ {
		s := c.cat.Get(c.playlist[j])
		if s == nil {
			continue
		}
		ids = append(ids, s.ID)
		titles = append(titles, s.Title)
	}
	next := ""
	if idx+1 < len(c.playlist) {
		if s := c.cat.Get(c.playlist[idx+1]); s != nil {
			next = s.Title
		}
	}
	page := 0
	if idx >= 0 && idx < len(c.playlist) {
		if cur := c.cat.Get(c.playlist[idx]); cur != nil {
			page = songPageNumber(cur)
		}
	}
	return ComposeContext{
		Key:  fmt.Sprintf("idx:%s|next:%s|p%d", strings.Join(ids, ","), next, page),
		List: titles,
		Next: next,
	}
}

func (c *Core) composeContextForSongLocked(songID string) ComposeContext {
	for i, id := range c.playlist {
		if id == songID {
			return c.composeContextAtLocked(i)
		}
	}
	titles := make([]string, 0, 5)
	for i := 0; i < len(c.playlist) && len(titles) < 5; i++ {
		if s := c.cat.Get(c.playlist[i]); s != nil {
			titles = append(titles, s.Title)
		}
	}
	return ComposeContext{Key: fmt.Sprintf("none|%s|p%d", songID, songPageNumber(c.cat.Get(songID))), List: titles, Next: ""}
}

func (c *Core) ensureFinalForSongLocked(song *Song) {
	if song == nil {
		return
	}
	if !c.prepareLyricsForComposeLocked(song) {
		return
	}
	tid := c.desiredTrackIDLocked(song)
	if tid == "" {
		return
	}
	c.media.EnsureFinal(song, tid, c.composeContextForSongLocked(song.ID))
	c.activatePreparingCurrentLocked()
	c.markComposedIfReadyLocked(song.ID)
}

func (c *Core) activatePreparingCurrentLocked() {
	if c.media == nil || c.status != "preparing" || c.curIdx < 0 || c.curIdx >= len(c.playlist) {
		return
	}
	song := c.cat.Get(c.playlist[c.curIdx])
	if song == nil {
		return
	}
	desired := c.desiredTrackIDLocked(song)
	if desired == "" {
		return
	}
	fs := c.media.FinalState(song.ID)
	if fs.TrackID != desired {
		return
	}
	switch fs.Status {
	case "ready":
		if fs.Rev != "" {
			c.activateReadyLocked(song, fs, 0, true)
		}
	case "failed":
		c.status = "error"
		c.loadErr = fs.Error
		c.dur = 0
		c.enqueueToMVLocked(map[string]any{"type": "unload"})
		c.broadcastPlayerLocked()
	}
}

func (c *Core) ensureFinalAtLocked(idx int) {
	if idx < 0 || idx >= len(c.playlist) {
		return
	}
	song := c.cat.Get(c.playlist[idx])
	if song == nil {
		return
	}
	if !c.prepareLyricsForComposeLocked(song) {
		return
	}
	tid := c.desiredTrackIDLocked(song)
	if tid == "" {
		return
	}
	c.media.EnsureFinal(song, tid, c.composeContextAtLocked(idx))
	c.activatePreparingCurrentLocked()
	c.markComposedIfReadyLocked(song.ID)
}

// ensureSongInfoAsyncLocked 获取 B 站视频分 P 信息（每个视频只拉一次；失败 30 秒后可重试）。
func (c *Core) ensureSongInfoAsyncLocked(song *Song) {
	if song == nil {
		return
	}
	if song.Source != "bilibili" && song.Source != "" {
		return
	}
	if len(song.Pages) > 0 {
		c.songInfoState[song.ID] = "ready"
		return
	}
	st := c.songInfoState[song.ID]
	if st == "loading" {
		return
	}
	if st == "error" {
		if t, ok := c.songInfoAt[song.ID]; ok && time.Since(t) < 30*time.Second {
			return
		}
	}
	c.songInfoState[song.ID] = "loading"
	c.songInfoAt[song.ID] = time.Now()
	go c.loadSongInfo(song)
}

// songInfoReadyForComposeLocked 判断是否已拿到分 P 信息；未拿到时先异步获取，成片/取流会等待。
func (c *Core) songInfoReadyForComposeLocked(song *Song) bool {
	if song == nil {
		return false
	}
	if song.Source != "bilibili" && song.Source != "" {
		return true
	}
	if len(song.Pages) > 0 {
		c.songInfoState[song.ID] = "ready"
		return true
	}
	switch c.songInfoState[song.ID] {
	case "", "loading":
		c.ensureSongInfoAsyncLocked(song)
		return false
	case "error":
		if t, ok := c.songInfoAt[song.ID]; ok && time.Since(t) < 30*time.Second {
			return true
		}
		c.ensureSongInfoAsyncLocked(song)
		return false
	default:
		return true
	}
}

func (c *Core) loadSongInfo(song *Song) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	var info MVInfo
	var err error
	if c.media != nil {
		if src, ok := c.media.mvSrc.(MVInfoSource); ok {
			info, err = src.FetchMVInfo(ctx, song.ID)
		} else {
			err = errors.New("当前 MV 源不支持分P信息")
		}
	} else {
		err = errors.New("媒体模块未就绪")
	}
	cancel()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.songInfoAt[song.ID] = time.Now()
	if err != nil {
		c.songInfoState[song.ID] = "error"
		log.Printf("[owk] 获取分P信息失败 %s: %v", song.ID, err)
		if song.Page <= 0 {
			song.Page = 1
		}
	} else {
		c.songInfoState[song.ID] = "ready"
		c.applySongInfoLocked(song, info)
	}
	if c.media != nil {
		c.media.EnsureRaw(song)
	}
	c.ensureLyricsAsyncLocked(song)
	c.ensureTopLocked()
	if c.curIdx >= 0 && c.curIdx < len(c.playlist) {
		c.ensureFinalAtLocked(c.curIdx)
	}
	if c.inPlaylistLocked(song.ID) {
		c.ensureFinalForSongLocked(song)
	}
	c.broadcastAllLocked()
}

func (c *Core) applySongInfoLocked(song *Song, info MVInfo) {
	pages := append([]MVPage(nil), info.Pages...)
	if len(pages) == 0 && info.DurationMs > 0 {
		pages = []MVPage{{Page: 1, DurationMs: info.DurationMs}}
	}
	if len(pages) == 0 {
		return
	}
	song.Pages = pages
	if song.Page <= 0 || song.Page > len(pages) {
		song.Page = 1
	}
	p := pages[song.Page-1]
	oldDur := song.DurationMs
	if p.DurationMs > 0 {
		song.DurationMs = p.DurationMs
	} else if info.DurationMs > 0 {
		song.DurationMs = info.DurationMs
	}
	if oldDur != song.DurationMs && c.media != nil {
		c.media.InvalidateFinal(song.ID)
	}
	c.updateResultDurationLocked(song.ID, song.DurationMs)
}

func (c *Core) updateResultDurationLocked(songID string, durMs int64) {
	for _, ct := range c.ctls {
		for i := range ct.State.Results {
			if ct.State.Results[i].ID == songID {
				ct.State.Results[i].DurationMs = durMs
			}
		}
	}
}

// handleSelectPageLocked 切换 B 站分 P：更新时长、重取歌词并按新分 P 重新下载/合成。
func (c *Core) handleSelectPageLocked(ctl *Ctl, songID string, page int) {
	song := c.cat.Get(songID)
	if song == nil {
		c.sendNoticeLocked(ctl, "歌曲不存在", "error")
		return
	}
	if len(song.Pages) == 0 {
		c.sendNoticeLocked(ctl, "分P信息尚未加载", "error")
		return
	}
	if page < 1 || page > len(song.Pages) {
		c.sendNoticeLocked(ctl, "分P编号无效", "error")
		return
	}
	if song.Page == page {
		return
	}
	song.Page = page
	if p := song.Pages[page-1]; p.DurationMs > 0 {
		song.DurationMs = p.DurationMs
	}
	c.updateResultDurationLocked(song.ID, song.DurationMs)
	for _, ct := range c.ctls {
		if ct.State.DetailSong == song.ID {
			ct.State.PreviewLyric = ""
		}
	}
	delete(c.lyricSel, song.ID)
	delete(c.autoLyricSel, song.ID)
	delete(c.lyricOrder, song.ID)
	delete(c.lyricState, song.ID)
	delete(c.lyricAt, song.ID)
	song.Lyrics = nil
	c.saveLocked()
	if c.media != nil {
		c.media.InvalidateFinal(song.ID)
		c.media.EnsureRaw(song)
	}
	c.ensureLyricsAsyncLocked(song)
	c.ensureTopLocked()
	if c.curIdx >= 0 && c.curIdx < len(c.playlist) {
		c.ensureFinalAtLocked(c.curIdx)
	}
	if c.inPlaylistLocked(song.ID) {
		c.ensureFinalForSongLocked(song)
	}
	c.broadcastAllLocked()
	text := fmt.Sprintf("已切换到 P%d", page)
	if part := strings.TrimSpace(song.Pages[page-1].Part); part != "" {
		text += "：" + part
	}
	c.sendNoticeLocked(ctl, text, "success")
}

// ensureLyricsAsyncLocked 启动异步歌词获取（同一 BV 只拉一次；失败 30 秒后可重试）。
func (c *Core) ensureLyricsAsyncLocked(song *Song) {
	if song == nil || c.lyricSrc == nil {
		return
	}
	if len(song.Lyrics) > 0 {
		c.lyricState[song.ID] = "ready"
		return
	}
	st := c.lyricState[song.ID]
	if st == "loading" || st == "empty" || st == "ready" {
		return
	}
	if st == "error" {
		if t, ok := c.lyricAt[song.ID]; ok && time.Since(t) < 30*time.Second {
			return
		}
	}
	c.lyricState[song.ID] = "loading"
	c.lyricAt[song.ID] = time.Now()
	go c.loadLyrics(song)
}

func (c *Core) loadLyrics(song *Song) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	tracks, err := c.lyricSrc.FetchLyrics(ctx, song)
	cancel()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lyricAt[song.ID] = time.Now()
	hadLyrics := len(song.Lyrics) > 0
	switch {
	case err != nil:
		c.lyricState[song.ID] = "error"
		log.Printf("[owk] 歌词获取失败 %s: %v", song.ID, err)
		if hadLyrics {
			c.broadcastNoticeLocked("歌词刷新失败，继续使用旧歌词", "error")
		}
	case len(tracks) == 0:
		song.Lyrics = nil
		c.lyricState[song.ID] = "empty"
	default:
		c.applyOffsetsToTracksLocked(song.ID, tracks)
		song.Lyrics = tracks
		c.lyricState[song.ID] = "ready"
	}
	c.ensureTopLocked()
	if c.curIdx >= 0 && c.curIdx < len(c.playlist) {
		c.ensureFinalAtLocked(c.curIdx)
	}
	if c.inPlaylistLocked(song.ID) {
		c.ensureFinalForSongLocked(song)
	}
	c.broadcastAllLocked()
}

// prepareLyricsForComposeLocked 判断歌曲当前是否已可进入成片合成：
// 真实歌曲无歌词时先异步拉歌词；未完成返回 false（成片等待），拉完/失败后才按无歌词合成。
func (c *Core) prepareLyricsForComposeLocked(song *Song) bool {
	if song == nil {
		return false
	}
	if !c.songInfoReadyForComposeLocked(song) {
		return false
	}
	if c.lyricSel[song.ID] == noLyricsTrackID {
		return true
	}
	if len(song.Lyrics) > 0 {
		return true
	}
	switch c.lyricState[song.ID] {
	case "", "loading":
		c.ensureLyricsAsyncLocked(song)
		return false
	case "error":
		if t, ok := c.lyricAt[song.ID]; ok && time.Since(t) < 30*time.Second {
			return true
		}
		c.ensureLyricsAsyncLocked(song)
		return false
	default: // empty / ready
		return true
	}
}

func (c *Core) ensureTopLocked() {
	n := len(c.playlist)
	if n > 3 {
		n = 3
	}
	for i := 0; i < n; i++ {
		c.ensureFinalAtLocked(i)
	}
}

// metadataPrepStage 统一“元数据准备”阶段的展示名称，同时保留具体子步骤（下载、获取歌词等）。
func metadataPrepStage(detail string) string {
	detail = strings.TrimSpace(detail)
	if detail == "" || detail == "元数据准备" {
		return "元数据准备"
	}
	if strings.HasPrefix(detail, "元数据准备") {
		return detail
	}
	return "元数据准备 · " + detail
}

// prepareDisplayLocked 把准备阶段映射成实际正在执行的动作：
// 元数据准备（原始 MV 下载、获取歌词）/ 合成等；真正只在等待并发槽时才显示“排队中”。
func (c *Core) prepareDisplayLocked(song *Song, fs FinalState) (status, stage string, progress int) {
	status, stage, progress = "pending", "排队中", 0
	if song == nil {
		return
	}
	if fs.Status == "processing" {
		status, stage, progress = "processing", fs.Stage, fs.Progress
		if stage == "" {
			stage = "处理中"
		}
	}
	raw := c.media.RawState(song.ID)
	if raw.Status == "processing" && (status == "pending" || stage == "排队中" || stage == "准备素材" || stage == "") {
		status = "processing"
		detail := raw.Stage
		if detail == "" {
			detail = "获取原始 MV"
		}
		stage = metadataPrepStage(detail)
		progress = raw.Progress * 12 / 100
	}
	lyricsLoading := len(song.Lyrics) == 0 && c.lyricSel[song.ID] != noLyricsTrackID &&
		(c.lyricState[song.ID] == "" || c.lyricState[song.ID] == "loading")
	if lyricsLoading && status == "pending" {
		status, stage, progress = "processing", metadataPrepStage("获取歌词"), 0
	}
	return
}

func (c *Core) introDurationMs() int64 {
	if c.cfg.IntroMs <= 0 {
		return 0
	}
	return c.cfg.IntroMs
}

// totalDurMs 返回包含 HTML 片头的整首播放时长；finalDur 为实际 MP4 时长。
func (c *Core) totalDurMs(finalDur int64) int64 {
	if finalDur <= 0 {
		return finalDur
	}
	return finalDur + c.introDurationMs()
}

func (c *Core) playerViewLocked() PlayerView {
	pv := PlayerView{
		Status:      c.status,
		PositionMs:  c.position,
		DurationMs:  c.dur,
		IntroMs:     c.cfg.IntroMs,
		QueueLen:    len(c.playlist),
		Index:       c.curIdx,
		MVConnected: c.mvConnected,
		MVBlocked:   c.mvBlocked,
		Error:       c.loadErr,
	}
	if c.curIdx >= 0 && c.curIdx < len(c.playlist) {
		song := c.cat.Get(c.playlist[c.curIdx])
		if song != nil {
			trackID := c.desiredTrackIDLocked(song)
			pv.MVMs = song.DurationMs
			pv.Current = &CurrentView{
				SongID:   song.ID,
				Title:    song.Title,
				Artist:   song.Artist,
				TrackID:  trackID,
				Index:    c.curIdx,
				FinalURL: c.loadedURL,
			}
			if c.status == "preparing" {
				fs := c.media.FinalState(song.ID)
				_, stage, progress := c.prepareDisplayLocked(song, fs)
				if stage == "" {
					stage = "准备中"
				}
				pv.PrepareStage = stage
				pv.PrepareProgress = progress
			}
		}
	}
	return pv
}

func (c *Core) playlistViewLocked() []PlaylistView {
	out := make([]PlaylistView, 0, len(c.playlist))
	for i, id := range c.playlist {
		song := c.cat.Get(id)
		if song == nil {
			continue
		}
		desired := c.desiredTrackIDLocked(song)
		fs := c.media.FinalState(id)
		status, stage, errStr, finalDur, progress := "pending", "排队中", "", int64(0), 0
		matched := fs.TrackID == desired && desired != ""
		if matched && fs.Status == "ready" {
			status, stage, finalDur, progress = "ready", "完成", c.totalDurMs(fs.DurMs), 100
		} else if matched && fs.Status == "failed" {
			status, stage, errStr, progress = "failed", "失败", fs.Error, 0
		} else {
			useFS := FinalState{}
			if matched {
				useFS = fs
			}
			status, stage, progress = c.prepareDisplayLocked(song, useFS)
		}
		out = append(out, PlaylistView{
			Index:       i,
			SongID:      id,
			Title:       song.Title,
			Artist:      song.Artist,
			DurationMs:  song.DurationMs,
			MediaStatus: status,
			MediaStage:  stage,
			MediaError:  errStr,
			Progress:    progress,
			FinalDurMs:  finalDur,
		})
	}
	return out
}

func (c *Core) detailViewLocked(ctl *Ctl) *DetailView {
	song := c.detailSongLocked(ctl)
	if song == nil {
		return nil
	}
	tr, ranked := c.resolveTrackLocked(song)
	autoID := c.autoLyricSel[song.ID]
	selectedID := ""
	if tr != nil {
		selectedID = tr.ID
	} else if c.lyricSel[song.ID] == noLyricsTrackID {
		selectedID = noLyricsTrackID
	}
	previewID := selectedID
	if selectedID == noLyricsTrackID {
		previewID = ""
	}
	if ctl.State.PreviewLyric != "" && song.Track(ctl.State.PreviewLyric) != nil {
		previewID = ctl.State.PreviewLyric
	}
	options := make([]LyricOption, 0, len(ranked))
	for _, r := range ranked {
		options = append(options, LyricOption{
			ID:             r.Track.ID,
			Source:         r.Track.Source,
			Kind:           r.Track.Kind,
			HasWord:        r.HasWord,
			OffsetMs:       r.Track.OffsetMs,
			ManualOffsetMs: c.lyricOffsets[song.ID][r.Track.ID],
			DiffMs:         r.DiffMs,
			EndMs:          r.EndMs,
			Rank:           r.Rank,
			Lines:          presentLines(r.Track),
			Auto:           r.Track.ID == autoID,
			Selected:       r.Track.ID == selectedID,
		})
	}
	raw := c.media.RawState(song.ID)
	mvStatus := raw.Status
	if mvStatus == "" {
		mvStatus = "none"
	}
	lyricStatus := "ready"
	if len(song.Lyrics) == 0 {
		lyricStatus = c.lyricState[song.ID]
		if lyricStatus == "" {
			lyricStatus = "idle"
		}
	}
	if lyricStatus != "loading" && lyricStatus != "idle" {
		options = append(options, LyricOption{
			ID:       noLyricsTrackID,
			Source:   "无歌词",
			Kind:     "none",
			Selected: selectedID == noLyricsTrackID,
		})
	}
	dv := &DetailView{
		SongID:           song.ID,
		Title:            song.Title,
		Artist:           song.Artist,
		DurationMs:       song.DurationMs,
		Page:             songPageNumber(song),
		Pages:            song.Pages,
		Options:          options,
		SelectedTrackID:  selectedID,
		SelectionSetting: c.lyricSel[song.ID],
		PreviewTrackID:   previewID,
		MVStatus:         mvStatus,
		MVProgress:       raw.Progress,
		MVURL:            raw.URL,
		MVError:          raw.Error,
		LyricStatus:      lyricStatus,
		InPlaylist:       c.inPlaylistLocked(song.ID),
	}
	dv.AutoID = autoID
	return dv
}

func (c *Core) snapshotLocked(ctl *Ctl, pv PlayerView, pl []PlaylistView) CtlSnapshot {
	results := ctl.State.Results
	if results == nil {
		results = []SearchResult{}
	}
	tab := ctl.State.Tab
	if tab == "" {
		tab = "search"
	}
	searchSrcName := ""
	if c.searchSrc != nil {
		searchSrcName = c.searchSrc.Name()
	}
	return CtlSnapshot{
		Type:          "state",
		CtlID:         ctl.ID,
		Tab:           tab,
		Query:         ctl.State.Query,
		Results:       results,
		Searching:     ctl.State.Searching,
		SearchError:   ctl.State.SearchError,
		SearchSource:  searchSrcName,
		LegalAccepted: ctl.LegalAccepted,
		Detail:        c.detailViewLocked(ctl),
		Player:        pv,
		Playlist:      pl,
	}
}

func (c *Core) sendBytesToCtlLocked(ctl *Ctl, b []byte) {
	if ctl == nil {
		return
	}
	for cl := range ctl.conns {
		if !cl.enqueue(b) {
			cl.close()
		}
	}
}

func (c *Core) pushCtlLocked(ctl *Ctl) {
	pv := c.playerViewLocked()
	pl := c.playlistViewLocked()
	b := mustJSON(c.snapshotLocked(ctl, pv, pl))
	c.sendBytesToCtlLocked(ctl, b)
}

func (c *Core) sendSnapshotToClientLocked(ctl *Ctl, cl *wsClient) {
	pv := c.playerViewLocked()
	pl := c.playlistViewLocked()
	cl.enqueue(mustJSON(c.snapshotLocked(ctl, pv, pl)))
}

func (c *Core) broadcastAllLocked() {
	pv := c.playerViewLocked()
	pl := c.playlistViewLocked()
	for _, ctl := range c.ctls {
		b := mustJSON(c.snapshotLocked(ctl, pv, pl))
		c.sendBytesToCtlLocked(ctl, b)
	}
}

func (c *Core) broadcastPlayerLocked() {
	b := mustJSON(playerMsg{Type: "player", Player: c.playerViewLocked()})
	for _, ctl := range c.ctls {
		c.sendBytesToCtlLocked(ctl, b)
	}
}

func (c *Core) sendNoticeLocked(ctl *Ctl, text, level string) {
	if level == "" {
		level = "info"
	}
	c.sendBytesToCtlLocked(ctl, mustJSON(noticeMsg{Type: "notice", Text: text, Level: level}))
}

func (c *Core) broadcastNoticeLocked(text, level string) {
	b := mustJSON(noticeMsg{Type: "notice", Text: text, Level: level})
	for _, ctl := range c.ctls {
		c.sendBytesToCtlLocked(ctl, b)
	}
}

func (c *Core) enqueueToMVLocked(msg any) {
	if len(c.mvConns) == 0 {
		return
	}
	b := mustJSON(msg)
	for cl := range c.mvConns {
		if !cl.enqueue(b) {
			cl.close()
		}
	}
}

func (c *Core) mvLoadMessageLocked(pos int64, playing bool) mvLoadMsg {
	msg := mvLoadMsg{Type: "load", SongID: c.loadedSong, URL: c.loadedURL, PositionMs: pos, Playing: playing, IntroMs: c.introDurationMs()}
	if c.curIdx >= 0 && c.curIdx < len(c.playlist) {
		if song := c.cat.Get(c.playlist[c.curIdx]); song != nil {
			msg.Title = song.Title
			msg.IntroPlaylist = append([]string(nil), c.composeContextAtLocked(c.curIdx).List...)
			msg.IntroLegal = append([]string(nil), introLegalLines...)
			msg.IntroPrompt = introPauseText
			msg.QRURL = "/qr/mobile.png"
			msg.WatermarkTop = watermarkTopText
			msg.WatermarkBottom = watermarkBottomText
		}
	}
	return msg
}

func (c *Core) sendLoadToClientLocked(cl *wsClient, pos int64, playing bool) {
	if c.curIdx < 0 || c.loadedURL == "" {
		return
	}
	cl.enqueue(mustJSON(c.mvLoadMessageLocked(pos, playing)))
}

func (c *Core) sendLoadLocked(pos int64, playing bool) {
	if c.curIdx < 0 || c.loadedURL == "" {
		return
	}
	c.enqueueToMVLocked(c.mvLoadMessageLocked(pos, playing))
}

func (c *Core) activateReadyLocked(song *Song, fs FinalState, pos int64, playing bool) {
	c.loadedSong = song.ID
	c.loadedURL = "/media/final/" + song.ID + ".mp4?v=" + fs.Rev
	c.loadedRev = fs.Rev
	c.dur = c.totalDurMs(fs.DurMs)
	if c.dur > 0 {
		pos = clampInt64(pos, 0, c.dur)
	} else if pos < 0 {
		pos = 0
	}
	c.position = pos
	if playing {
		c.status = "playing"
	} else {
		c.status = "paused"
	}
	c.mvBlocked = false
	c.loadErr = ""
	c.sendLoadLocked(pos, playing)
	c.broadcastPlayerLocked()
}

func (c *Core) selectIndexLocked(idx int) {
	if idx < 0 || idx >= len(c.playlist) {
		return
	}
	song := c.cat.Get(c.playlist[idx])
	if song == nil {
		return
	}
	c.curIdx = idx
	c.position = 0
	c.mvBlocked = false
	c.loadErr = ""
	c.status = "preparing"
	c.dur = 0
	c.loadedURL = ""
	c.loadedRev = ""
	c.loadedSong = ""
	if !c.prepareLyricsForComposeLocked(song) {
		c.enqueueToMVLocked(map[string]any{"type": "unload"})
		c.broadcastPlayerLocked()
		return
	}
	desired := c.desiredTrackIDLocked(song)
	if desired != "" {
		c.media.EnsureFinal(song, desired, c.composeContextAtLocked(idx))
	}
	fs := c.media.FinalState(song.ID)
	if fs.TrackID == desired && fs.Status == "ready" && fs.Rev != "" {
		c.activateReadyLocked(song, fs, 0, true)
		return
	}
	if fs.TrackID == desired && fs.Status == "failed" {
		c.status = "error"
		c.loadErr = fs.Error
	}
	c.enqueueToMVLocked(map[string]any{"type": "unload"})
	c.broadcastPlayerLocked()
}

func (c *Core) stopLocked() {
	c.curIdx = -1
	c.status = "idle"
	c.position = 0
	c.dur = 0
	c.mvBlocked = false
	c.loadErr = ""
	c.loadedURL = ""
	c.loadedRev = ""
	c.loadedSong = ""
	c.enqueueToMVLocked(map[string]any{"type": "unload"})
	c.broadcastPlayerLocked()
}

func (c *Core) pauseLocked() {
	if c.status != "playing" {
		return
	}
	c.status = "paused"
	c.mvBlocked = false
	c.enqueueToMVLocked(map[string]any{"type": "pause"})
	c.broadcastPlayerLocked()
}

func (c *Core) resumeLocked() {
	if c.status != "paused" {
		return
	}
	c.status = "playing"
	c.enqueueToMVLocked(map[string]any{"type": "play"})
	c.broadcastPlayerLocked()
}

// removeCurrentForSwitchLocked 当前歌被切走/播完时从播放列表移除。
// 返回移除后应播放的下一首索引；若当前之后已无歌曲返回 -1（由调用方决定停止）。
func (c *Core) removeCurrentForSwitchLocked() int {
	if c.curIdx < 0 || c.curIdx >= len(c.playlist) {
		return -1
	}
	idx := c.curIdx
	removedID := c.playlist[idx]
	c.playlist = append(c.playlist[:idx], c.playlist[idx+1:]...)
	c.curIdx = -1
	if c.media != nil {
		c.media.CancelFinalIfComposing(removedID)
	}
	if idx >= len(c.playlist) {
		return -1
	}
	return idx
}

func (c *Core) nextLocked() {
	if len(c.playlist) == 0 {
		return
	}
	if c.curIdx < 0 {
		c.selectIndexLocked(0)
		return
	}
	nextIdx := c.removeCurrentForSwitchLocked()
	c.saveLocked()
	c.ensureTopLocked()
	if nextIdx < 0 {
		c.stopLocked()
		c.broadcastAllLocked()
		return
	}
	c.selectIndexLocked(nextIdx)
	c.broadcastAllLocked()
}

func (c *Core) prevLocked() {
	if len(c.playlist) == 0 {
		return
	}
	if c.curIdx < 0 {
		c.selectIndexLocked(0)
		return
	}
	if c.curIdx == 0 {
		// 没有上一首：重播当前，不移除当前歌
		c.selectIndexLocked(0)
		return
	}
	idx := c.curIdx
	removedID := c.playlist[idx]
	c.playlist = append(c.playlist[:idx], c.playlist[idx+1:]...)
	c.curIdx = -1
	if c.media != nil {
		c.media.CancelFinalIfComposing(removedID)
	}
	c.saveLocked()
	c.ensureTopLocked()
	c.selectIndexLocked(idx - 1)
	c.broadcastAllLocked()
}

func (c *Core) notifyMedia(songID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.curIdx >= 0 && c.curIdx < len(c.playlist) && c.playlist[c.curIdx] == songID {
		song := c.cat.Get(songID)
		if song != nil {
			desired := c.desiredTrackIDLocked(song)
			fs := c.media.FinalState(songID)
			if fs.TrackID == desired {
				switch fs.Status {
				case "ready":
					if c.status == "preparing" {
						c.activateReadyLocked(song, fs, 0, true)
					} else if (c.status == "playing" || c.status == "paused") && (c.loadedRev != fs.Rev || c.loadedSong != songID) {
						pos := c.position
						if c.dur > 0 && pos > c.dur {
							pos = c.dur
						}
						playing := c.status == "playing"
						c.activateReadyLocked(song, fs, pos, playing)
					}
				case "failed":
					if c.status == "preparing" {
						c.status = "error"
						c.loadErr = fs.Error
						c.dur = 0
						c.enqueueToMVLocked(map[string]any{"type": "unload"})
						c.broadcastPlayerLocked()
					}
				}
			}
		}
	}
	c.markComposedIfReadyLocked(songID)
	c.broadcastAllLocked()
}

func (c *Core) activeCtrlCountLocked() int {
	n := 0
	for _, ctl := range c.ctls {
		if len(ctl.conns) > 0 {
			n++
		}
	}
	return n
}

func (c *Core) broadcastMVStatusLocked() {
	if len(c.mvConns) == 0 {
		return
	}
	b := mustJSON(map[string]any{"type": "ctl_status", "count": c.activeCtrlCountLocked()})
	for cl := range c.mvConns {
		if !cl.enqueue(b) {
			cl.close()
		}
	}
}

func (c *Core) sendMVStatusToClientLocked(cl *wsClient) {
	cl.enqueue(mustJSON(map[string]any{"type": "ctl_status", "count": c.activeCtrlCountLocked()}))
}

func (c *Core) AttachCtl(ctl *Ctl, client *wsClient) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ctl.conns[client] = struct{}{}
	c.sendSnapshotToClientLocked(ctl, client)
	c.broadcastMVStatusLocked()
}

func (c *Core) DetachCtl(ctl *Ctl, client *wsClient) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(ctl.conns, client)
	c.broadcastMVStatusLocked()
}

func (c *Core) AttachMV(client *wsClient) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.mvConns[client] = struct{}{}
	if c.mvStates == nil {
		c.mvStates = map[*wsClient]*mvClientState{}
	}
	c.mvStates[client] = &mvClientState{}
	c.mvConnected = true
	if c.curIdx >= 0 && (c.status == "playing" || c.status == "paused") && c.loadedURL != "" {
		c.sendLoadToClientLocked(client, c.position, c.status == "playing")
	} else {
		client.enqueue(mustJSON(map[string]any{"type": "unload"}))
	}
	c.mvBlocked = c.allMVBlockedLocked()
	c.sendMVStatusToClientLocked(client)
	c.broadcastPlayerLocked()
}

func (c *Core) DetachMV(client *wsClient) {
	c.mu.Lock()
	defer c.mu.Unlock()
	wasConnected := len(c.mvConns) > 0
	delete(c.mvConns, client)
	delete(c.mvStates, client)
	if c.mvLeader == client {
		c.mvLeader = nil
	}
	c.mvConnected = len(c.mvConns) > 0
	if c.mvConnected && c.mvLeader == nil {
		c.mvLeader = c.pickMVLeaderLocked()
	}
	if !c.mvConnected {
		c.mvBlocked = false
		c.mvLeader = nil
		if wasConnected {
			c.broadcastNoticeLocked("MV 端已离线，请检查电视/大屏端", "error")
		}
	} else {
		c.mvBlocked = c.allMVBlockedLocked()
	}
	c.broadcastPlayerLocked()
}

func (c *Core) mvCanLeadLocked(st *mvClientState) bool {
	if st == nil || !st.seen || st.blocked {
		return false
	}
	switch c.status {
	case "playing":
		return st.playing
	case "paused":
		return true
	default:
		return false
	}
}

func (c *Core) allMVBlockedLocked() bool {
	if len(c.mvStates) == 0 {
		return false
	}
	for _, st := range c.mvStates {
		if st == nil || !st.blocked {
			return false
		}
	}
	return true
}

func (c *Core) pickMVLeaderLocked() *wsClient {
	var best *wsClient
	var bestDiff int64
	for cl, st := range c.mvStates {
		if !c.mvCanLeadLocked(st) {
			continue
		}
		diff := st.positionMs - c.position
		if diff < 0 {
			diff = -diff
		}
		if best == nil || diff < bestDiff {
			best = cl
			bestDiff = diff
		}
	}
	return best
}

func (c *Core) syncMVClientLocked(cl *wsClient, st *mvClientState) {
	if cl == nil || st == nil {
		return
	}
	if time.Since(st.lastSyncAt) < time.Second {
		return
	}
	st.lastSyncAt = time.Now()
	cl.enqueue(mustJSON(map[string]any{
		"type":       "sync",
		"positionMs": c.position,
		"playing":    c.status == "playing",
	}))
}

// HandleMVTime 只把当前主 MV 的进度作为服务端权威进度；
// 被浏览器拦截或处于等待状态的 MV 不会把进度拉回 0，其余 MV 会被同步纠正。
func (c *Core) HandleMVTime(client *wsClient, posMs, durMs int64, playing, blocked bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := c.mvStates[client]
	if st == nil {
		return
	}
	if posMs < 0 {
		posMs = 0
	}
	if c.dur > 0 && posMs > c.dur {
		posMs = c.dur
	}
	st.positionMs = posMs
	st.playing = playing
	st.blocked = blocked
	st.seen = true
	if c.curIdx < 0 || (c.status != "playing" && c.status != "paused") {
		c.mvBlocked = c.allMVBlockedLocked()
		c.broadcastPlayerLocked()
		return
	}
	oldPos, oldBlocked := c.position, c.mvBlocked
	if c.mvLeader != nil && !c.mvCanLeadLocked(c.mvStates[c.mvLeader]) {
		c.mvLeader = nil
	}
	if c.mvLeader == nil {
		c.mvLeader = c.pickMVLeaderLocked()
	}
	if c.mvLeader == client {
		if !blocked && (c.status == "paused" || playing) {
			diff := posMs - c.position
			if diff < 0 {
				diff = -diff
			}
			if c.position > 0 && diff > mvSyncThresholdMs {
				c.syncMVClientLocked(client, st)
			} else if posMs != c.position {
				c.position = posMs
			}
		}
		if blocked || (c.status == "playing" && !playing) {
			c.mvLeader = c.pickMVLeaderLocked()
		}
	} else if c.mvLeader != nil && !blocked && (c.status == "paused" || playing) {
		diff := posMs - c.position
		if diff < 0 {
			diff = -diff
		}
		if diff > mvSyncThresholdMs {
			c.syncMVClientLocked(client, st)
		}
	}
	c.mvBlocked = c.allMVBlockedLocked()
	if c.position != oldPos || c.mvBlocked != oldBlocked {
		c.broadcastPlayerLocked()
	}
}

func (c *Core) HandleMVEnded() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.curIdx < 0 {
		return
	}
	nextIdx := c.removeCurrentForSwitchLocked()
	c.saveLocked()
	c.ensureTopLocked()
	if nextIdx < 0 {
		c.stopLocked()
		c.broadcastAllLocked()
		return
	}
	c.selectIndexLocked(nextIdx)
	c.broadcastAllLocked()
}

func (c *Core) HandleMVError(msg string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loadErr = msg
	log.Printf("[owk] MV 错误: %s", msg)
	c.broadcastNoticeLocked("MV 播放出错："+msg, "error")
	c.broadcastPlayerLocked()
}

func (c *Core) HandleCtlMsg(ctl *Ctl, m ctlMsg) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if m.Type != "accept_legal" && !ctl.LegalAccepted {
		c.sendNoticeLocked(ctl, "请先阅读并同意 EULA 和免责声明", "error")
		c.pushCtlLocked(ctl)
		return
	}
	switch m.Type {
	case "accept_legal":
		if !ctl.LegalAccepted {
			ctl.LegalAccepted = true
			if c.legalAccepted == nil {
				c.legalAccepted = map[int]bool{}
			}
			c.legalAccepted[ctl.ID] = true
			c.saveLocked()
			c.sendNoticeLocked(ctl, "已同意使用条款与免责声明", "success")
		}
		c.pushCtlLocked(ctl)
	case "set_tab":
		if m.Tab == "search" || m.Tab == "playlist" || m.Tab == "control" {
			ctl.State.Tab = m.Tab
		}
		c.pushCtlLocked(ctl)
	case "search":
		ctl.State.Query = m.Query
		ctl.State.Searching = true
		ctl.State.SearchError = ""
		ctl.State.Results = []SearchResult{}
		c.searchSeq[ctl.ID]++
		seq := c.searchSeq[ctl.ID]
		c.pushCtlLocked(ctl)
		go c.runSearch(ctl, m.Query, seq)
	case "open_song":
		song := c.cat.Get(m.SongID)
		if song == nil {
			c.sendNoticeLocked(ctl, "歌曲不存在", "error")
			return
		}
		ctl.State.DetailSong = song.ID
		ctl.State.PreviewLyric = ""
		if c.songInfoReadyForComposeLocked(song) {
			c.updateResultDurationLocked(song.ID, song.DurationMs)
			c.media.EnsureRaw(song)
			c.ensureLyricsAsyncLocked(song)
		}
		c.broadcastAllLocked()
	case "close_song":
		ctl.State.DetailSong = ""
		ctl.State.PreviewLyric = ""
		c.pushCtlLocked(ctl)
	case "preview_lyric":
		song := c.detailSongLocked(ctl)
		if song == nil {
			return
		}
		if m.SourceID != "" && song.Track(m.SourceID) == nil {
			c.sendNoticeLocked(ctl, "歌词来源不存在", "error")
			return
		}
		ctl.State.PreviewLyric = m.SourceID
		c.pushCtlLocked(ctl)
	case "select_lyric":
		c.handleSelectLyricLocked(ctl, m.SongID, m.SourceID)
	case "refresh_lyrics":
		c.handleRefreshLyricsLocked(ctl, m.SongID)
	case "set_lyric_offset":
		c.handleSetLyricOffsetLocked(ctl, m.SongID, m.SourceID, m.OffsetMs)
	case "select_page":
		c.handleSelectPageLocked(ctl, m.SongID, m.Page)
	case "add_playlist":
		c.handleAddPlaylistLocked(ctl, m.SongID)
	case "remove_playlist":
		if m.Index == nil {
			c.sendNoticeLocked(ctl, "缺少 index", "error")
			return
		}
		c.handleRemovePlaylistLocked(ctl, *m.Index)
	case "clear_playlist":
		c.handleClearPlaylistLocked(ctl)
	case "play_index":
		if m.Index == nil {
			c.sendNoticeLocked(ctl, "缺少 index", "error")
			return
		}
		if *m.Index < 0 || *m.Index >= len(c.playlist) {
			c.sendNoticeLocked(ctl, "播放列表索引无效", "error")
			return
		}
		c.playIndexLocked(*m.Index)
	case "player":
		c.handlePlayerActionLocked(ctl, m.Action, m.PositionMs)
	default:
		c.sendNoticeLocked(ctl, "未知操作: "+m.Type, "error")
	}
}

const maxLyricManualOffsetMs = 20000

// applyOffsetsToTracksLocked 把用户保存的手动偏移叠加到刚从缓存/来源取得的原始歌词上（只调用一次）。
func (c *Core) applyOffsetsToTracksLocked(songID string, tracks []LyricTrack) {
	m := c.lyricOffsets[songID]
	if len(m) == 0 {
		return
	}
	for i := range tracks {
		if off := m[tracks[i].ID]; off != 0 {
			tracks[i].OffsetMs += off
		}
	}
}

func (c *Core) applySavedOffsetsToCatalog() {
	if len(c.lyricOffsets) == 0 {
		return
	}
	for _, song := range c.cat.All() {
		if song != nil && len(song.Lyrics) > 0 {
			c.applyOffsetsToTracksLocked(song.ID, song.Lyrics)
		}
	}
}

// handleSetLyricOffsetLocked 手动调整某个歌词来源的前/后偏移（最多 ±20 秒）。
// 偏移值保存在 state.json，按歌曲+来源记录；歌词缓存中仍保留来源原始时间轴。
func (c *Core) handleSetLyricOffsetLocked(ctl *Ctl, songID, sourceID string, manualMs int64) {
	song := c.cat.Get(songID)
	if song == nil {
		c.sendNoticeLocked(ctl, "歌曲不存在", "error")
		return
	}
	track := song.Track(sourceID)
	if track == nil {
		c.sendNoticeLocked(ctl, "歌词来源不存在", "error")
		return
	}
	if manualMs > maxLyricManualOffsetMs {
		manualMs = maxLyricManualOffsetMs
	}
	if manualMs < -maxLyricManualOffsetMs {
		manualMs = -maxLyricManualOffsetMs
	}
	// 以 0.1s 为精度归一化，避免滑块浮点误差
	manualMs = (manualMs / 100) * 100
	if c.lyricOffsets[song.ID] == nil {
		c.lyricOffsets[song.ID] = map[string]int64{}
	}
	oldManual := c.lyricOffsets[song.ID][sourceID]
	if oldManual == manualMs {
		return
	}
	oldDesired := c.desiredTrackIDLocked(song)
	track.OffsetMs += manualMs - oldManual
	if manualMs == 0 {
		delete(c.lyricOffsets[song.ID], sourceID)
		if len(c.lyricOffsets[song.ID]) == 0 {
			delete(c.lyricOffsets, song.ID)
		}
	} else {
		c.lyricOffsets[song.ID][sourceID] = manualMs
	}
	newDesired := c.desiredTrackIDLocked(song)
	c.saveLocked()
	// 只有当前使用/自动最优来源受影响或自动选择发生变化时才需要重合成成片
	if c.media != nil && newDesired != "" && (newDesired == track.ID || newDesired != oldDesired) {
		c.media.InvalidateFinal(song.ID)
		c.ensureFinalForSongLocked(song)
	}
	c.broadcastAllLocked()
}

// handleRefreshLyricsLocked 清除该 BV 的歌词缓存并重新获取歌词。
func (c *Core) handleRefreshLyricsLocked(ctl *Ctl, songID string) {
	song := c.cat.Get(songID)
	if song == nil {
		c.sendNoticeLocked(ctl, "歌曲不存在", "error")
		return
	}
	if !c.songInfoReadyForComposeLocked(song) {
		c.sendNoticeLocked(ctl, "正在获取分P信息，请稍候…", "info")
		return
	}
	if c.lyricState[song.ID] == "loading" {
		c.sendNoticeLocked(ctl, "歌词正在获取中…", "info")
		return
	}
	if inv, ok := c.lyricSrc.(interface{ InvalidateLyrics(string, int) error }); ok {
		if err := inv.InvalidateLyrics(song.ID, songPageNumber(song)); err != nil {
			log.Printf("[owk] 清除歌词缓存失败 %s/P%d: %v", song.ID, songPageNumber(song), err)
		}
	}
	c.media.InvalidateFinal(song.ID)
	song.Lyrics = nil
	delete(c.autoLyricSel, song.ID)
	delete(c.lyricOrder, song.ID)
	delete(c.lyricState, song.ID)
	c.lyricState[song.ID] = "loading"
	c.saveLocked()
	c.lyricAt[song.ID] = time.Now()
	for _, ct := range c.ctls {
		if ct.State.DetailSong == song.ID {
			ct.State.PreviewLyric = ""
		}
	}
	c.broadcastAllLocked()
	go c.loadLyrics(song)
	c.sendNoticeLocked(ctl, "正在刷新歌词…", "info")
}

// playIndexLocked 切换到指定歌曲：当前歌曲以及被跳过的前置歌曲一起移除，
// 使新选中的歌曲成为队列第一首。
func (c *Core) playIndexLocked(idx int) {
	if idx < 0 || idx >= len(c.playlist) {
		return
	}
	if idx == c.curIdx {
		c.selectIndexLocked(idx)
		return
	}
	old := c.curIdx
	cancelIDs := make([]string, 0, idx+1)
	for i := 0; i < idx; i++ {
		cancelIDs = append(cancelIDs, c.playlist[i])
	}
	if old > idx {
		cancelIDs = append(cancelIDs, c.playlist[old])
	}
	next := make([]string, 0, len(c.playlist)-idx)
	for i := idx; i < len(c.playlist); i++ {
		if i == old {
			continue
		}
		next = append(next, c.playlist[i])
	}
	c.playlist = next
	if c.media != nil {
		for _, id := range cancelIDs {
			c.media.CancelFinalIfComposing(id)
		}
	}
	c.curIdx = -1
	c.saveLocked()
	c.ensureTopLocked()
	c.selectIndexLocked(0)
	c.broadcastAllLocked()
}

func (c *Core) handleSelectLyricLocked(ctl *Ctl, songID, sourceID string) {
	song := c.cat.Get(songID)
	if song == nil {
		c.sendNoticeLocked(ctl, "歌曲不存在", "error")
		return
	}
	if sourceID != "" && sourceID != noLyricsTrackID && song.Track(sourceID) == nil {
		c.sendNoticeLocked(ctl, "歌词来源不存在", "error")
		return
	}
	if sourceID == "" {
		delete(c.lyricSel, songID)
	} else {
		c.lyricSel[songID] = sourceID
	}
	c.saveLocked()
	for _, ct := range c.ctls {
		if ct.State.DetailSong == songID {
			ct.State.PreviewLyric = ""
		}
	}
	c.ensureFinalForSongLocked(song)
	c.ensureTopLocked()
	c.broadcastAllLocked()
	text := "已恢复自动选择歌词"
	if sourceID == noLyricsTrackID {
		text = "已选择：无歌词（不显示歌词）"
	} else if sourceID != "" {
		if tr := song.Track(sourceID); tr != nil {
			text = "已选择歌词来源：" + tr.Source
		}
	}
	c.sendNoticeLocked(ctl, text, "success")
}

func (c *Core) handleAddPlaylistLocked(ctl *Ctl, songID string) {
	song := c.cat.Get(songID)
	if song == nil {
		c.sendNoticeLocked(ctl, "歌曲不存在", "error")
		return
	}
	c.playlist = append(c.playlist, songID)
	c.saveLocked()
	c.ensureTopLocked()
	idx := len(c.playlist) - 1
	if c.status == "idle" && c.curIdx < 0 {
		c.selectIndexLocked(idx)
	}
	c.broadcastAllLocked()
	c.sendNoticeLocked(ctl, "已加入播放列表："+song.Title, "success")
}

func (c *Core) handleRemovePlaylistLocked(ctl *Ctl, idx int) {
	if idx < 0 || idx >= len(c.playlist) {
		c.sendNoticeLocked(ctl, "播放列表索引无效", "error")
		return
	}
	wasCurrent := c.curIdx == idx
	removedID := c.playlist[idx]
	removedSong := c.cat.Get(removedID)
	c.playlist = append(c.playlist[:idx], c.playlist[idx+1:]...)
	if c.media != nil {
		c.media.CancelFinalIfComposing(removedID)
	}
	if len(c.playlist) == 0 {
		c.stopLocked()
	} else if wasCurrent {
		if idx >= len(c.playlist) {
			c.curIdx = -1
			c.stopLocked()
		} else {
			c.curIdx = -1
			c.selectIndexLocked(idx)
		}
	} else if c.curIdx > idx {
		c.curIdx--
	}
	c.saveLocked()
	c.ensureTopLocked()
	c.broadcastAllLocked()
	if removedSong != nil {
		c.sendNoticeLocked(ctl, "已移除："+removedSong.Title, "info")
	}
}

func (c *Core) handleClearPlaylistLocked(ctl *Ctl) {
	old := append([]string(nil), c.playlist...)
	c.playlist = nil
	c.stopLocked()
	if c.media != nil {
		for _, id := range old {
			c.media.CancelFinalIfComposing(id)
		}
	}
	c.saveLocked()
	c.broadcastAllLocked()
	c.sendNoticeLocked(ctl, "已清空播放列表", "info")
}

func (c *Core) handlePlayerActionLocked(ctl *Ctl, action string, posMs int64) {
	switch action {
	case "toggle":
		switch c.status {
		case "playing":
			c.pauseLocked()
		case "paused":
			c.resumeLocked()
		case "idle":
			if len(c.playlist) > 0 {
				idx := c.curIdx
				if idx < 0 {
					idx = 0
				}
				c.selectIndexLocked(idx)
			}
		case "error":
			if c.curIdx >= 0 {
				c.selectIndexLocked(c.curIdx)
			}
		}
	case "play":
		switch c.status {
		case "paused":
			c.resumeLocked()
		case "idle":
			if len(c.playlist) > 0 {
				idx := c.curIdx
				if idx < 0 {
					idx = 0
				}
				c.selectIndexLocked(idx)
			}
		case "error":
			if c.curIdx >= 0 {
				c.selectIndexLocked(c.curIdx)
			}
		}
	case "pause":
		if c.status == "playing" {
			c.pauseLocked()
		}
	case "seek":
		if c.curIdx >= 0 && (c.status == "playing" || c.status == "paused") {
			pos := clampInt64(posMs, 0, c.dur)
			c.position = pos
			c.enqueueToMVLocked(map[string]any{"type": "seek", "positionMs": pos})
			c.broadcastPlayerLocked()
		}
	case "next":
		c.nextLocked()
	case "prev":
		c.prevLocked()
	default:
		c.sendNoticeLocked(ctl, "未知控制动作: "+action, "error")
	}
}
