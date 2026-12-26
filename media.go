package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

type RawState struct {
	SongID   string
	Status   string // processing | ready | failed
	Stage    string
	Page     int
	Progress int
	Path     string
	URL      string
	DurMs    int64
	Error    string
	Rev      string
}

// ComposeContext 是生成独立片头所需的播放列表上下文（由 Core 按歌曲在列表中的位置计算）。
type ComposeContext struct {
	Key  string   // 上下文签名（用于缓存失效）
	List []string // 列表前 5 首（从当前歌曲开始）标题
	Next string   // 即将播放的歌曲标题；空表示无下一首
}

type FinalState struct {
	SongID     string
	TrackID    string
	ComposeKey string
	ContextKey string
	Gen        int
	Status     string // pending | processing | ready | failed
	Stage      string
	Progress   int
	Path       string
	DurMs      int64
	MVMs       int64
	Error      string
	Rev        string
}

type finalSidecar struct {
	SongID     string `json:"songId"`
	TrackID    string `json:"trackId"`
	ComposeKey string `json:"composeKey"`
	ContextKey string `json:"contextKey"`
	DurMs      int64  `json:"durMs"`
	MVMs       int64  `json:"mvMs"`
}

type CompState struct {
	SongID string
	Key    string
	Path   string
	DurMs  int64
	MVMs   int64
	Rev    string
}

type compSidecar struct {
	SongID string `json:"songId"`
	Key    string `json:"key"`
	DurMs  int64  `json:"durMs"`
	MVMs   int64  `json:"mvMs"`
}

type IntroState struct {
	SongID string
	Key    string
	Path   string
	DurMs  int64
	Rev    string
}

type introSidecar struct {
	SongID string `json:"songId"`
	Key    string `json:"key"`
	DurMs  int64  `json:"durMs"`
}

type finalCancelEntry struct {
	gen    int
	cancel context.CancelFunc
}

type finalJob struct {
	song       *Song
	trackID    string
	composeCtx ComposeContext
	gen        int
	jobCtx     context.Context
}

type Media struct {
	cfg    Config
	cat    *Catalog
	mvSrc  MVSource
	notify func(string)

	mu              sync.Mutex
	raw             map[string]*RawState
	rawBuilding     map[string]chan struct{}
	rawBuildingPage map[string]int
	rawGen          map[string]int
	final           map[string]*FinalState
	gen             map[string]int
	comp            map[string]*CompState
	intro           map[string]*IntroState
	finalCancel     map[string]finalCancelEntry
	finalQueue      []finalJob
	finalWake       chan struct{}
	finalWorkerOnce sync.Once
	encoderOnce     sync.Once
	encoder         encoderSelection

	mvDir     string
	finalDir  string
	compDir   string
	introDir  string
	assetsDir string
	tmpDir    string
	qrPath    string
}

func NewMedia(cfg Config, cat *Catalog, notify func(string)) (*Media, error) {
	if !filepath.IsAbs(cfg.DataDir) {
		if abs, err := filepath.Abs(cfg.DataDir); err == nil {
			cfg.DataDir = abs
		}
	}
	mvDir, finalDir, assetsDir, tmpDir := cfg.Dirs()
	compDir := filepath.Join(filepath.Dir(finalDir), "comp")
	introDir := filepath.Join(filepath.Dir(finalDir), "intro")
	for _, d := range []string{mvDir, finalDir, assetsDir, tmpDir, compDir, introDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, err
		}
	}
	m := &Media{
		cfg:             cfg,
		cat:             cat,
		mvSrc:           NewMVSource(cfg),
		notify:          notify,
		raw:             make(map[string]*RawState),
		rawBuilding:     make(map[string]chan struct{}),
		rawBuildingPage: make(map[string]int),
		rawGen:          make(map[string]int),
		final:           make(map[string]*FinalState),
		gen:             make(map[string]int),
		comp:            make(map[string]*CompState),
		intro:           make(map[string]*IntroState),
		finalCancel:     make(map[string]finalCancelEntry),
		finalWake:       make(chan struct{}, 1),
		mvDir:           mvDir,
		finalDir:        finalDir,
		compDir:         compDir,
		introDir:        introDir,
		assetsDir:       assetsDir,
		tmpDir:          tmpDir,
		qrPath:          filepath.Join(assetsDir, "qr.png"),
	}
	if err := m.prepareAssets(); err != nil {
		return nil, err
	}
	m.loadExisting()
	return m, nil
}

