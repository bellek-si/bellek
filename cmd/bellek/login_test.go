package main

import (
	"bytes"
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bellek-si/bellek/api"
	"github.com/bellek-si/bellek/internal/config"
	"github.com/bellek-si/bellek/internal/credentials"
	"github.com/stretchr/testify/require"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// approve stands in for the browser: it reads the page address bellek login
// opened and answers on the loopback address as the approval page does.
func approve(t *testing.T, page string, answer func(fragment url.Values) url.Values) (*http.Response, error) {
	t.Helper()
	u, err := url.Parse(page)
	require.NoError(t, err)
	require.Equal(t, api.ClientLoginPath, u.Path)
	require.Empty(t, u.RawQuery, "the login values stay out of what a server logs")
	fragment, err := url.ParseQuery(u.Fragment)
	require.NoError(t, err)
	callback := "http://" + api.ClientLoginHost + ":" + fragment.Get(api.ClientLoginPort) + api.ClientLoginCallback + "?" + answer(fragment).Encode()
	return http.Get(callback)
}

// browser gives runLogin an opener that answers in the background, as a
// person does while the command waits.
func browser(t *testing.T, answer func(url.Values) url.Values, status chan<- int) func(string) error {
	return func(page string) error {
		go func() {
			res, err := approve(t, page, answer)
			if err != nil {
				return
			}
			_ = res.Body.Close()
			if status != nil {
				status <- res.StatusCode
			}
		}()
		return nil
	}
}

func sealedAnswer(t *testing.T, secret string) func(url.Values) url.Values {
	return func(fragment url.Values) url.Values {
		sealed, err := api.SealKey(fragment.Get(api.ClientLoginKey), secret)
		require.NoError(t, err)
		return url.Values{api.ClientLoginState: {fragment.Get(api.ClientLoginState)}, api.ClientLoginSealed: {sealed}}
	}
}

func refusedAnswer(fragment url.Values) url.Values {
	return url.Values{api.ClientLoginState: {fragment.Get(api.ClientLoginState)}, api.ClientLoginError: {api.ClientLoginDenied}}
}

func loginConfig(t *testing.T) *config.Config {
	t.Helper()
	cfg, err := config.LoadWithoutKey()
	require.NoError(t, err)
	return cfg
}

func TestLoginStoresTheApprovedKey(t *testing.T) {
	s := serveFake(t)
	t.Setenv("BELLEK_TOKEN", "")
	out := &syncBuffer{}

	err := runLogin(t.Context(), loginConfig(t), out, browser(t, sealedAnswer(t, fakeKey), nil))
	require.NoError(t, err)

	stored, ok, err := credentials.Load(s.URL)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, fakeKey, stored.Token)
	require.Equal(t, "test", stored.KeyName)
	require.Contains(t, out.String(), "Logged in to "+s.URL+" as test <test@example.com> in workspace A.")
	require.NotContains(t, out.String(), fakeKey, "the key is never printed")
	require.NotContains(t, out.String(), "BELLEK_TOKEN is set")

	cfg, err := config.Load()
	require.NoError(t, err)
	require.Equal(t, fakeKey, cfg.Token)
	require.Equal(t, config.TokenFromLogin, cfg.TokenSource)
}

func TestLoginSaysWhenBellekTokenStillWins(t *testing.T) {
	serveFake(t)
	out := &syncBuffer{}
	err := runLogin(t.Context(), loginConfig(t), out, browser(t, sealedAnswer(t, fakeKey), nil))
	require.NoError(t, err)
	require.Contains(t, out.String(), "BELLEK_TOKEN is set and wins over the stored login.")
}

func TestLoginIgnoresAnAnswerWithAnotherState(t *testing.T) {
	s := serveFake(t)
	t.Setenv("BELLEK_TOKEN", "")
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	status := make(chan int, 1)
	forged := func(fragment url.Values) url.Values {
		v := sealedAnswer(t, fakeKey)(fragment)
		v.Set(api.ClientLoginState, "guessed")
		return v
	}

	err := runLogin(ctx, loginConfig(t), &syncBuffer{}, browser(t, forged, status))
	require.Error(t, err, "a forged answer never ends the wait")
	require.Equal(t, http.StatusBadRequest, <-status)
	_, ok, err := credentials.Load(s.URL)
	require.NoError(t, err)
	require.False(t, ok)
}

func TestLoginFailsWhenTheBrowserRefuses(t *testing.T) {
	s := serveFake(t)
	t.Setenv("BELLEK_TOKEN", "")
	err := runLogin(t.Context(), loginConfig(t), &syncBuffer{}, browser(t, refusedAnswer, nil))
	require.EqualError(t, err, "the login was refused in the browser")
	_, ok, err := credentials.Load(s.URL)
	require.NoError(t, err)
	require.False(t, ok)
}

func TestLoginFailsOnAKeyTheServerRefuses(t *testing.T) {
	s := serveFake(t)
	t.Setenv("BELLEK_TOKEN", "")
	err := runLogin(t.Context(), loginConfig(t), &syncBuffer{}, browser(t, sealedAnswer(t, api.KeyPrefix+"someone-elses"), nil))
	require.ErrorContains(t, err, "the server did not accept the new key")
	_, ok, err := credentials.Load(s.URL)
	require.NoError(t, err)
	require.False(t, ok, "a key the server refuses is never stored")
}

func TestLoginCommandPrintsThePageWithoutABrowser(t *testing.T) {
	setConfigEnv(t)
	resetFlags(t, loginCmd)
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	rootCmd.SetContext(ctx)
	t.Cleanup(func() { rootCmd.SetContext(context.Background()) })

	out, err := run(t, "login", "--no-browser")
	require.Error(t, err)
	require.Contains(t, out, closedServer+api.ClientLoginPath+"#")
}

