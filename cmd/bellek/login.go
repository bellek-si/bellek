package main

import (
	"bufio"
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
	loginCodePrompt = "Login code: "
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
		return runLogin(ctx, cfg, typed(cmd.InOrStdin()), cmd.OutOrStdout(), open)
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

// typed gives the input only when a person can type into it, so a script that
// pipes something else into bellek login does not have it read as codes.
func typed(in io.Reader) io.Reader {
	f, ok := in.(*os.File)
	if !ok {
		return in
	}
	if info, err := f.Stat(); err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return nil
	}
	return f
}

type loginAnswer struct {
	token  string
	err    error
	pasted bool
}

func runLogin(ctx context.Context, cfg *config.Config, in io.Reader, out io.Writer, open func(string) error) error {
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
	fmt.Fprintf(out, "Approve the login in a browser:\n\n  %s\n\n", page)
	if open != nil {
		_ = open(page)
	}
	var lines *bufio.Scanner
	pasting := make(chan struct{})
	if in != nil {
		lines = bufio.NewScanner(in)
		fmt.Fprint(out, loginCodePrompt)
		go func() {
			defer close(pasting)
			readLoginCodes(lines, out, state, public, private, answers)
		}()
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
	if in != nil && !a.pasted {
		fmt.Fprintln(out)
	}
	if a.err != nil {
		return a.err
	}

	me, err := client.New(cfg.ServerURL, a.token, client.WithVersion(Version)).Me(ctx)
	if err != nil {
		return fmt.Errorf("the server did not accept the new key: %w", err)
	}
	if a.pasted {
		// A code can be made by anyone who saw the page address, so the
		// person confirms whose key it is before it is kept.
		<-pasting
		fmt.Fprintf(out, "This key acts as %s <%s> in workspace %s. Store it? [y/N] ", printable(me.User.Name), printable(me.User.Email), printable(me.Workspace.Name))
		if !lines.Scan() || !strings.EqualFold(strings.TrimSpace(lines.Text()), "y") {
			return errors.New("the key was not stored")
		}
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

// readLoginCodes takes the codes a person pastes while the command waits. A
// line that is not this login's code is reported and the wait goes on.
func readLoginCodes(lines *bufio.Scanner, out io.Writer, state string, public, private *[32]byte, answers chan<- loginAnswer) {
	for lines.Scan() {
		line := strings.TrimSpace(lines.Text())
		if line == "" {
			continue
		}
		got, sealed, ok := api.SplitClientLoginCode(line)
		if ok && subtle.ConstantTimeCompare([]byte(got), []byte(state)) == 1 {
			if token, err := api.OpenKey(sealed, public, private); err == nil {
				select {
				case answers <- loginAnswer{token: token, pasted: true}:
				default:
				}
				return
			}
		}
		fmt.Fprint(out, "Not the code of this login.\n"+loginCodePrompt)
	}
	if lines.Err() != nil {
		fmt.Fprintln(out, "\nThat line was too long to be a code. Finish in the browser, or run bellek login again.")
	}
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
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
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