func (m *Media) fire(songID string) {
	if m.notify != nil {
		m.notify(songID)
	}
}

func (m *Media) prepareAssets() error {
	png, err := qrcode.Encode(m.cfg.PublicURL+"/mobile/", qrcode.Medium, 512)
	if err != nil {
		return fmt.Errorf("生成控制端二维码失败: %w", err)
	}
	if err := os.WriteFile(m.qrPath, png, 0o644); err != nil {
		return err
	}
	return nil
}

func (m *Media) loadExisting() {
	for _, song := range m.cat.All() {
		rawPath := filepath.Join(m.mvDir, rawMVFileName(song))
		if st, err := os.Stat(rawPath); err == nil && st.Mode().IsRegular() {
			dur, err := m.probeDurMs(rawPath)
			if err != nil || dur <= 0 {
				dur = song.DurationMs
			}
			rev := revOf(rawPath)
			m.raw[song.ID] = &RawState{SongID: song.ID, Status: "ready", Stage: "完成", Page: songPageNumber(song), Progress: 100, Path: rawPath, URL: "/media/mv/" + filepath.Base(rawPath) + "?v=" + rev, DurMs: dur, Rev: rev}
		}
		// 读取独立的合成层/片头层缓存
		compPath := filepath.Join(m.compDir, song.ID+".mp4")
		if st, err := os.Stat(compPath); err == nil && st.Mode().IsRegular() {
			var cs compSidecar
			if b, err := os.ReadFile(filepath.Join(m.compDir, song.ID+".json")); err == nil && json.Unmarshal(b, &cs) == nil && cs.Key != "" {
				m.comp[song.ID] = &CompState{SongID: song.ID, Key: cs.Key, Path: compPath, DurMs: cs.DurMs, MVMs: cs.MVMs, Rev: revOf(compPath)}
			}
		}
		introPath := filepath.Join(m.introDir, song.ID+".mp4")
		if st, err := os.Stat(introPath); err == nil && st.Mode().IsRegular() {
			var is introSidecar
			if b, err := os.ReadFile(filepath.Join(m.introDir, song.ID+".json")); err == nil && json.Unmarshal(b, &is) == nil && is.Key != "" {
				m.intro[song.ID] = &IntroState{SongID: song.ID, Key: is.Key, Path: introPath, DurMs: is.DurMs, Rev: revOf(introPath)}
			}
		}
		finalPath := filepath.Join(m.finalDir, song.ID+".mp4")
		sidePath := filepath.Join(m.finalDir, song.ID+".json")
		if _, err := os.Stat(finalPath); err != nil {
			continue
		}
		var side finalSidecar
		b, err := os.ReadFile(sidePath)
		if err != nil || json.Unmarshal(b, &side) != nil || side.TrackID == "" || side.ComposeKey != m.composeKey() {
			continue
		}
		m.final[song.ID] = &FinalState{
			SongID:     song.ID,
			TrackID:    side.TrackID,
			ComposeKey: side.ComposeKey,
			ContextKey: side.ContextKey,
			Status:     "ready",
			Stage:      "完成",
			Progress:   100,
			Path:       finalPath,
			DurMs:      side.DurMs,
			MVMs:       side.MVMs,
			Rev:        revOf(finalPath),
		}
	}
}

func (m *Media) probeDurMs(path string) (int64, error) {
	cmd := exec.Command(m.cfg.FFprobe, "-v", "error", "-show_entries", "format=duration", "-of", "default=nw=1:nk=1", path)
	out, err := cmd.Output()
	if err != nil {
		return 0, fmt.Errorf("ffprobe duration: %w", err)
	}
	s := strings.TrimSpace(string(out))
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, fmt.Errorf("ffprobe duration parse %q: %w", s, err)
	}
	return int64(f * 1000), nil
}

func (m *Media) probeHasAudio(path string) bool {
	cmd := exec.Command(m.cfg.FFprobe, "-v", "error", "-select_streams", "a:0", "-show_entries", "stream=index", "-of", "csv=p=0", path)
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) != ""
}

func runFFmpegCmd(cfg Config, dir string, args ...string) error {
	cmd := exec.Command(cfg.FFmpeg, args...)
	cmd.Dir = dir
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(buf.String())
		if len(msg) > 2000 {
			msg = msg[len(msg)-2000:]
		}
		return fmt.Errorf("ffmpeg: %w: %s", err, msg)
	}
	return nil
}

func (m *Media) runFFmpeg(dir string, args ...string) error {
	return runFFmpegCmd(m.cfg, dir, args...)
}