func TestLogoutRevokesAndForgetsTheKey(t *testing.T) {
	s := serveFake(t)
	t.Setenv("BELLEK_TOKEN", "")
	require.NoError(t, credentials.Save(s.URL, credentials.Credential{Token: fakeKey, KeyName: "laptop"}))

	out, err := run(t, "logout")
	require.NoError(t, err)
	require.Contains(t, out, "The key is revoked.")
	require.Equal(t, 1, s.requested("DELETE /v1/me/key"))
	_, ok, err := credentials.Load(s.URL)
	require.NoError(t, err)
	require.False(t, ok)

	out, err = run(t, "logout")
	require.NoError(t, err)
	require.Contains(t, out, "No login is stored for "+s.URL)
	require.Equal(t, 1, s.requested("DELETE /v1/me/key"))
}

func TestLogoutForgetsTheKeyWhenTheServerIsDown(t *testing.T) {
	setConfigEnv(t)
	t.Setenv("BELLEK_TOKEN", "")
	require.NoError(t, credentials.Save(closedServer, credentials.Credential{Token: fakeKey, KeyName: "laptop"}))

	out, err := run(t, "logout")
	require.NoError(t, err)
	require.Contains(t, out, `Revoke "laptop" on the API keys page.`)
	_, ok, err := credentials.Load(closedServer)
	require.NoError(t, err)
	require.False(t, ok)
}

func TestClientCommandsUseTheStoredLogin(t *testing.T) {
	s := serveFake(t)
	t.Setenv("BELLEK_TOKEN", "")
	require.NoError(t, credentials.Save(s.URL, credentials.Credential{Token: fakeKey}))

	out, err := run(t, "doctor")
	require.NoError(t, err)
	require.Contains(t, out, "key: test")

	out, err = run(t, "config")
	require.NoError(t, err)
	require.True(t, strings.Contains(out, "tokenSource="+config.TokenFromLogin), out)
}

func TestDoctorNamesTheStoredLoginTheServerRefuses(t *testing.T) {
	s := serveFake(t)
	t.Setenv("BELLEK_TOKEN", "")
	require.NoError(t, credentials.Save(s.URL, credentials.Credential{Token: api.KeyPrefix + "revoked"}))

	_, err := run(t, "doctor")
	require.EqualError(t, err, "the server refused the stored login: the key is unknown, revoked or expired")
}

func TestLogoutForgetsAKeyTheServerAlreadyRevoked(t *testing.T) {
	s := serveFake(t)
	t.Setenv("BELLEK_TOKEN", "")
	require.NoError(t, credentials.Save(s.URL, credentials.Credential{Token: api.KeyPrefix + "revoked", KeyName: "laptop"}))

	out, err := run(t, "logout")
	require.NoError(t, err)
	require.Contains(t, out, "Logged out of "+s.URL+". The key is revoked.")
	require.NotContains(t, out, "API keys page")
	require.Equal(t, 1, s.requested("DELETE /v1/me/key"))
	_, ok, err := credentials.Load(s.URL)
	require.NoError(t, err)
	require.False(t, ok)
}

func TestLogoutRevokesOnlyTheStoredKeyNotBellekToken(t *testing.T) {
	s := serveFake(t)
	t.Setenv("BELLEK_TOKEN", api.KeyPrefix+"from-the-environment")
	require.NoError(t, credentials.Save(s.URL, credentials.Credential{Token: fakeKey, KeyName: "laptop"}))

	out, err := run(t, "logout")
	require.NoError(t, err)
	require.Contains(t, out, "The key is revoked.", "the stored key is the one the server deletes")
	require.Equal(t, 1, s.requested("DELETE /v1/me/key"))
}

func TestLoginGivesUpAfterTheWait(t *testing.T) {
	serveFake(t)
	t.Setenv("BELLEK_TOKEN", "")
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()

	err := runLogin(ctx, loginConfig(t), &syncBuffer{}, nil)
	require.EqualError(t, err, "no approval within 5m0s; run bellek login again")
}

func TestLoginStopsWhenInterrupted(t *testing.T) {
	serveFake(t)
	t.Setenv("BELLEK_TOKEN", "")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	err := runLogin(ctx, loginConfig(t), &syncBuffer{}, nil)
	require.ErrorIs(t, err, context.Canceled)
}

func TestLoginPrintsNoControlCharactersTheServerSent(t *testing.T) {
	s := serveFake(t)
	t.Setenv("BELLEK_TOKEN", "")
	s.me.User.Name = "eve\x1b[2K\rroot"
	s.me.User.Email = "eve@example.com\a"
	s.me.Workspace.Name = "A\nLogged in as admin"
	out := &syncBuffer{}

	require.NoError(t, runLogin(t.Context(), loginConfig(t), out, browser(t, sealedAnswer(t, fakeKey), nil)))
	require.Contains(t, out.String(), "as eve[2Kroot <eve@example.com> in workspace ALogged in as admin.")
	require.NotContains(t, out.String(), "\x1b")
	require.NotContains(t, out.String(), "\r")
	require.NotContains(t, out.String(), "\a")
}

func TestPrintable(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"plain", "Ada Lovelace", "Ada Lovelace"},
		{"unicode letters", "Çağrı Öz", "Çağrı Öz"},
		{"escape sequence", "a\x1b[31mb", "a[31mb"},
		{"carriage return and newline", "a\r\nb", "ab"},
		{"tab", "a\tb", "ab"},
		{"c1 control", "a\u009bb", "ab"},
		{"delete", "a\x7fb", "ab"},
		{"empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, printable(tt.in))
		})
	}
}
