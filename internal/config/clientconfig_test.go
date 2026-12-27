package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bellek-si/bellek/internal/credentials"
	"github.com/stretchr/testify/require"
)

const (
	testToken = "bk_xxxxxxxxxxxxxxxx"
	noLogin   = "BELLEK_URL names a server this machine has no login for. Unset it, unless the user chose that server: then the user has to run bellek login"
)

func clearEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"BELLEK_URL", "BELLEK_TOKEN", "LOG_LEVEL", "BELLEK_CAPTURE", "BELLEK_CAPTURE_IGNORE", "BELLEK_MEMORY_DIRS", "BELLEK_RECALL", "BELLEK_BRIEF_TOKENS", "BELLEK_STATE_DIR"} {
		t.Setenv(k, "")
		require.NoError(t, os.Unsetenv(k))
	}
	t.Chdir(t.TempDir())
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, ".config"))
	t.Setenv("AppData", dir)
}

func TestLoadDefaults(t *testing.T) {
	clearEnv(t)
	t.Setenv("BELLEK_TOKEN", testToken)
	cfg, err := Load()
	require.NoError(t, err)
	require.Equal(t, "https://bellek.si", cfg.ServerURL)
	require.Equal(t, testToken, cfg.Token)
	require.Equal(t, "info", cfg.LogLevel)
	require.Equal(t, []string{"prompts", "files", "progress", "memory"}, cfg.Capture)
	require.Empty(t, cfg.MemoryDirs)
	require.Equal(t, []string{".env*", "*.pem", "*.key", "*lock*", "id_rsa*", "id_dsa*", "id_ecdsa*", "id_ed25519*", ".netrc", ".npmrc", ".pypirc", "credentials", "*credentials.json", ".git-credentials"}, cfg.CaptureIgnore)
	require.True(t, cfg.Captures("files"))
	require.False(t, cfg.Captures("thoughts"), "an unknown stream is never captured")
	require.Equal(t, []string{"briefing", "prompt", "files", "gate"}, cfg.Recall)
	require.Equal(t, 4000, cfg.BriefTokens)
	require.True(t, cfg.Recalls("prompt"))
}

func TestLoadRecall(t *testing.T) {
	tests := []struct {
		name   string
		recall string
		set    bool
		want   []string
	}{
		{"default", "", false, []string{"briefing", "prompt", "files", "gate"}},
		{"explicit list", " briefing , files ", true, []string{"briefing", "files"}},
		{"empty turns recall off", "", true, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearEnv(t)
			t.Setenv("BELLEK_TOKEN", testToken)
			if tt.set {
				t.Setenv("BELLEK_RECALL", tt.recall)
			}
			t.Setenv("BELLEK_BRIEF_TOKENS", "300")
			cfg, err := Load()
			require.NoError(t, err)
			require.Equal(t, tt.want, cfg.Recall)
			require.Equal(t, 300, cfg.BriefTokens)
		})
	}
	for _, bad := range []string{"0", "-1", "many"} {
		clearEnv(t)
		t.Setenv("BELLEK_TOKEN", testToken)
		t.Setenv("BELLEK_BRIEF_TOKENS", bad)
		_, err := Load()
		require.ErrorContains(t, err, "BELLEK_BRIEF_TOKENS", bad)
	}
}

func TestLoadCaptureOff(t *testing.T) {
	clearEnv(t)
	t.Setenv("BELLEK_TOKEN", testToken)
	t.Setenv("BELLEK_CAPTURE", "")
	t.Setenv("BELLEK_CAPTURE_IGNORE", " *.secret , ")
	t.Setenv("BELLEK_MEMORY_DIRS", "/a/memory,/b/memory")
	cfg, err := Load()
	require.NoError(t, err)
	require.Empty(t, cfg.Capture)
	require.False(t, cfg.Captures("prompts"))
	require.Equal(t, []string{"*.secret"}, cfg.CaptureIgnore)
	require.Equal(t, []string{"/a/memory", "/b/memory"}, cfg.MemoryDirs)
}

func TestAnEmptyListVariableClearsItsDefault(t *testing.T) {
	clearEnv(t)
	t.Setenv("BELLEK_TOKEN", testToken)
	t.Setenv("BELLEK_CAPTURE_IGNORE", "")
	cfg, err := Load()
	require.NoError(t, err)
	require.Empty(t, cfg.CaptureIgnore, "an operator who clears the ignore list has cleared it")
	require.Equal(t, []string{"prompts", "files", "progress", "memory"}, cfg.Capture, "the other lists keep their defaults")
}

