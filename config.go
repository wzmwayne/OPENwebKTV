package main

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

type Config struct {
	Addr         string
	PublicURL    string
	DataDir      string
	FFmpeg       string
	FFprobe      string
	FontFile     string
	AssFont      string
	Width        int
	Height       int
	FPS          int
	IntroMs      int64
	VideoEncoder string
	MVSource     string
	LyricSource  string
	SearchSource string
}

func LoadConfig() Config {
	addr := envOr("OWK_ADDR", ":6780")
	dataDir := envOr("OWK_DATA", "data")
	mvSource := envOr("OWK_MV_SOURCE", "bilibili")
	searchSource := envOr("OWK_SEARCH_SOURCE", "bilibili")
	public := strings.TrimRight(os.Getenv("OWK_PUBLIC_URL"), "/")
	if public == "" {
		public = defaultPublicURL(addr)
	}
	cfg := Config{
		Addr:         addr,
		PublicURL:    public,
		DataDir:      dataDir,
		FFmpeg:       resolveToolPath("OWK_FFMPEG", "ffmpeg"),
		FFprobe:      resolveToolPath("OWK_FFPROBE", "ffprobe"),
		FontFile:     os.Getenv("OWK_FONT_FILE"),
		AssFont:      envOr("OWK_ASS_FONT", "Noto Sans CJK SC"),
		Width:        envInt("OWK_WIDTH", 1280),
		Height:       envInt("OWK_HEIGHT", 720),
		FPS:          envInt("OWK_FPS", 30),
		IntroMs:      int64(envFloat("OWK_INTRO_SEC", 10.0) * 1000),
		VideoEncoder: envOr("OWK_VIDEO_ENCODER", "auto"),
		MVSource:     mvSource,
		LyricSource:  envOr("OWK_LYRIC_SOURCE", "netease"),
		SearchSource: searchSource,
	}
	if cfg.FontFile == "" {
		cfg.FontFile = detectFontFile()
	}
	return cfg
}

// resolveToolPath 优先使用环境变量；未显式指定时依次查找 ./bin 与可执行文件旁的 bin 目录，
// 找到可执行文件就使用，否则回退到 PATH 中的同名命令。
func resolveToolPath(envKey, name string) string {
	cwd, _ := os.Getwd()
	exeDir := ""
	if exe, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(exe)
	}
	return resolveToolPathFrom(envKey, name, cwd, exeDir)
}

// resolveToolPathFrom 可在测试中注入 cwd/exeDir；显式环境变量优先。
func resolveToolPathFrom(envKey, name, cwd, exeDir string) string {
	if v := strings.TrimSpace(os.Getenv(envKey)); v != "" {
		return v
	}
	var dirs []string
	if cwd != "" {
		dirs = append(dirs, filepath.Join(cwd, "bin"))
	}
	if exeDir != "" {
		dirs = append(dirs, filepath.Join(exeDir, "bin"))
	}
	names := []string{name}
	if runtime.GOOS == "windows" {
		names = append([]string{name + ".exe"}, names...)
	}
	for _, dir := range dirs {
		for _, n := range names {
			p := filepath.Join(dir, n)
			st, err := os.Stat(p)
			if err != nil || st.IsDir() {
				continue
			}
			if runtime.GOOS == "windows" || st.Mode()&0o111 != 0 {
				return p
			}
		}
	}
	return name
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return def
}

func envFloat(key string, def float64) float64 {
	if v := os.Getenv(key); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f >= 0 {
			return f
		}
	}
	return def
}

func detectFontFile() string {
	candidates := []string{
		"/usr/share/fonts/opentype/noto/NotoSansCJK-Bold.ttc",
		"/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc",
		"/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc",
		"/usr/share/fonts/truetype/wqy/wqy-microhei.ttc",
		"/usr/share/fonts/truetype/droid/DroidSansFallbackFull.ttf",
		"/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf",
	}
	for _, p := range candidates {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

func defaultPublicURL(addr string) string {
	port := "6780"
	if _, p, err := net.SplitHostPort(addr); err == nil && p != "" {
		port = p
	} else if i := strings.LastIndex(addr, ":"); i >= 0 && i+1 < len(addr) {
		port = addr[i+1:]
	}
	ip := lanIP()
	if ip == "" {
		ip = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(ip, port)
}

func lanIP() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	var fallback string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		name := strings.ToLower(iface.Name)
		if strings.HasPrefix(name, "docker") || strings.HasPrefix(name, "br-") || strings.HasPrefix(name, "veth") || strings.HasPrefix(name, "virbr") || strings.HasPrefix(name, "podman") || strings.HasPrefix(name, "tun") || strings.HasPrefix(name, "zt") {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipNet.IP
			if ip == nil || ip.IsLoopback() || ip.To4() == nil {
				continue
			}
			v4 := ip.To4()
			if v4.IsPrivate() {
				return v4.String()
			}
			if fallback == "" && !ip.IsLinkLocalUnicast() {
				fallback = v4.String()
			}
		}
	}
	return fallback
}

func (c Config) Dirs() (mvDir, finalDir, assetsDir, tmpDir string) {
	base := c.DataDir + "/media"
	return base + "/mv", base + "/final", base + "/assets", base + "/tmp"
}

func (c Config) String() string {
	return fmt.Sprintf("addr=%s public=%s data=%s media=%dx%d@%d intro=%dms mvSource=%s lyricSource=%s searchSource=%s",
		c.Addr, c.PublicURL, c.DataDir, c.Width, c.Height, c.FPS, c.IntroMs, c.MVSource, c.LyricSource, c.SearchSource)
}
