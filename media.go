package main

import (
	"bytes"
	_ "embed"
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

//go:embed assets/intro.mp4
var introAsset []byte

//go:embed assets/outro.mp4
var outroAsset []byte

type RawState struct {
	SongID string
	Status string // processing | ready | failed
	Stage  string
	Path   string
	URL    string
	DurMs  int64
	Error  string
	Rev    string
}

type FinalState struct {
	SongID     string
	TrackID    string
	ComposeKey string
	Gen        int
	Status     string // pending | processing | ready | failed
	Stage      string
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
	DurMs      int64  `json:"durMs"`
	MVMs       int64  `json:"mvMs"`
}

type Media struct {
	cfg    Config
	cat    *Catalog
	notify func(string)

	mu          sync.Mutex
	raw         map[string]*RawState
	rawBuilding map[string]chan struct{}
	final       map[string]*FinalState
	gen         map[string]int
	sem         chan struct{}

	mvDir     string
	finalDir  string
	assetsDir string
	tmpDir    string
	qrPath    string
	introPath string
	outroPath string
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
		cfg:         cfg,
		cat:         cat,
		notify:      notify,
		raw:         make(map[string]*RawState),
		rawBuilding: make(map[string]chan struct{}),
		final:       make(map[string]*FinalState),
		gen:         make(map[string]int),
		sem:         make(chan struct{}, 2),
		mvDir:       mvDir,
		finalDir:    finalDir,
		assetsDir:   assetsDir,
		tmpDir:      tmpDir,
		qrPath:      filepath.Join(assetsDir, "qr.png"),
		introPath:   filepath.Join(assetsDir, "intro.mp4"),
		outroPath:   filepath.Join(assetsDir, "outro.mp4"),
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
	if len(introAsset) == 0 || len(outroAsset) == 0 {
		return errors.New("内置片头片尾资源缺失，请运行 go run . -regen-assets 后重新构建")
	}
	if err := os.WriteFile(m.introPath, introAsset, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(m.outroPath, outroAsset, 0o644); err != nil {
		return err
	}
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
		rawPath := filepath.Join(m.mvDir, song.ID+".mp4")
		if st, err := os.Stat(rawPath); err == nil && st.Mode().IsRegular() {
			dur, err := m.probeDurMs(rawPath)
			if err != nil || dur <= 0 {
				dur = song.DurationMs
			}
			rev := revOf(rawPath)
			m.raw[song.ID] = &RawState{SongID: song.ID, Status: "ready", Stage: "完成", Path: rawPath, URL: "/media/mv/" + song.ID + ".mp4?v=" + rev, DurMs: dur, Rev: rev}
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
			Status:     "ready",
			Stage:      "完成",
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

func (m *Media) runFFmpeg(dir string, args ...string) error {
	cmd := exec.Command(m.cfg.FFmpeg, args...)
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

// EnsureRaw 异步生成/缓存演示 MV（原始 MV，不含歌词/二维码/片头片尾）。
func (m *Media) EnsureRaw(song *Song) {
	if song == nil {
		return
	}
	m.mu.Lock()
	_, _ = m.ensureRawLocked(song)
	m.mu.Unlock()
}

func (m *Media) ensureRawLocked(song *Song) (<-chan struct{}, bool) {
	if st := m.raw[song.ID]; st != nil && st.Status == "ready" && fileExists(st.Path) {
		ch := make(chan struct{})
		close(ch)
		return ch, false
	}
	if ch, ok := m.rawBuilding[song.ID]; ok {
		return ch, false
	}
	ch := make(chan struct{})
	m.rawBuilding[song.ID] = ch
	m.raw[song.ID] = &RawState{SongID: song.ID, Status: "processing", Stage: "生成占位 MV"}
	go func() {
		err := m.buildRawMV(song)
		m.mu.Lock()
		delete(m.rawBuilding, song.ID)
		if err != nil {
			log.Printf("[owk] 生成 MV 失败 %s: %v", song.ID, err)
			m.raw[song.ID] = &RawState{SongID: song.ID, Status: "failed", Error: err.Error()}
		} else {
			p := filepath.Join(m.mvDir, song.ID+".mp4")
			dur, derr := m.probeDurMs(p)
			if derr != nil || dur <= 0 {
				dur = song.DurationMs
			}
			rev := revOf(p)
			m.raw[song.ID] = &RawState{SongID: song.ID, Status: "ready", Stage: "完成", Path: p, URL: "/media/mv/" + song.ID + ".mp4?v=" + rev, DurMs: dur, Rev: rev}
		}
		m.mu.Unlock()
		close(ch)
		m.fire(song.ID)
	}()
	return ch, true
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

// EnsureFinal 确保最终成片（片头 + MV+歌词+二维码 + 片尾）按 trackID 生成。
func (m *Media) EnsureFinal(song *Song, trackID string) {
	if song == nil || trackID == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if st := m.final[song.ID]; st != nil {
		if st.TrackID == trackID {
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
	m.final[song.ID] = &FinalState{SongID: song.ID, TrackID: trackID, Gen: gen, Status: "pending", Stage: "排队中"}
	go m.runFinal(song, trackID, gen)
}

func (m *Media) stageFinal(songID string, gen int, stage string) bool {
	m.mu.Lock()
	st := m.final[songID]
	if st == nil || st.Gen != gen {
		m.mu.Unlock()
		return false
	}
	st.Status = "processing"
	st.Stage = stage
	st.Error = ""
	m.mu.Unlock()
	m.fire(songID)
	return true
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

func (m *Media) runFinal(song *Song, trackID string, gen int) {
	m.sem <- struct{}{}
	defer func() { <-m.sem }()

	if !m.stageFinal(song.ID, gen, "准备素材") {
		return
	}
	ch := m.rawReady(song)
	<-ch
	raw := m.RawState(song.ID)
	if raw.Status != "ready" {
		m.failFinal(song.ID, gen, fmt.Errorf("MV 生成失败: %s", raw.Error))
		return
	}
	track := song.Track(trackID)
	if track == nil {
		m.failFinal(song.ID, gen, fmt.Errorf("歌词来源不存在: %s", trackID))
		return
	}
	if !m.stageFinal(song.ID, gen, "生成歌词字幕") {
		return
	}
	workDir, err := os.MkdirTemp(m.tmpDir, "final-"+song.ID+"-")
	if err != nil {
		m.failFinal(song.ID, gen, err)
		return
	}
	defer os.RemoveAll(workDir)
	// 歌词烧录在 MV 片段上（片头由 concat 拼在前面），所以时间轴只有 track.OffsetMs，不加片头时长。
	ass := buildASS(track, 0, raw.DurMs, m.cfg.Width, m.cfg.Height, m.cfg.AssFont, m.cfg.LeadInMs)
	if err := os.WriteFile(filepath.Join(workDir, "lyrics.ass"), []byte(ass), 0o644); err != nil {
		m.failFinal(song.ID, gen, err)
		return
	}
	if !m.stageFinal(song.ID, gen, "合成歌词与画面") {
		return
	}
	compPath := filepath.Join(workDir, "comp_mv.mp4")
	if err := m.composeMV(raw, workDir, compPath); err != nil {
		m.failFinal(song.ID, gen, err)
		return
	}
	if !m.stageFinal(song.ID, gen, "拼接片头片尾") {
		return
	}
	outTmp := filepath.Join(workDir, "final.mp4")
	if err := m.concatFinal(workDir, compPath, outTmp); err != nil {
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
	side := finalSidecar{SongID: song.ID, TrackID: trackID, ComposeKey: m.composeKey(), DurMs: dur, MVMs: raw.DurMs}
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
		Gen:        gen,
		Status:     "ready",
		Stage:      "完成",
		Path:       finalPath,
		DurMs:      dur,
		MVMs:       raw.DurMs,
		Rev:        rev,
	}
	m.mu.Unlock()
	m.fire(song.ID)
}

func (m *Media) buildRawMV(song *Song) error {
	workDir, err := os.MkdirTemp(m.tmpDir, "raw-"+song.ID+"-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(workDir)
	if err := os.WriteFile(filepath.Join(workDir, "title.txt"), []byte(song.Title), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(workDir, "artist.txt"), []byte(song.Artist+" · DEMO MV"), 0o644); err != nil {
		return err
	}
	durSec := fmt.Sprintf("%.3f", float64(song.DurationMs)/1000)
	color := song.Color
	if color == "" {
		color = "0x1b2440"
	}
	freq := song.Freq
	if freq <= 0 {
		freq = 440
	}
	font := "font='Noto Sans CJK SC'"
	if m.cfg.FontFile != "" {
		font = "fontfile='" + m.cfg.FontFile + "'"
	}
	titleSize := m.cfg.Height / 10
	artistSize := m.cfg.Height / 19
	timeSize := m.cfg.Height / 21
	filter := fmt.Sprintf(
		"[0:v]drawtext=%s:textfile=title.txt:fontcolor=0xE6E6E6:fontsize=%d:x=(w-text_w)/2:y=(h-text_h)/2-%d,drawtext=%s:textfile=artist.txt:fontcolor=0x8C8C8C:fontsize=%d:x=(w-text_w)/2:y=h/2+%d,drawtext=%s:text='%%{pts\\:hms}':fontcolor=0x8C8C8C:fontsize=%d:x=%d:y=h-%d[v];[1:a]volume=0.12[a]",
		font, titleSize, m.cfg.Height/12,
		font, artistSize, m.cfg.Height/24,
		font, timeSize, m.cfg.Width/26, m.cfg.Height/9,
	)
	outTmp := filepath.Join(workDir, "mv.mp4")
	args := []string{
		"-y", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", fmt.Sprintf("color=c=%s:s=%dx%d:r=%d:d=%s", color, m.cfg.Width, m.cfg.Height, m.cfg.FPS, durSec),
		"-f", "lavfi", "-i", fmt.Sprintf("sine=frequency=%d:sample_rate=48000:duration=%s", freq, durSec),
		"-filter_complex", filter,
		"-map", "[v]", "-map", "[a]",
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "28", "-pix_fmt", "yuv420p",
		"-r", strconv.Itoa(m.cfg.FPS), "-g", "60", "-keyint_min", "30", "-sc_threshold", "0",
		"-c:a", "aac", "-b:a", "128k", "-ar", "48000", "-ac", "2",
		"-t", durSec, "-movflags", "+faststart", outTmp,
	}
	if err := m.runFFmpeg(workDir, args...); err != nil {
		return err
	}
	finalPath := filepath.Join(m.mvDir, song.ID+".mp4")
	return os.Rename(outTmp, finalPath)
}

func (m *Media) composeMV(raw RawState, workDir, outPath string) error {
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
		"[0:v]scale=%d:%d:force_original_aspect_ratio=decrease,pad=%d:%d:(ow-iw)/2:(oh-ih)/2:color=black,setsar=1,fps=%d[base];[base]ass=lyrics.ass[ly];[1:v]format=rgba,scale=%d:%d[q];[ly][q]overlay=W-w-%d:%d,format=yuv420p[v]",
		m.cfg.Width, m.cfg.Height, m.cfg.Width, m.cfg.Height, m.cfg.FPS,
		qrSize, qrSize, pad, pad,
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
	return m.runFFmpeg(workDir, args...)
}

func (m *Media) concatFinal(workDir, compPath, outPath string) error {
	var list strings.Builder
	list.WriteString("file '" + escapeConcatPath(m.introPath) + "'\n")
	list.WriteString("file '" + escapeConcatPath(compPath) + "'\n")
	list.WriteString("file '" + escapeConcatPath(m.outroPath) + "'\n")
	if err := os.WriteFile(filepath.Join(workDir, "concat.txt"), []byte(list.String()), 0o644); err != nil {
		return err
	}
	copyArgs := []string{
		"-y", "-hide_banner", "-loglevel", "error",
		"-f", "concat", "-safe", "0", "-i", "concat.txt",
		"-c", "copy", "-movflags", "+faststart", outPath,
	}
	if err := m.runFFmpeg(workDir, copyArgs...); err == nil {
		return nil
	} else {
		log.Printf("[owk] concat copy 失败，回退重编码: %v", err)
	}
	fps := strconv.Itoa(m.cfg.FPS)
	args := []string{
		"-y", "-hide_banner", "-loglevel", "error",
		"-i", m.introPath, "-i", compPath, "-i", m.outroPath,
		"-filter_complex", "[0:v][0:a][1:v][1:a][2:v][2:a]concat=n=3:v=1:a=1[v][a]",
		"-map", "[v]", "-map", "[a]",
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "24", "-pix_fmt", "yuv420p",
		"-r", fps, "-g", "60", "-keyint_min", "30", "-sc_threshold", "0",
		"-c:a", "aac", "-b:a", "128k", "-ar", "48000", "-ac", "2",
		"-movflags", "+faststart", outPath,
	}
	return m.runFFmpeg(workDir, args...)
}

func (m *Media) composeKey() string {
	return fmt.Sprintf("v2|%s|%d|%d|%d|%d|%d|%d|%s", m.cfg.PublicURL, m.cfg.Width, m.cfg.Height, m.cfg.FPS, m.cfg.IntroMs, m.cfg.OutroMs, m.cfg.LeadInMs, m.cfg.AssFont)
}

func (m *Media) ComposedURL(songID, rev string) string {
	return "/media/final/" + songID + ".mp4?v=" + rev
}

// GenerateIntroOutroAssets 用 ffmpeg 重新生成内置片头片尾（go run . -regen-assets）。
func GenerateIntroOutroAssets(cfg Config, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := genCard(cfg, filepath.Join(dir, "intro.mp4"), cfg.IntroMs, "OPENwebKTV", "OwK · 家庭 K 歌系统"); err != nil {
		return err
	}
	if err := genCard(cfg, filepath.Join(dir, "outro.mp4"), cfg.OutroMs, "谢谢观看", "OwK · OPENwebKTV"); err != nil {
		return err
	}
	return nil
}

func genCard(cfg Config, outPath string, durMs int64, title, subtitle string) error {
	if abs, err := filepath.Abs(outPath); err == nil {
		outPath = abs
	}
	if durMs <= 0 {
		durMs = 2000
	}
	workDir, err := os.MkdirTemp("", "owk-card-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(workDir)
	if err := os.WriteFile(filepath.Join(workDir, "title.txt"), []byte(title), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(workDir, "sub.txt"), []byte(subtitle), 0o644); err != nil {
		return err
	}
	font := "font='Noto Sans CJK SC'"
	if cfg.FontFile != "" {
		font = "fontfile='" + cfg.FontFile + "'"
	}
	durSec := fmt.Sprintf("%.3f", float64(durMs)/1000)
	fadeOutStart := float64(durMs)/1000 - 0.4
	if fadeOutStart < 0 {
		fadeOutStart = 0
	}
	filter := fmt.Sprintf(
		"[0:v]drawtext=%s:textfile=title.txt:fontcolor=0xE6E6E6:fontsize=%d:x=(w-text_w)/2:y=(h-text_h)/2-%d,drawtext=%s:textfile=sub.txt:fontcolor=0x8C8C8C:fontsize=%d:x=(w-text_w)/2:y=h/2+%d,fade=t=in:st=0:d=0.3,fade=t=out:st=%.3f:d=0.4[v]",
		font, cfg.Height/7, cfg.Height/13,
		font, cfg.Height/20, cfg.Height/20,
		fadeOutStart,
	)
	args := []string{
		"-y", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", fmt.Sprintf("color=c=0x0e0e0e:s=%dx%d:r=%d:d=%s", cfg.Width, cfg.Height, cfg.FPS, durSec),
		"-f", "lavfi", "-i", fmt.Sprintf("anullsrc=r=48000:cl=stereo:d=%s", durSec),
		"-filter_complex", filter,
		"-map", "[v]", "-map", "1:a",
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "24", "-pix_fmt", "yuv420p",
		"-r", strconv.Itoa(cfg.FPS), "-g", "60", "-keyint_min", "30", "-sc_threshold", "0",
		"-c:a", "aac", "-b:a", "128k", "-ar", "48000", "-ac", "2",
		"-t", durSec, "-movflags", "+faststart", outPath,
	}
	cmd := exec.Command(cfg.FFmpeg, args...)
	cmd.Dir = workDir
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("ffmpeg 生成片头片尾失败: %w: %s", err, strings.TrimSpace(buf.String()))
	}
	return nil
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