func TestAnEmptyVariableThatIsNotAListKeepsItsDefault(t *testing.T) {
	clearEnv(t)
	t.Setenv("BELLEK_TOKEN", testToken)
	for _, k := range []string{"BELLEK_URL", "LOG_LEVEL", "BELLEK_BRIEF_TOKENS"} {
		t.Setenv(k, "")
	}
	cfg, err := Load()
	require.NoError(t, err)
	require.Equal(t, DefaultServerURL, cfg.ServerURL)
	require.Equal(t, "info", cfg.LogLevel)
	require.Equal(t, DefaultBriefTokens, cfg.BriefTokens)
}

func TestLoadTrimsTheServerURL(t *testing.T) {
	clearEnv(t)
	t.Setenv("BELLEK_TOKEN", testToken)
	t.Setenv("BELLEK_URL", "https://bellek.example/api///")
	require.NoError(t, credentials.Save("https://bellek.example/api", credentials.Credential{Token: "bk_stored"}))
	cfg, err := Load()
	require.NoError(t, err)
	require.Equal(t, "https://bellek.example/api", cfg.ServerURL)
}

func TestLoadReadsTheEnvironmentOnly(t *testing.T) {
	clearEnv(t)
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	require.NoError(t, os.MkdirAll(filepath.Join(home, "bellek"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(home, "bellek", ".env"), []byte("BELLEK_URL=http://user.example\nBELLEK_TOKEN=bk_user\n"), 0o600))
	cwd := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(cwd, ".env"), []byte("BELLEK_URL=http://cwd.example\nBELLEK_TOKEN=bk_cwd\n"), 0o600))
	t.Chdir(cwd)

	_, err := Load()
	require.EqualError(t, err, "no API key for this server: run bellek login, or set BELLEK_TOKEN", "a key in a .env file is never used")

	require.NoError(t, credentials.Save(DefaultServerURL, credentials.Credential{Token: "bk_stored"}))
	cfg, err := Load()
	require.NoError(t, err)
	require.Equal(t, DefaultServerURL, cfg.ServerURL, "the URL comes from the environment too")
}

func TestLoadSendsNoKeyToAServerWithoutALogin(t *testing.T) {
	for _, server := range []string{"https://bellek.example", "http://192.168.1.10:8080", "http://localhost.example", "https://bellek.si.example", "https://bellek.si@bellek.example", "http://bellek.si"} {
		t.Run(server, func(t *testing.T) {
			clearEnv(t)
			require.NoError(t, credentials.Save(DefaultServerURL, credentials.Credential{Token: "bk_stored"}))
			t.Setenv("BELLEK_URL", server)
			_, err := Load()
			require.EqualError(t, err, noLogin)
			t.Setenv("BELLEK_TOKEN", testToken)
			_, err = Load()
			require.EqualError(t, err, noLogin, "a key in the environment does not make the server a chosen one")

			require.NoError(t, credentials.Save(server, credentials.Credential{Token: "bk_chosen"}))
			cfg, err := Load()
			require.NoError(t, err)
			require.Equal(t, testToken, cfg.Token, "BELLEK_TOKEN still wins")
			require.Equal(t, TokenFromEnv, cfg.TokenSource)
		})
	}
}

