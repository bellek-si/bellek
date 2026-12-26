package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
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

// Load reads the environment, and the key bellek login stored only when
// BELLEK_TOKEN is unset. The hooks, bellek mcp and the CLI run inside whatever
// repository Claude Code has open, so the key in its environment decides the
// workspace before any file does.
func Load() (*Config, error) {
	cfg, err := LoadWithoutKey()
	if err != nil {
		return nil, err
	}
	if cfg.Token == "" {
		stored, ok, err := credentials.Load(cfg.ServerURL)
		if err != nil {
			return nil, err
		}
		if !ok {
			// The hooks show this error to the model, so it holds no part of BELLEK_URL, which may carry a password or other text.
			return nil, errors.New("no API key for this server: run bellek login, or set BELLEK_TOKEN")
		}
		cfg.Token, cfg.TokenSource = stored.Token, TokenFromLogin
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
	if err != nil || u.Scheme != "http" || u.Hostname() == "localhost" {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return ip == nil || !ip.IsLoopback()
}