// EnsureRaw 异步生成/缓存原始 MV（不含歌词/二维码/片头）。
func (m *Media) EnsureRaw(song *Song) {
	if song == nil {
		return
	}
	m.mu.Lock()
	_, _ = m.ensureRawLocked(song)
	m.mu.Unlock()
}

func rawMVFileName(song *Song) string {
	return fmt.Sprintf("%s-p%d.mp4", song.ID, songPageNumber(song))
}

func (m *Media) ensureRawLocked(song *Song) (<-chan struct{}, bool) {
	page := songPageNumber(song)
	if st := m.raw[song.ID]; st != nil && st.Status == "ready" && st.Page == page && fileExists(st.Path) {
		ch := make(chan struct{})
		close(ch)
		return ch, false
	}
	if ch, ok := m.rawBuilding[song.ID]; ok && m.rawBuildingPage[song.ID] == page {
		return ch, false
	}
	m.rawGen[song.ID]++
	gen := m.rawGen[song.ID]
	ch := make(chan struct{})
	m.rawBuilding[song.ID] = ch
	m.rawBuildingPage[song.ID] = page
	songCopy := *song
	songCopy.Page = page
	m.raw[song.ID] = &RawState{SongID: song.ID, Status: "processing", Stage: "获取原始 MV", Page: page}
	go func() {
		err := m.buildRawMV(&songCopy, func(p MVProgress) {
			m.updateRawProgress(song.ID, gen, p)
		})
		m.mu.Lock()
		current := m.rawGen[song.ID] == gen
		if current {
			delete(m.rawBuilding, song.ID)
			delete(m.rawBuildingPage, song.ID)
			if err != nil {
				log.Printf("[owk] 获取 MV 失败 %s/P%d: %v", song.ID, page, err)
				m.raw[song.ID] = &RawState{SongID: song.ID, Status: "failed", Page: page, Error: err.Error()}
			} else {
				p := filepath.Join(m.mvDir, rawMVFileName(&songCopy))
				dur, derr := m.probeDurMs(p)
				if derr != nil || dur <= 0 {
					dur = songCopy.DurationMs
				}
				rev := revOf(p)
				m.raw[song.ID] = &RawState{SongID: song.ID, Status: "ready", Stage: "完成", Page: page, Progress: 100, Path: p, URL: "/media/mv/" + filepath.Base(p) + "?v=" + rev, DurMs: dur, Rev: rev}
			}
		}
		m.mu.Unlock()
		close(ch)
		if current {
			m.fire(song.ID)
		}
	}()
	return ch, true
}

func (m *Media) updateRawProgress(songID string, gen int, p MVProgress) {
	m.mu.Lock()
	if m.rawGen[songID] != gen {
		m.mu.Unlock()
		return
	}
	st := m.raw[songID]
	if st == nil || st.Status != "processing" {
		m.mu.Unlock()
		return
	}
	oldStage, oldPct := st.Stage, st.Progress
	if p.Stage != "" {
		st.Stage = p.Stage
	}
	if p.Percent < 0 {
		p.Percent = 0
	}
	if p.Percent > 100 {
		p.Percent = 100
	}
	st.Progress = p.Percent
	changed := st.Stage != oldStage || st.Progress/3 != oldPct/3 || st.Progress == 100
	m.mu.Unlock()
	if changed {
		m.fire(songID)
	}
}

func (m *Media) rawReady(song *Song) <-chan struct{} {
	m.mu.Lock()
	ch, _ := m.ensureRawLocked(song)
	m.mu.Unlock()
	return ch
}

func (m *Media) RawState(songID string) RawState {
	m.mu.Lock()
	defer m.mu.Unlock()
	if st := m.raw[songID]; st != nil {
		return *st
	}
	return RawState{SongID: songID}
}

func (m *Media) FinalState(songID string) FinalState {
	m.mu.Lock()
	defer m.mu.Unlock()
	if st := m.final[songID]; st != nil {
		return *st
	}
	return FinalState{SongID: songID}
}

