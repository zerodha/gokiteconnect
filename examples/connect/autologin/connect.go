// This example needs a browser login only once a day. It saves the access token
// and reuses it until it expires, which is at 6 AM on the next day. When a login
// is needed, it opens the browser and receives the request token on a local
// server, so nothing has to be copied by hand.
//
// Set the redirect URL of your app in the Kite developer console to
// http://127.0.0.1:8080/callback, and then run:
//
//	KITE_API_KEY=xxx KITE_API_SECRET=xxx go run ./examples/connect/autologin
//
// Set KITE_REDIRECT_URL to use another local address.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	kiteconnect "github.com/zerodha/gokiteconnect/v4"
)

const (
	defaultRedirectURL = "http://127.0.0.1:8080/callback"
	loginTimeout       = 5 * time.Minute
)

// app holds what is needed to get an access token.
type app struct {
	kc          *kiteconnect.Client
	apiSecret   string
	redirectURL string
	tokenFile   string
	openBrowser func(loginURL string) error
}

func main() {
	apiKey, apiSecret := os.Getenv("KITE_API_KEY"), os.Getenv("KITE_API_SECRET")
	if apiKey == "" || apiSecret == "" {
		log.Fatal("KITE_API_KEY and KITE_API_SECRET must be set")
	}

	redirectURL := os.Getenv("KITE_REDIRECT_URL")
	if redirectURL == "" {
		redirectURL = defaultRedirectURL
	}

	// Keep the token outside the project so that it can't be committed.
	configDir, err := os.UserConfigDir()
	if err != nil {
		log.Fatalf("Error finding config directory: %v", err)
	}

	a := &app{
		kc:          kiteconnect.New(apiKey),
		apiSecret:   apiSecret,
		redirectURL: redirectURL,
		tokenFile:   filepath.Join(configDir, "gokiteconnect", "access_token"),
		openBrowser: openBrowser,
	}
	if err := a.authenticate(); err != nil {
		log.Fatalf("Error logging in: %v", err)
	}

	margins, err := a.kc.GetUserMargins()
	if err != nil {
		log.Fatalf("Error getting margins: %v", err)
	}
	fmt.Println("margins: ", margins)
}

// authenticate uses the saved access token, or logs in if it's not valid.
func (a *app) authenticate() error {
	saved, err := os.ReadFile(a.tokenFile)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	if token := strings.TrimSpace(string(saved)); token != "" {
		a.kc.SetAccessToken(token)

		_, err := a.kc.GetUserProfile()
		if err == nil {
			return nil
		}

		// Only a rejected token needs a login, not a network failure for example.
		var kiteErr kiteconnect.Error
		if !errors.As(err, &kiteErr) || kiteErr.ErrorType != kiteconnect.TokenError {
			return err
		}
		a.kc.SetAccessToken("")
	}

	requestToken, err := a.waitForLogin()
	if err != nil {
		return err
	}

	// This also sets the access token on the client.
	session, err := a.kc.GenerateSession(requestToken, a.apiSecret)
	if err != nil {
		return err
	}

	return saveToken(a.tokenFile, session.AccessToken)
}

// waitForLogin opens the login page and returns the request token that Kite
// sends to the redirect URL.
func (a *app) waitForLogin() (string, error) {
	u, err := url.Parse(a.redirectURL)
	if err != nil {
		return "", err
	}

	// The request token must not be received over a network.
	if ip := net.ParseIP(u.Hostname()); u.Scheme != "http" || u.Port() == "" || ip == nil || !ip.IsLoopback() {
		return "", fmt.Errorf("redirect URL must look like %s, got %s", defaultRedirectURL, a.redirectURL)
	}

	// Kite returns the state as is, which proves that the redirect belongs to
	// this login and wasn't triggered by another page.
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	state := hex.EncodeToString(b)

	requestTokens := make(chan string, 1)
	srv := &http.Server{
		ReadHeaderTimeout: 5 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			if r.URL.Path != u.Path || q.Get("state") != state || q.Get("request_token") == "" {
				http.Error(w, "Not a valid login response.", http.StatusBadRequest)
				return
			}

			select {
			case requestTokens <- q.Get("request_token"):
			default: // Already received.
			}
			fmt.Fprintln(w, "Login received. You can close this tab.")
		}),
	}

	ln, err := net.Listen("tcp", u.Host)
	if err != nil {
		return "", err
	}

	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()
	defer func() {
		// Let the browser receive the response before closing.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		srv.Shutdown(ctx)
	}()

	loginURL := a.kc.GetLoginURLWithparams(url.Values{"state": {state}})
	fmt.Println("Log in to Kite to continue:", loginURL)
	if err := a.openBrowser(loginURL); err != nil {
		fmt.Println("Could not open the browser, open the URL yourself:", err)
	}

	select {
	case token := <-requestTokens:
		return token, nil
	case err := <-serveErr:
		return "", err
	case <-time.After(loginTimeout):
		return "", errors.New("timed out waiting for login")
	}
}

// saveToken writes the token to a file that only the current user can read.
func saveToken(path, token string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}

	// CreateTemp makes the file private, even if an existing one isn't.
	f, err := os.CreateTemp(dir, "access_token-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // Does nothing once renamed.

	if _, err := f.WriteString(token); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}

	return os.Rename(f.Name(), path)
}

func openBrowser(u string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", u).Run()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", u).Run()
	default:
		return exec.Command("xdg-open", u).Run()
	}
}