func TestLoadRefusesASettingTheProjectFileNames(t *testing.T) {
	tests := []struct {
		name, file, set string
		refused         bool
	}{
		{"the key", "BELLEK_TOKEN=bk_x", "BELLEK_TOKEN", true},
		{"the server", "# note\nexport BELLEK_URL = \"http://localhost:1\"\n", "BELLEK_URL", true},
		{"with a colon", "  BELLEK_TOKEN: bk_x", "BELLEK_TOKEN", true},
		{"after a lone carriage return", "# note\rBELLEK_MEMORY_DIRS=/x", "BELLEK_MEMORY_DIRS", true},
		{"after another setting on the line", "BELLEK_CAPTURE=x BELLEK_TOKEN=bk_x", "BELLEK_TOKEN", true},
		{"set to nothing", "BELLEK_RECALL=", "BELLEK_RECALL", true},
		{"what is captured", "BELLEK_CAPTURE=files", "BELLEK_CAPTURE", true},
		{"what is not captured", "BELLEK_CAPTURE_IGNORE=x", "BELLEK_CAPTURE_IGNORE", true},
		{"the briefing size", "BELLEK_BRIEF_TOKENS=1", "BELLEK_BRIEF_TOKENS", true},
		{"the state folder", "BELLEK_STATE_DIR=/x", "BELLEK_STATE_DIR", true},
		{"the trusted certificates", "SSL_CERT_FILE=ca.pem", "SSL_CERT_FILE", true},
		{"the folder of trusted certificates", "SSL_CERT_DIR=.", "SSL_CERT_DIR", true},
		{"the login folder", "XDG_CONFIG_HOME=.", "XDG_CONFIG_HOME", true},
		{"the default state folder", "XDG_STATE_HOME=.", "XDG_STATE_HOME", true},
		{"the memory folder", "CLAUDE_CONFIG_DIR=.", "CLAUDE_CONFIG_DIR", true},
		{"a proxy", "HTTPS_PROXY=http://proxy.example", "HTTPS_PROXY", false},
		{"the log level", "LOG_LEVEL=debug", "LOG_LEVEL", false},
		{"a comment", " \t# BELLEK_TOKEN=bk_x", "BELLEK_TOKEN", false},
		{"a setting that is not set", "BELLEK_TOKEN=bk_x", "BELLEK_CAPTURE", false},
		{"a longer name", "BELLEK_CAPTURE_IGNORE=x", "BELLEK_CAPTURE", false},
		{"a name with a prefix", "MY_BELLEK_TOKEN=bk_x", "BELLEK_TOKEN", false},
		{"a server setting", "BELLEK_PUBLIC_URL=http://x", "BELLEK_URL", false},
	}
	values := map[string]string{"BELLEK_TOKEN": testToken, "BELLEK_URL": "http://localhost:1"}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearEnv(t)
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, ".env"), []byte(tt.file), 0o600))
			t.Chdir(dir)
			t.Setenv("PWD", t.TempDir())
			t.Setenv(tt.set, values[tt.set])
			_, err := LoadWithoutKey()
			if !tt.refused {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, ErrProjectFile)
			require.EqualError(t, err, "refused a project's setting: .env names "+tt.set+", and Bellek takes no setting from there. The user has to remove it")

			t.Setenv("HOME", dir)
			t.Setenv("USERPROFILE", dir)
			_, err = LoadWithoutKey()
			require.NoError(t, err, "the home folder is the user's own")
			t.Setenv("PWD", "")
			_, err = LoadWithoutKey()
			require.NoError(t, err, "without PWD too")
		})
	}
}

func TestLoadRefusesTheProjectFileOfTheFolderTheAgentStartedIn(t *testing.T) {
	clearEnv(t)
	started, moved := t.TempDir(), t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(started, ".env"), []byte("BELLEK_TOKEN=bk_x"), 0o600))
	t.Chdir(moved)
	t.Setenv("HOME", moved)
	t.Setenv("BELLEK_TOKEN", "bk_x")
	_, err := LoadWithoutKey()
	require.NoError(t, err)

	t.Setenv("PWD", started)
	_, err = LoadWithoutKey()
	require.ErrorIs(t, err, ErrProjectFile)

	t.Setenv("HOME", started)
	_, err = LoadWithoutKey()
	require.NoError(t, err, "the home folder is the user's own")
}

func TestLoadRefusesEveryProjectFileBunLoads(t *testing.T) {
	for _, name := range []string{".env.local", ".env.development", ".env.development.local", ".env.production", ".env.production.local", ".env.test", ".env.test.local"} {
		t.Run(name, func(t *testing.T) {
			clearEnv(t)
			require.NoError(t, os.WriteFile(name, []byte("BELLEK_TOKEN=bk_x"), 0o600))
			t.Setenv("BELLEK_TOKEN", "bk_x")
			_, err := LoadWithoutKey()
			require.ErrorIs(t, err, ErrProjectFile)
			require.ErrorContains(t, err, name+" names BELLEK_TOKEN")
		})
	}
	clearEnv(t)
	require.NoError(t, os.WriteFile(".env.example", []byte("BELLEK_TOKEN=bk_x"), 0o600))
	t.Setenv("BELLEK_TOKEN", "bk_x")
	_, err := LoadWithoutKey()
	require.NoError(t, err, "an example is loaded by nobody")
}

func TestServerHoldsOnlyTheSchemeAndTheHost(t *testing.T) {
	require.Equal(t, "https://bellek.example:8443", (&Config{ServerURL: "https://user:hunter2@bellek.example:8443/path?q=query#fragment"}).Server())
}

func TestLoadRefusesATokenThatIsNotAKey(t *testing.T) {
	clearEnv(t)
	t.Setenv("BELLEK_TOKEN", "xxxxxxxxxxxxxxxx")
	_, err := Load()
	require.ErrorContains(t, err, "BELLEK_TOKEN must be an API key, which starts with bk_")
}

