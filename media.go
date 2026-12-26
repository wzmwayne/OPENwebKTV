package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// ComposeContext 是合成片头/片尾所需的播放列表上下文（由 Core 按歌曲在列表中的位置计算）。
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
	sem             chan struct{}

	mvDir     string
	finalDir  string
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
	for _, d := range []string{mvDir, finalDir, assetsDir, tmpDir} {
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
		sem:             make(chan struct{}, 2),
		mvDir:           mvDir,
		finalDir:        finalDir,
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

// EnsureRaw 异步生成/缓存演示 MV（原始 MV，不含歌词/二维码/片头片尾）。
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

// EnsureFinal 确保最终成片（动态片头 + MV+歌词+二维码 + 动态片尾）按 trackID 与播放列表上下文生成。
func (m *Media) EnsureFinal(song *Song, trackID string, ctx ComposeContext) {
	if song == nil || trackID == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if st := m.final[song.ID]; st != nil {
		if st.TrackID == trackID && st.ContextKey == ctx.Key {
			if st.Status == "ready" && st.ComposeKey == m.composeKey() && fileExists(st.Path) {
				return
			}
			if st.Status == "pending" || st.Status == "processing" {
				return
			}
		}
	}
	m.gen[song.ID]++
	gen := m.gen[song.ID]
	m.final[song.ID] = &FinalState{SongID: song.ID, TrackID: trackID, ContextKey: ctx.Key, Gen: gen, Status: "pending", Stage: "排队中", Progress: 0}
	go m.runFinal(song, trackID, ctx, gen)
}

// InvalidateFinal 使某个歌曲当前成片状态失效（刷新歌词后强制按新歌词重合成）。
func (m *Media) InvalidateFinal(songID string) {
	m.mu.Lock()
	m.gen[songID]++
	delete(m.final, songID)
	m.mu.Unlock()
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

func (m *Media) runFinal(song *Song, trackID string, ctx ComposeContext, gen int) {
	m.sem <- struct{}{}
	defer func() { <-m.sem }()

	if !m.stageFinalProgress(song.ID, gen, "准备素材", 0) {
		return
	}
	ch := m.rawReady(song)
	raw := m.RawState(song.ID)
	if raw.Status != "ready" {
		ticker := time.NewTicker(250 * time.Millisecond)
	waitRaw:
		for {
			select {
			case <-ch:
				break waitRaw
			case <-ticker.C:
				rs := m.RawState(song.ID)
				if !m.finalGenCurrent(song.ID, gen) {
					ticker.Stop()
					return
				}
				stage := "准备原始 MV"
				if rs.Stage != "" {
					stage = rs.Stage
				}
				if rs.Status == "ready" {
					stage = "原始 MV 就绪"
				}
				m.stageFinalProgress(song.ID, gen, stage, rs.Progress*30/100)
			}
		}
		ticker.Stop()
		raw = m.RawState(song.ID)
	}
	if raw.Status != "ready" {
		m.failFinal(song.ID, gen, fmt.Errorf("MV 生成失败: %s", raw.Error))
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
	if !m.stageFinalProgress(song.ID, gen, "生成歌词字幕", 32) {
		return
	}
	workDir, err := os.MkdirTemp(m.tmpDir, "final-"+song.ID+"-")
	if err != nil {
		m.failFinal(song.ID, gen, err)
		return
	}
	defer os.RemoveAll(workDir)
	// 歌词烧录在 MV 片段上（片头由 concat 拼在前面），所以时间轴只有 track.OffsetMs，不加片头时长。
	ass := buildASS(track, 0, raw.DurMs, m.cfg.Width, m.cfg.Height, m.cfg.AssFont)
	if err := os.WriteFile(filepath.Join(workDir, "lyrics.ass"), []byte(ass), 0o644); err != nil {
		m.failFinal(song.ID, gen, err)
		return
	}
	if !m.stageFinalProgress(song.ID, gen, "合成歌词与画面", 35) {
		return
	}
	compPath := filepath.Join(workDir, "comp_mv.mp4")
	if err := m.composeMV(raw, workDir, compPath, func(p int) {
		m.stageFinalProgress(song.ID, gen, "合成歌词与画面", 35+p*43/100)
	}); err != nil {
		m.failFinal(song.ID, gen, err)
		return
	}
	if !m.stageFinalProgress(song.ID, gen, "生成片头片尾", 80) {
		return
	}
	introPath := filepath.Join(workDir, "intro.mp4")
	outroPath := filepath.Join(workDir, "outro.mp4")
	if err := genIntroOutroCard(m.cfg, m.qrPath, workDir, introPath, m.cfg.IntroMs, "当前播放", song.Title, ctx.List); err != nil {
		m.failFinal(song.ID, gen, err)
		return
	}
	if !m.stageFinalProgress(song.ID, gen, "生成片头片尾", 84) {
		return
	}
	nextTitle := ctx.Next
	if nextTitle == "" {
		nextTitle = "无下一首"
	}
	if err := genIntroOutroCard(m.cfg, m.qrPath, workDir, outroPath, m.cfg.OutroMs, "即将播放", nextTitle, ctx.List); err != nil {
		m.failFinal(song.ID, gen, err)
		return
	}
	if !m.stageFinalProgress(song.ID, gen, "生成片头片尾", 88) {
		return
	}
	totalDur := m.cfg.IntroMs + raw.DurMs + m.cfg.OutroMs
	if !m.stageFinalProgress(song.ID, gen, "拼接片头片尾", 90) {
		return
	}
	outTmp := filepath.Join(workDir, "final.mp4")
	if err := m.concatFinal(workDir, introPath, compPath, outroPath, outTmp, totalDur, func(p int) {
		m.stageFinalProgress(song.ID, gen, "拼接片头片尾", 90+p*9/100)
	}); err != nil {
		m.failFinal(song.ID, gen, err)
		return
	}
	dur, err := m.probeDurMs(outTmp)
	if err != nil || dur <= 0 {
		m.failFinal(song.ID, gen, fmt.Errorf("成片时长探测失败: %v", err))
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
	sidecarPath := filepath.Join(m.finalDir, song.ID+".json")
	if err := writeFileAtomic(sidecarPath, mustJSON(side)); err != nil {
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

func (m *Media) composeMV(raw RawState, workDir, outPath string, onProgress func(int)) error {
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
	filter := fmt.Sprintf(
		"[0:v]scale=%d:%d:force_original_aspect_ratio=decrease,pad=%d:%d:(ow-iw)/2:(oh-ih)/2:color=black,setsar=1,fps=%d[base];[base]ass=lyrics.ass[ly];[1:v]format=rgba,scale=%d:%d,colorchannelmixer=aa=%s[q];[ly][q]overlay=W-w-%d:%d,format=yuv420p[v]",
		m.cfg.Width, m.cfg.Height, m.cfg.Width, m.cfg.Height, m.cfg.FPS,
		qrSize, qrSize, qrOverlayAlpha, pad, pad,
	)
	args := []string{"-y", "-hide_banner", "-loglevel", "error", "-i", raw.Path, "-i", m.qrPath}
	if !hasAudio {
		args = append(args, "-f", "lavfi", "-t", durSec, "-i", "anullsrc=r=48000:cl=stereo")
	}
	args = append(args, "-filter_complex", filter, "-map", "[v]")
	if hasAudio {
		args = append(args, "-map", "0:a:0")
	} else {
		args = append(args, "-map", "2:a:0")
	}
	args = append(args,
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "24", "-pix_fmt", "yuv420p",
		"-r", strconv.Itoa(m.cfg.FPS), "-g", "60", "-keyint_min", "30", "-sc_threshold", "0",
		"-c:a", "aac", "-b:a", "128k", "-ar", "48000", "-ac", "2",
		"-t", durSec, "-movflags", "+faststart", outPath,
	)
	return runFFmpegCmdProgress(m.cfg, workDir, raw.DurMs, onProgress, args...)
}

func (m *Media) concatFinal(workDir, introPath, compPath, outroPath, outPath string, totalMs int64, onProgress func(int)) error {
	var list strings.Builder
	list.WriteString("file '" + escapeConcatPath(introPath) + "'\n")
	list.WriteString("file '" + escapeConcatPath(compPath) + "'\n")
	list.WriteString("file '" + escapeConcatPath(outroPath) + "'\n")
	if err := os.WriteFile(filepath.Join(workDir, "concat.txt"), []byte(list.String()), 0o644); err != nil {
		return err
	}
	copyArgs := []string{
		"-y", "-hide_banner", "-loglevel", "error",
		"-f", "concat", "-safe", "0", "-i", "concat.txt",
		"-c", "copy", "-movflags", "+faststart", outPath,
	}
	if err := runFFmpegCmdProgress(m.cfg, workDir, totalMs, onProgress, copyArgs...); err == nil {
		return nil
	} else {
		log.Printf("[owk] concat copy 失败，回退重编码: %v", err)
	}
	fps := strconv.Itoa(m.cfg.FPS)
	args := []string{
		"-y", "-hide_banner", "-loglevel", "error",
		"-i", introPath, "-i", compPath, "-i", outroPath,
		"-filter_complex", "[0:v][0:a][1:v][1:a][2:v][2:a]concat=n=3:v=1:a=1[v][a]",
		"-map", "[v]", "-map", "[a]",
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "24", "-pix_fmt", "yuv420p",
		"-r", fps, "-g", "60", "-keyint_min", "30", "-sc_threshold", "0",
		"-c:a", "aac", "-b:a", "128k", "-ar", "48000", "-ac", "2",
		"-movflags", "+faststart", outPath,
	}
	return runFFmpegCmdProgress(m.cfg, workDir, totalMs, onProgress, args...)
}

func (m *Media) QRPath() string { return m.qrPath }

func (m *Media) composeKey() string {
	return fmt.Sprintf("v7|%s|%d|%d|%d|%d|%d|%s|%s", m.cfg.PublicURL, m.cfg.Width, m.cfg.Height, m.cfg.FPS, m.cfg.IntroMs, m.cfg.OutroMs, m.cfg.AssFont, m.mvSrc.Name())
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
