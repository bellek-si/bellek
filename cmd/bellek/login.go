package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/bellek-si/bellek/api"
	"github.com/bellek-si/bellek/client"
	"github.com/bellek-si/bellek/internal/config"
	"github.com/bellek-si/bellek/internal/credentials"
	"github.com/spf13/cobra"
)

const (
	loginWait       = 5 * time.Minute
	loginDonePage   = "<!doctype html><meta charset=\"utf-8\"><title>Bellek</title><p>bellek is logged in. You can close this tab.</p>"
	loginFailedPage = "<!doctype html><meta charset=\"utf-8\"><title>Bellek</title><p>The login did not finish. See the terminal where bellek login runs.</p>"
)

var loginNoBrowser bool

var loginCmd = &cobra.Command{
	Use:   "login",
	Short: "Approve this machine in the browser and store its API key",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		cfg, err := config.LoadWithoutKey()
		if err != nil {
			return fmt.Errorf("config: %w", err)
		}
		open := openBrowser
		if loginNoBrowser {
			open = nil
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), loginWait)
		defer cancel()
		return runLogin(ctx, cfg, cmd.OutOrStdout(), open)
	},
}

var logoutCmd = &cobra.Command{
	Use:   "logout",
	Short: "Revoke the stored API key and forget it",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		cfg, err := config.LoadWithoutKey()
		if err != nil {
			return fmt.Errorf("config: %w", err)
		}
		return runLogout(cmd.Context(), cfg, cmd.OutOrStdout())
	},
}

type loginAnswer struct {
	token string
	err   error
}

func runLogin(ctx context.Context, cfg *config.Config, out io.Writer, open func(string) error) error {
	public, private, err := api.NewSealKeys()
	if err != nil {
		return err
	}
	state := rand.Text()

	ln, err := net.Listen("tcp", net.JoinHostPort(api.ClientLoginHost, "0"))
	if err != nil {
		return fmt.Errorf("listen for the browser: %w", err)
	}
	answers := make(chan loginAnswer, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+api.ClientLoginCallback, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if subtle.ConstantTimeCompare([]byte(q.Get(api.ClientLoginState)), []byte(state)) != 1 {
			http.Error(w, "unknown login", http.StatusBadRequest)
			return
		}
		var a loginAnswer
		if q.Get(api.ClientLoginError) != "" {
			a.err = errors.New("the login was refused in the browser")
		} else {
			a.token, a.err = api.OpenKey(q.Get(api.ClientLoginSealed), public, private)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if a.err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, loginFailedPage)
		} else {
			_, _ = io.WriteString(w, loginDonePage)
		}
		select {
		case answers <- a:
		default:
		}
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()

	hostname, _ := os.Hostname()
	page := cfg.ServerURL + api.ClientLoginPath + "#" + url.Values{
		api.ClientLoginPort:  {strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)},
		api.ClientLoginState: {state},
		api.ClientLoginKey:   {api.EncodeSealKey(public)},
		api.ClientLoginName:  {hostname},
	}.Encode()

	if cfg.ClearText() {
		fmt.Fprintf(out, "warning: %s is plain http to another machine, so the key crosses the network unencrypted\n", cfg.ServerURL)
	}
	fmt.Fprintf(out, "Open this page in a browser on this machine and approve the login:\n\n  %s\n\nWaiting for the approval.\n", page)
	if open != nil {
		_ = open(page)
	}

	var a loginAnswer
	select {
	case a = <-answers:
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("no approval within %s; run bellek login again", loginWait)
		}
		return ctx.Err()
	}
	if a.err != nil {
		return a.err
	}

	me, err := client.New(cfg.ServerURL, a.token, client.WithVersion(Version)).Me(ctx)
	if err != nil {
		return fmt.Errorf("the server did not accept the new key: %w", err)
	}
	stored := credentials.Credential{Token: a.token, KeyName: me.Key.Name, User: me.User.Email, Workspace: me.Workspace.Name, CreatedAt: time.Now().UTC()}
	if err := credentials.Save(cfg.ServerURL, stored); err != nil {
		return fmt.Errorf("store the key: %w", err)
	}
	path, _ := credentials.Path()
	fmt.Fprintf(out, "Logged in to %s as %s <%s> in workspace %s.\nThe key %q is stored in %s.\n", cfg.ServerURL, printable(me.User.Name), printable(me.User.Email), printable(me.Workspace.Name), me.Key.Name, path)
	if cfg.Token != "" {
		fmt.Fprintln(out, "BELLEK_TOKEN is set and wins over the stored login. Unset it to use this login.")
	}
	return nil
}

func runLogout(ctx context.Context, cfg *config.Config, out io.Writer) error {
	stored, ok, err := credentials.Load(cfg.ServerURL)
	if err != nil {
		return err
	}
	if !ok {
		fmt.Fprintf(out, "No login is stored for %s.\n", cfg.ServerURL)
		return nil
	}
	revokeErr := client.New(cfg.ServerURL, stored.Token, client.WithVersion(Version)).RevokeKey(ctx)
	if err := credentials.Delete(cfg.ServerURL); err != nil {
		return err
	}
	switch {
	case revokeErr == nil, client.IsCode(revokeErr, api.CodeUnauthorized):
		fmt.Fprintf(out, "Logged out of %s. The key is revoked.\n", cfg.ServerURL)
	default:
		fmt.Fprintf(out, "Logged out of %s, but the server did not revoke the key: %v. Revoke %q on the API keys page.\n", cfg.ServerURL, revokeErr, stored.KeyName)
	}
	return nil
}

// printable keeps a name the server sent from rewriting the terminal line that
// says whose key was stored.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}

func openBrowser(page string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", page).Start()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", page).Start()
	default:
		return exec.Command("xdg-open", page).Start()
	}
}

func init() {
	loginCmd.Flags().BoolVar(&loginNoBrowser, "no-browser", false, "print the page address without opening a browser")
	rootCmd.AddCommand(loginCmd, logoutCmd)
}