// EnsureFinal 确保最终成片（独立片头 + 已缓存/生成的歌词画面层）按 trackID 与播放列表上下文生成。
func (m *Media) EnsureFinal(song *Song, trackID string, ctx ComposeContext) {
	if song == nil || trackID == "" {
		return
	}
	m.mu.Lock()
	if st := m.final[song.ID]; st != nil {
		// 片头已改由 MV 页面用 HTML 布局绘制，成片只包含合成层，不再依赖播放列表上下文。
		if st.TrackID == trackID {
			if st.Status == "ready" && st.ComposeKey == m.composeKey() && fileExists(st.Path) {
				m.mu.Unlock()
				return
			}
			if st.Status == "pending" || st.Status == "processing" {
				m.mu.Unlock()
				return
			}
		}
	}
	if ent, ok := m.finalCancel[song.ID]; ok {
		ent.cancel()
		delete(m.finalCancel, song.ID)
	}
	m.gen[song.ID]++
	gen := m.gen[song.ID]
	jobCtx, cancel := context.WithCancel(context.Background())
	m.finalCancel[song.ID] = finalCancelEntry{gen: gen, cancel: cancel}
	m.final[song.ID] = &FinalState{SongID: song.ID, TrackID: trackID, ContextKey: ctx.Key, Gen: gen, Status: "pending", Stage: "排队中", Progress: 0}
	if m.finalWake == nil {
		m.finalWake = make(chan struct{}, 1)
	}
	m.finalQueue = append(m.finalQueue, finalJob{song: song, trackID: trackID, composeCtx: ctx, gen: gen, jobCtx: jobCtx})
	m.finalWorkerOnce.Do(func() { go m.finalWorker() })
	select {
	case m.finalWake <- struct{}{}:
	default:
	}
	m.mu.Unlock()
}

// finalWorker 按 EnsureFinal 的入队顺序串行执行成片任务。
// 之前直接启动多个 goroutine 抢一个通道，后入队的歌曲可能先拿到工作槽，
// 导致播放列表中靠前的歌曲一直显示“排队中”。
func (m *Media) finalWorker() {
	for {
		m.mu.Lock()
		if len(m.finalQueue) == 0 {
			m.mu.Unlock()
			<-m.finalWake
			continue
		}
		job := m.finalQueue[0]
		m.finalQueue = m.finalQueue[1:]
		m.mu.Unlock()
		m.runFinal(job.song, job.trackID, job.composeCtx, job.gen, job.jobCtx)
	}
}

// InvalidateFinal 使某个歌曲当前成片状态失效并立即结束正在进行的合成进程。
func (m *Media) InvalidateFinal(songID string) {
	m.mu.Lock()
	m.gen[songID]++
	if ent, ok := m.finalCancel[songID]; ok {
		ent.cancel()
		delete(m.finalCancel, songID)
	}
	delete(m.final, songID)
	m.mu.Unlock()
}

// CancelFinalIfComposing 在歌曲从播放列表被移除时取消其进行中的合成，并清理该歌曲的成片/中间产物。
func (m *Media) CancelFinalIfComposing(songID string) {
	m.mu.Lock()
	st := m.final[songID]
	ent, active := m.finalCancel[songID]
	composing := active || (st != nil && (st.Status == "pending" || st.Status == "processing"))
	if !composing {
		m.mu.Unlock()
		return
	}
	m.gen[songID]++
	if active {
		ent.cancel()
		delete(m.finalCancel, songID)
	}
	delete(m.final, songID)
	delete(m.comp, songID)
	delete(m.intro, songID)
	m.mu.Unlock()
	for _, f := range []string{
		filepath.Join(m.finalDir, songID+".mp4"),
		filepath.Join(m.finalDir, songID+".json"),
		filepath.Join(m.compDir, songID+".mp4"),
		filepath.Join(m.compDir, songID+".json"),
		filepath.Join(m.introDir, songID+".mp4"),
		filepath.Join(m.introDir, songID+".json"),
	} {
		os.Remove(f)
	}
}

func (m *Media) stageFinalProgress(songID string, gen int, stage string, pct int) bool {
	m.mu.Lock()
	st := m.final[songID]
	if st == nil || st.Gen != gen {
		m.mu.Unlock()
		return false
	}
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	changed := st.Status != "processing" || st.Stage != stage || st.Progress != pct || st.Error != ""
	st.Status = "processing"
	st.Stage = stage
	st.Progress = pct
	st.Error = ""
	m.mu.Unlock()
	if changed {
		m.fire(songID)
	}
	return true
}

func (m *Media) finalGenCurrent(songID string, gen int) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.final[songID]
	return st != nil && st.Gen == gen
}

func (m *Media) failFinal(songID string, gen int, err error) {
	if err == nil {
		err = errors.New("unknown error")
	}
	log.Printf("[owk] 合成失败 %s: %v", songID, err)
	m.mu.Lock()
	st := m.final[songID]
	if st == nil || st.Gen != gen {
		m.mu.Unlock()
		return
	}
	st.Status = "failed"
	st.Stage = "失败"
	st.Error = err.Error()
	m.mu.Unlock()
	m.fire(songID)
}

