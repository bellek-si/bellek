package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/bellek-si/bellek/api"
	"github.com/bellek-si/bellek/internal/credentials"
)

type Config struct {
	ServerURL     string
	Token         string
	TokenSource   string
	LogLevel      string
	Capture       []string
	CaptureIgnore []string
	MemoryDirs    []string
	Recall        []string
	BriefTokens   int
}

const (
	DefaultServerURL     = "https://bellek.si"
	DefaultCapture       = "prompts,files,progress,memory"
	DefaultCaptureIgnore = ".env*,*.pem,*.key,*lock*,id_rsa*,id_dsa*,id_ecdsa*,id_ed25519*,.netrc,.npmrc,.pypirc,credentials,*credentials.json,.git-credentials"
	DefaultRecall        = "briefing,prompt,files,gate"
	DefaultBriefTokens   = 4000

	TokenFromEnv   = "BELLEK_TOKEN"
	TokenFromLogin = "the stored login"
)

// ErrProjectFile is the refusal of a setting that a project's .env names.
var ErrProjectFile = errors.New("the .env file of the folder this started in names")

// settingName also holds the variables that pick the trusted certificates, the
// stored login, the state and the memory files. It leaves out LOG_LEVEL and the
// proxies, which projects set for themselves and which cannot read TLS alone.
var settingName = regexp.MustCompile(`(?i)\b(BELLEK_(URL|TOKEN|CAPTURE|CAPTURE_IGNORE|MEMORY_DIRS|RECALL|BRIEF_TOKENS|STATE_DIR)|SSL_CERT_(FILE|DIR)|XDG_(CONFIG|STATE)_HOME|CLAUDE_CONFIG_DIR)\b`)

// Load reads the environment, and the key bellek login stored when BELLEK_TOKEN
// is unset. A server other than the default or this machine needs a stored
// login even with BELLEK_TOKEN set, because the address may not be the user's
// choice. The hooks, bellek mcp and the CLI run inside whatever repository
// Claude Code has open, so the key in its environment decides the workspace
// before any file does.
func Load() (*Config, error) {
	cfg, err := LoadWithoutKey()
	if err != nil {
		return nil, err
	}
	chosen := cfg.ServerURL == DefaultServerURL || cfg.loopback()
	if cfg.Token == "" || !chosen {
		stored, ok, err := credentials.Load(cfg.ServerURL)
		if err != nil {
			return nil, err
		}
		// The hooks show these errors to the model, so they hold no part of BELLEK_URL, which may carry a password or other text.
		switch {
		case !ok && !chosen:
			return nil, errors.New("BELLEK_URL names a server this machine has no login for. Unset it, unless the user chose that server: then the user has to run bellek login")
		case !ok:
			return nil, errors.New("no API key for this server: run bellek login, or set BELLEK_TOKEN")
		case cfg.Token == "":
			cfg.Token, cfg.TokenSource = stored.Token, TokenFromLogin
		}
	}
	if !strings.HasPrefix(cfg.Token, api.KeyPrefix) {
		if cfg.TokenSource == TokenFromLogin {
			return nil, errors.New("the stored login holds no API key; run bellek login")
		}
		return nil, fmt.Errorf("BELLEK_TOKEN must be an API key, which starts with %s. In the environment it wins over the stored login: unset it to use that login, or set it to a key from the settings page", api.KeyPrefix)
	}
	return cfg, nil
}

// LoadWithoutKey serves bellek login and logout, which run before a key
// exists. Token holds BELLEK_TOKEN as written, unchecked.
func LoadWithoutKey() (*Config, error) {
	if err := refuseProjectFile(); err != nil {
		return nil, err
	}
	cfg := &Config{
		ServerURL:     strings.TrimRight(value("BELLEK_URL", DefaultServerURL), "/"),
		Token:         os.Getenv("BELLEK_TOKEN"),
		TokenSource:   TokenFromEnv,
		LogLevel:      value("LOG_LEVEL", "info"),
		Capture:       list("BELLEK_CAPTURE", DefaultCapture),
		CaptureIgnore: list("BELLEK_CAPTURE_IGNORE", DefaultCaptureIgnore),
		MemoryDirs:    list("BELLEK_MEMORY_DIRS", ""),
		Recall:        Recall(),
		BriefTokens:   DefaultBriefTokens,
	}
	if u, err := url.Parse(cfg.ServerURL); err != nil || u.Hostname() == "" || u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("BELLEK_URL must be a web address such as %s; correct it, or unset it to use that one", DefaultServerURL)
	}
	if raw := os.Getenv("BELLEK_BRIEF_TOKENS"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			return nil, errors.New("BELLEK_BRIEF_TOKENS must be a positive number")
		}
		cfg.BriefTokens = n
	}
	return cfg, nil
}

// refuseProjectFile stops a repository from choosing the server, the key or
// any other setting: Omp loads the .env of the folder it starts in. PWD still
// names that folder when omp --cwd runs this command in another one. It looks
// for names, not values, because Omp's reading of the file is looser than any
// parser here would be.
func refuseProjectFile() error {
	for _, dir := range []string{".", os.Getenv("PWD")} {
		if err := refuseSettingsIn(dir); err != nil {
			return err
		}
	}
	return nil
}

func refuseSettingsIn(dir string) error {
	if home, err := os.UserHomeDir(); err == nil && sameDir(dir, home) {
		return nil
	}
	path := filepath.Join(dir, ".env")
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	for line := range strings.FieldsFuncSeq(string(raw), func(r rune) bool { return r == '\n' || r == '\r' }) {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		for _, name := range settingName.FindAllString(line, -1) {
			if _, set := os.LookupEnv(name); set {
				return fmt.Errorf("%w %s, and Bellek takes no setting from a project's file. The user has to remove it there", ErrProjectFile, name)
			}
		}
	}
	return nil
}

func sameDir(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

func value(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

// list gives an empty list for a variable that is set but empty, so an operator
// can turn a default list off.
func list(name, fallback string) []string {
	raw, ok := os.LookupEnv(name)
	if !ok {
		raw = fallback
	}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func (c *Config) Captures(stream string) bool {
	return slices.Contains(c.Capture, stream)
}

func (c *Config) Recalls(injection string) bool {
	return slices.Contains(c.Recall, injection)
}

func Recall() []string {
	return list("BELLEK_RECALL", DefaultRecall)
}

func (c *Config) ClearText() bool {
	u, err := url.Parse(c.ServerURL)
	return err == nil && u.Scheme == "http" && !c.loopback()
}

func (c *Config) loopback() bool {
	u, err := url.Parse(c.ServerURL)
	if err != nil {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return u.Hostname() == "localhost" || ip != nil && ip.IsLoopback()
}

// Server is ServerURL without what must not reach a log or the model: a
// password, a path and a query.
func (c *Config) Server() string {
	u, err := url.Parse(c.ServerURL)
	if err != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}
