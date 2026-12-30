package main

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
	kiteconnect "github.com/zerodha/gokiteconnect/v4"
)

// newTestApp returns an app using a fake Kite API that accepts only validToken,
// and a counter of the logins made.
func newTestApp(t *testing.T, profileStatus int) (*app, *int) {
	const validToken = "new_token"

	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/session/token":
			if r.FormValue("request_token") != "req" {
				w.WriteHeader(http.StatusForbidden)
				w.Write([]byte(`{"error_type":"TokenException","message":"bad request token"}`))
				return
			}
			w.Write([]byte(`{"data":{"access_token":"` + validToken + `"}}`))
		case r.Header.Get("Authorization") == "token key:"+validToken:
			w.Write([]byte(`{"data":{"user_id":"AB1234"}}`))
		case profileStatus == http.StatusForbidden:
			w.WriteHeader(profileStatus)
			w.Write([]byte(`{"error_type":"TokenException","message":"expired"}`))
		default:
			w.WriteHeader(profileStatus)
			w.Write([]byte(`{"error_type":"GeneralException","message":"down"}`))
		}
	}))
	t.Cleanup(api.Close)

	// Find a free port for the redirect.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	redirect := "http://" + ln.Addr().String() + "/callback"
	ln.Close()

	kc := kiteconnect.New("key")
	kc.SetBaseURI(api.URL)

	logins := 0
	a := &app{
		kc:          kc,
		apiSecret:   "secret",
		redirectURL: redirect,
		tokenFile:   filepath.Join(t.TempDir(), "kite", "access_token"),
	}

	// Act as the browser and Kite's redirect.
	a.openBrowser = func(loginURL string) error {
		logins++
		u, err := url.Parse(loginURL)
		if err != nil {
			return err
		}
		params, err := url.ParseQuery(u.Query().Get("redirect_params"))
		if err != nil {
			return err
		}

		// A forged redirect must be ignored.
		if code := get(redirect + "?state=wrong&request_token=forged"); code != http.StatusBadRequest {
			return errors.New("forged redirect was accepted")
		}
		params.Set("request_token", "req")
		if code := get(redirect + "?" + params.Encode()); code != http.StatusOK {
			return errors.New("redirect was rejected")
		}
		return nil
	}
	return a, &logins
}

func get(u string) int {
	resp, err := http.Get(u)
	if err != nil {
		return 0
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestLoginOnceAndReuse(t *testing.T) {
	a, logins := newTestApp(t, http.StatusForbidden)

	// Nothing is saved yet.
	require.NoError(t, a.authenticate())
	require.Equal(t, 1, *logins)
	saved, err := os.ReadFile(a.tokenFile)
	require.NoError(t, err)
	require.Equal(t, "new_token", string(saved))

	// The saved token is reused.
	a.kc.SetAccessToken("")
	require.NoError(t, a.authenticate())
	require.Equal(t, 1, *logins)

	// An expired token needs a login, and the file is made private again.
	require.NoError(t, os.WriteFile(a.tokenFile, []byte("old_token"), 0o644))
	require.NoError(t, os.Chmod(a.tokenFile, 0o644))
	require.NoError(t, a.authenticate())
	require.Equal(t, 2, *logins)
	if runtime.GOOS != "windows" {
		info, err := os.Stat(a.tokenFile)
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}
}

func TestOtherErrorsDontLogin(t *testing.T) {
	a, logins := newTestApp(t, http.StatusInternalServerError)
	require.NoError(t, saveToken(a.tokenFile, "saved"))

	require.EqualError(t, a.authenticate(), "down")
	require.Equal(t, 0, *logins)
	saved, err := os.ReadFile(a.tokenFile)
	require.NoError(t, err)
	require.Equal(t, "saved", string(saved))
}

func TestRedirectMustBeLocal(t *testing.T) {
	for _, u := range []string{"http://0.0.0.0:8080/", "http://example.com:80/", "https://127.0.0.1:8080/", "http://127.0.0.1/"} {
		a, logins := newTestApp(t, http.StatusForbidden)
		a.redirectURL = u
		require.Error(t, a.authenticate())
		require.Equal(t, 0, *logins)
	}
}