func (m *Media) ensureEncoder() encoderSelection {
	m.encoderOnce.Do(func() {
		m.encoder = detectVideoEncoder(m.cfg)
		if m.encoder.Kind == "h264_vaapi" && m.encoder.Driver != "" {
			_ = os.Setenv("LIBVA_DRIVER_NAME", m.encoder.Driver)
		}
		log.Printf("[owk] 视频编码器: %s", m.encoder.describe())
	})
	return m.encoder
}

func (m *Media) encoderProfile() encodeProfile {
	return encoderProfileFor(m.ensureEncoder(), m.cfg)
}

func (m *Media) videoEncodeArgs() []string {
	return m.encoderProfile().VideoArgs
}

var errStaleJob = errors.New("stale final job")

func (m *Media) getComp(songID, key string) *CompState {
	m.mu.Lock()
	defer m.mu.Unlock()
	if cs := m.comp[songID]; cs != nil && cs.Key == key && fileExists(cs.Path) {
		cp := *cs
		return &cp
	}
	return nil
}

func (m *Media) getIntro(songID, key string) *IntroState {
	m.mu.Lock()
	defer m.mu.Unlock()
	if is := m.intro[songID]; is != nil && is.Key == key && fileExists(is.Path) {
		cp := *is
		return &cp
	}
	return nil
}