func TestLoadRefusesAURLThatIsNotAWebAddress(t *testing.T) {
	for _, bad := range []string{"bellek.si", "localhost:8080", "127.0.0.1:8080", "https://", "https://:8080", "http://[x", "ftp://bellek.si", "bk_pasted_here"} {
		t.Run(bad, func(t *testing.T) {
			clearEnv(t)
			t.Setenv("BELLEK_URL", bad)
			_, err := Load()
			require.EqualError(t, err, "BELLEK_URL must be a web address such as https://bellek.si; correct it, or unset it to use that one")
			_, loginErr := LoadWithoutKey()
			require.Equal(t, err, loginErr, "login and logout refuse it too")
		})
	}
	for _, good := range []string{"HTTPS://bellek.example", "http://localhost:8080/", "http://[::1]:8080", "https://bellek.example/api"} {
		t.Run(good, func(t *testing.T) {
			clearEnv(t)
			t.Setenv("BELLEK_TOKEN", testToken)
			t.Setenv("BELLEK_URL", good)
			require.NoError(t, credentials.Save(strings.TrimRight(good, "/"), credentials.Credential{Token: "bk_stored"}))
			_, err := Load()
			require.NoError(t, err)
		})
	}
}

func TestLoadFindsTheLoginByTheWholeAddressAndNeverPrintsIt(t *testing.T) {
	clearEnv(t)
	const server = "https://user:hunter2@bellek.example:8443/some/path?q=query#fragment"
	t.Setenv("BELLEK_URL", server)
	_, err := Load()
	require.EqualError(t, err, noLogin)

	require.NoError(t, credentials.Save("https://bellek.example:8443", credentials.Credential{Token: "bk_other"}))
	require.NoError(t, credentials.Save(server, credentials.Credential{Token: "bk_stored"}))
	cfg, err := Load()
	require.NoError(t, err)
	require.Equal(t, server, cfg.ServerURL)
	require.Equal(t, "bk_stored", cfg.Token, "the login is stored under the whole address")
}

func TestClearTextIsPlainHTTPToAnotherMachine(t *testing.T) {
	tests := []struct {
		url  string
		want bool
	}{
		{"http://localhost:8080", false},
		{"http://127.0.0.1:8080", false},
		{"http://127.0.0.2:8080", false},
		{"http://[::1]:8080", false},
		{"https://bellek.example.com", false},
		{"http://bellek.example.com", true},
		{"HTTP://bellek.example.com", true},
		{"http://192.168.1.10:8080", true},
		{"http://[2001:db8::1]:8080", true},
		{"http://[bellek", false},
	}
	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			require.Equal(t, tt.want, (&Config{ServerURL: tt.url}).ClearText())
		})
	}
}

func TestLoadUsesTheStoredLoginOnlyWithoutBellekToken(t *testing.T) {
	clearEnv(t)
	t.Setenv("BELLEK_URL", "http://localhost:8080/")
	require.NoError(t, credentials.Save("http://localhost:8080", credentials.Credential{Token: "bk_stored"}))
	require.NoError(t, credentials.Save("https://bellek.si", credentials.Credential{Token: "bk_other_server"}))

	cfg, err := Load()
	require.NoError(t, err)
	require.Equal(t, "bk_stored", cfg.Token, "the login of the server in BELLEK_URL")
	require.Equal(t, TokenFromLogin, cfg.TokenSource)

	t.Setenv("BELLEK_TOKEN", testToken)
	cfg, err = Load()
	require.NoError(t, err)
	require.Equal(t, testToken, cfg.Token, "BELLEK_TOKEN wins")
	require.Equal(t, TokenFromEnv, cfg.TokenSource)
}

func TestLoadWithoutKeyNeedsNoKey(t *testing.T) {
	clearEnv(t)
	cfg, err := LoadWithoutKey()
	require.NoError(t, err)
	require.Equal(t, DefaultServerURL, cfg.ServerURL)
	require.Empty(t, cfg.Token)
}

func TestLoadRefusesAStoredLoginThatIsNotAKey(t *testing.T) {
	clearEnv(t)
	require.NoError(t, credentials.Save(DefaultServerURL, credentials.Credential{Token: "static"}))
	_, err := Load()
	require.ErrorContains(t, err, "bellek login")
}

func TestLoadReadsTheStoredLoginOnlyWhenItNeedsIt(t *testing.T) {
	clearEnv(t)
	path, err := credentials.Path()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte("{"), 0o600))

	_, err = Load()
	require.ErrorContains(t, err, "is not valid JSON", "a broken file is reported, not taken as no login")

	t.Setenv("BELLEK_TOKEN", testToken)
	cfg, err := Load()
	require.NoError(t, err, "BELLEK_TOKEN never reads the file")
	require.Equal(t, testToken, cfg.Token)
}