func compCacheKey(m *Media, song *Song, trackID string, track *LyricTrack, raw RawState, encoder string) string {
	trackJSON := "none"
	if track != nil {
		if b, err := json.Marshal(track); err == nil {
			trackJSON = string(b)
		}
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%s|%s|%d", m.composeKey(), encoder, trackID, trackJSON, raw.Rev, songPageNumber(song))))
	return fmt.Sprintf("%x", sum[:])
}

func introCacheKey(m *Media, title string, list []string, encoder string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%d|%s|%s", m.composeKey(), encoder, m.cfg.IntroMs, title, strings.Join(list, "\x1f"))))
	return fmt.Sprintf("%x", sum[:])
}

// ensureCompCache 复用/生成“MV+歌词+二维码”合成层；该层不依赖播放列表上下文。
func (m *Media) ensureCompCache(jobCtx context.Context, song *Song, trackID string, track *LyricTrack, raw RawState, gen int) (string, int64, error) {
	key := compCacheKey(m, song, trackID, track, raw, m.ensureEncoder().cacheKey())
	if cs := m.getComp(song.ID, key); cs != nil {
		return cs.Path, cs.DurMs, nil
	}
	hasLyrics := trackID != noLyricsTrackID && track != nil
	if !m.stageFinalProgress(song.ID, gen, "元数据准备", 12) {
		return "", 0, errStaleJob
	}
	workDir, err := os.MkdirTemp(m.tmpDir, "comp-"+song.ID+"-")
	if err != nil {
		return "", 0, err
	}
	defer os.RemoveAll(workDir)
	if hasLyrics {
		ass := buildASS(track, 0, raw.DurMs, m.cfg.Width, m.cfg.Height, m.cfg.AssFont)
		if err := os.WriteFile(filepath.Join(workDir, "lyrics.ass"), []byte(ass), 0o644); err != nil {
			return "", 0, err
		}
	}
	if !m.stageFinalProgress(song.ID, gen, "合成歌词与画面", 15) {
		return "", 0, errStaleJob
	}
	tmpOut := filepath.Join(workDir, "comp.mp4")
	if err := m.composeMV(jobCtx, raw, workDir, tmpOut, hasLyrics, func(p int) {
		m.stageFinalProgress(song.ID, gen, "合成歌词与画面", 15+p*84/100)
	}); err != nil {
		return "", 0, err
	}
	if err := jobCtx.Err(); err != nil {
		return "", 0, err
	}
	compPath := filepath.Join(m.compDir, song.ID+".mp4")
	side := compSidecar{SongID: song.ID, Key: key, DurMs: raw.DurMs, MVMs: raw.DurMs}
	m.mu.Lock()
	if m.gen[song.ID] != gen {
		m.mu.Unlock()
		return "", 0, errStaleJob
	}
	if err := os.Rename(tmpOut, compPath); err != nil {
		m.mu.Unlock()
		return "", 0, err
	}
	if err := writeFileAtomic(filepath.Join(m.compDir, song.ID+".json"), mustJSON(side)); err != nil {
		m.mu.Unlock()
		return "", 0, err
	}
	m.comp[song.ID] = &CompState{SongID: song.ID, Key: key, Path: compPath, DurMs: raw.DurMs, MVMs: raw.DurMs, Rev: revOf(compPath)}
	m.mu.Unlock()
	return compPath, raw.DurMs, nil
}

// ensureIntroCache 复用/生成独立片头；片头只依赖歌名、播放列表前 5 首与编码参数。
func (m *Media) ensureIntroCache(jobCtx context.Context, song *Song, ctx ComposeContext, gen int) (string, int64, error) {
	if m.cfg.IntroMs <= 0 {
		return "", 0, nil
	}
	key := introCacheKey(m, song.Title, ctx.List, m.ensureEncoder().cacheKey())
	if is := m.getIntro(song.ID, key); is != nil {
		return is.Path, is.DurMs, nil
	}
	if !m.stageFinalProgress(song.ID, gen, "生成片头", 90) {
		return "", 0, errStaleJob
	}
	workDir, err := os.MkdirTemp(m.tmpDir, "intro-"+song.ID+"-")
	if err != nil {
		return "", 0, err
	}
	defer os.RemoveAll(workDir)
	tmp := filepath.Join(workDir, "intro.mp4")
	if err := genIntroCard(jobCtx, m.cfg, m.qrPath, workDir, tmp, m.cfg.IntroMs, song.Title, ctx.List, m.encoderProfile(), func(p int) {
		m.stageFinalProgress(song.ID, gen, "生成片头", 90+p*8/100)
	}); err != nil {
		return "", 0, err
	}
	if err := jobCtx.Err(); err != nil {
		return "", 0, err
	}
	introPath := filepath.Join(m.introDir, song.ID+".mp4")
	side := introSidecar{SongID: song.ID, Key: key, DurMs: m.cfg.IntroMs}
	m.mu.Lock()
	if m.gen[song.ID] != gen {
		m.mu.Unlock()
		return "", 0, errStaleJob
	}
	if err := os.Rename(tmp, introPath); err != nil {
		m.mu.Unlock()
		return "", 0, err
	}
	if err := writeFileAtomic(filepath.Join(m.introDir, song.ID+".json"), mustJSON(side)); err != nil {
		m.mu.Unlock()
		return "", 0, err
	}
	m.intro[song.ID] = &IntroState{SongID: song.ID, Key: key, Path: introPath, DurMs: m.cfg.IntroMs, Rev: revOf(introPath)}
	m.mu.Unlock()
	return introPath, m.cfg.IntroMs, nil
}

func (m *Media) runFinal(song *Song, trackID string, ctx ComposeContext, gen int, jobCtx context.Context) {
	defer func() {
		m.mu.Lock()
		if ent, ok := m.finalCancel[song.ID]; ok && ent.gen == gen {
			ent.cancel()
			delete(m.finalCancel, song.ID)
		}
		m.mu.Unlock()
	}()
	if jobCtx.Err() != nil {
		return
	}
	if !m.stageFinalProgress(song.ID, gen, "元数据准备", 0) {
		return
	}
	ch := m.rawReady(song)
	raw := m.RawState(song.ID)
	if raw.Status != "ready" {
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
	waitRaw:
		for {
			select {
			case <-jobCtx.Done():
				return
			case <-ch:
				break waitRaw
			case <-ticker.C:
				if !m.finalGenCurrent(song.ID, gen) {
					return
				}
				rs := m.RawState(song.ID)
				detail := rs.Stage
				if detail == "" {
					detail = "获取原始 MV"
				}
				stage := metadataPrepStage(detail)
				if rs.Status == "ready" {
					stage = "元数据准备"
				}
				m.stageFinalProgress(song.ID, gen, stage, rs.Progress*12/100)
			}
		}
		raw = m.RawState(song.ID)
	}
	if jobCtx.Err() != nil {
		return
	}
	if raw.Status != "ready" {
		m.failFinal(song.ID, gen, fmt.Errorf("MV 生成失败: %s", raw.Error))
		return
	}
	if !m.stageFinalProgress(song.ID, gen, "元数据准备", 12) {
		return
	}
	var track *LyricTrack
	if trackID != noLyricsTrackID {
		track = song.Track(trackID)
		if track == nil {
			m.failFinal(song.ID, gen, fmt.Errorf("歌词来源不存在: %s", trackID))
			return
		}
	}
	compPath, compDur, err := m.ensureCompCache(jobCtx, song, trackID, track, raw, gen)
	if err != nil {
		if errors.Is(err, errStaleJob) || jobCtx.Err() != nil {
			return
		}
		m.failFinal(song.ID, gen, err)
		return
	}
	if !m.stageFinalProgress(song.ID, gen, "合成歌词与画面", 99) {
		return
	}
	workDir, err := os.MkdirTemp(m.tmpDir, "final-"+song.ID+"-")
	if err != nil {
		m.failFinal(song.ID, gen, err)
		return
	}
	defer os.RemoveAll(workDir)
	outTmp := filepath.Join(workDir, "final.mp4")
	// 片头不再烧录进视频；成片直接使用合成层，播放时由 MV 页面先展示 HTML 片头。
	if err := linkOrCopy(compPath, outTmp); err != nil {
		m.failFinal(song.ID, gen, err)
		return
	}
	dur, err := m.probeDurMs(outTmp)
	if err != nil || dur <= 0 {
		if dur <= 0 {
			dur = compDur
		}
	}
	if jobCtx.Err() != nil {
		return
	}
	m.mu.Lock()
	if m.gen[song.ID] != gen {
		m.mu.Unlock()
		return
	}
	finalPath := filepath.Join(m.finalDir, song.ID+".mp4")
	if err := os.Rename(outTmp, finalPath); err != nil {
		m.mu.Unlock()
		m.failFinal(song.ID, gen, err)
		return
	}
	side := finalSidecar{SongID: song.ID, TrackID: trackID, ComposeKey: m.composeKey(), ContextKey: ctx.Key, DurMs: dur, MVMs: raw.DurMs}
	if err := writeFileAtomic(filepath.Join(m.finalDir, song.ID+".json"), mustJSON(side)); err != nil {
		m.mu.Unlock()
		m.failFinal(song.ID, gen, err)
		return
	}
	rev := revOf(finalPath)
	m.final[song.ID] = &FinalState{
		SongID:     song.ID,
		TrackID:    trackID,
		ComposeKey: m.composeKey(),
		ContextKey: ctx.Key,
		Gen:        gen,
		Status:     "ready",
		Stage:      "完成",
		Progress:   100,
		Path:       finalPath,
		DurMs:      dur,
		MVMs:       raw.DurMs,
		Rev:        rev,
	}
	m.mu.Unlock()
	m.fire(song.ID)
}

func (m *Media) buildRawMV(song *Song, progress func(MVProgress)) error {
	workDir, err := os.MkdirTemp(m.tmpDir, "raw-"+song.ID+"-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(workDir)
	outTmp := filepath.Join(workDir, "mv.mp4")
	if err := m.mvSrc.FetchMV(context.Background(), song, outTmp, progress); err != nil {
		return err
	}
	if !fileExists(outTmp) {
		return fmt.Errorf("MV 源 %s 未产出文件", m.mvSrc.Name())
	}
	return os.Rename(outTmp, filepath.Join(m.mvDir, rawMVFileName(song)))
}

func (m *Media) composeMV(jobCtx context.Context, raw RawState, workDir, outPath string, hasLyrics bool, onProgress func(int)) error {
	profile := m.encoderProfile()
	hasAudio := m.probeHasAudio(raw.Path)
	durSec := fmt.Sprintf("%.3f", float64(raw.DurMs)/1000)
	qrSize := m.cfg.Height / 4
	if qrSize < 80 {
		qrSize = 80
	}
	pad := m.cfg.Height / 30
	if pad < 12 {
		pad = 12
	}
	if err := os.WriteFile(filepath.Join(workDir, "wm_top.txt"), []byte(watermarkTopText), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(workDir, "wm_bottom.txt"), []byte(watermarkBottomText), 0o644); err != nil {
		return err
	}
	filter := fmt.Sprintf(
		"[0:v]scale=%d:%d:force_original_aspect_ratio=decrease,pad=%d:%d:(ow-iw)/2:(oh-ih)/2:color=black,setsar=1,fps=%d[base];[1:v]format=rgba,scale=%d:%d,colorchannelmixer=aa=%s[q]",
		m.cfg.Width, m.cfg.Height, m.cfg.Width, m.cfg.Height, m.cfg.FPS,
		qrSize, qrSize, qrOverlayAlpha,
	)
	if hasLyrics {
		filter += ";[base]ass=lyrics.ass[ly];[ly][q]overlay=W-w-" + strconv.Itoa(pad) + ":" + strconv.Itoa(pad)
	} else {
		filter += ";[base][q]overlay=W-w-" + strconv.Itoa(pad) + ":" + strconv.Itoa(pad)
	}
	filter += watermarkDrawtexts(m.cfg, pad, "wm_top.txt", "wm_bottom.txt") + "," + profile.FilterTail + "[v]"
	args := []string{"-y", "-hide_banner", "-loglevel", "error"}
	args = append(args, profile.DecodeInputArgs...)
	args = append(args, "-i", raw.Path, "-i", m.qrPath)
	if !hasAudio {
		args = append(args, "-f", "lavfi", "-t", durSec, "-i", "anullsrc=r=48000:cl=stereo")
	}
	args = append(args, "-filter_complex", filter, "-map", "[v]")
	if hasAudio {
		args = append(args, "-map", "0:a:0")
	} else {
		args = append(args, "-map", "2:a:0")
	}
	args = append(args, profile.VideoArgs...)
	args = append(args,
		"-c:a", "aac", "-b:a", "128k", "-ar", "48000", "-ac", "2",
		"-t", durSec, outPath,
	)
	return runFFmpegCmdProgress(jobCtx, m.cfg, workDir, raw.DurMs, onProgress, args...)
}

func linkOrCopy(src, dst string) error {
	if err := os.Link(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func (m *Media) concatFinal(jobCtx context.Context, workDir, introPath, compPath, outPath string, totalMs int64, onProgress func(int)) error {
	var list strings.Builder
	if introPath != "" {
		list.WriteString("file '" + escapeConcatPath(introPath) + "'\n")
	}
	list.WriteString("file '" + escapeConcatPath(compPath) + "'\n")
	if err := os.WriteFile(filepath.Join(workDir, "concat.txt"), []byte(list.String()), 0o644); err != nil {
		return err
	}
	copyArgs := []string{
		"-y", "-hide_banner", "-loglevel", "error",
		"-f", "concat", "-safe", "0", "-i", "concat.txt",
		"-c", "copy", "-movflags", "+faststart", outPath,
	}
	if err := runFFmpegCmdProgress(jobCtx, m.cfg, workDir, totalMs, onProgress, copyArgs...); err == nil {
		return nil
	} else if jobCtx.Err() != nil {
		return jobCtx.Err()
	} else {
		log.Printf("[owk] concat copy 失败，回退重编码: %v", err)
	}
	args := []string{"-y", "-hide_banner", "-loglevel", "error"}
	filter := ""
	count := 0
	if introPath != "" {
		args = append(args, "-i", introPath)
		filter += "[" + strconv.Itoa(count) + ":v][" + strconv.Itoa(count) + ":a]"
		count++
	}
	args = append(args, "-i", compPath)
	filter += "[" + strconv.Itoa(count) + ":v][" + strconv.Itoa(count) + ":a]"
	count++
	filter += "concat=n=" + strconv.Itoa(count) + ":v=1:a=1[v][a]"
	args = append(args, "-filter_complex", filter, "-map", "[v]", "-map", "[a]")
	// 兜底重编码保持软件编码，避免 VAAPI 需要额外上传滤镜链。
	args = append(args, videoEncodeArgs("libx264", m.cfg)...)
	args = append(args,
		"-c:a", "aac", "-b:a", "128k", "-ar", "48000", "-ac", "2",
		"-movflags", "+faststart", outPath,
	)
	return runFFmpegCmdProgress(jobCtx, m.cfg, workDir, totalMs, onProgress, args...)
}

func (m *Media) QRPath() string { return m.qrPath }

func (m *Media) composeKey() string {
	return fmt.Sprintf("v12|%s|%d|%d|%d|%s|%s|%s", m.cfg.PublicURL, m.cfg.Width, m.cfg.Height, m.cfg.FPS, m.cfg.AssFont, m.mvSrc.Name(), m.cfg.VideoEncoder)
}

func (m *Media) ComposedURL(songID, rev string) string {
	return "/media/final/" + songID + ".mp4?v=" + rev
}

func revOf(path string) string {
	st, err := os.Stat(path)
	if err != nil {
		return "0"
	}
	return strconv.FormatInt(st.ModTime().UnixNano(), 10)
}

func fileExists(path string) bool {
	if path == "" {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

func escapeConcatPath(p string) string {
	abs, err := filepath.Abs(p)
	if err == nil {
		p = abs
	}
	return strings.ReplaceAll(p, "'", "'\\''")
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte("{}")
	}
	return b
}

func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
