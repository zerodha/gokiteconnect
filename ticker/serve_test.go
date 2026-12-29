package kiteticker

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
)

func TestSetReconnectMaxDelay(t *testing.T) {
	tk := New("key", "token")
	require.Error(t, tk.SetReconnectMaxDelay(time.Second))
	require.Equal(t, defaultReconnectMaxDelay, tk.reconnectMaxDelay)
	require.NoError(t, tk.SetReconnectMaxDelay(reconnectMinDelay))
	require.NoError(t, tk.SetReconnectMaxDelay(30*time.Second))
	require.Equal(t, 30*time.Second, tk.reconnectMaxDelay)
}

func TestParseBinaryMalformed(t *testing.T) {
	tests := map[string][]byte{
		"missing packet length": {0, 1},
		"truncated packet":      {0, 1, 0, 44, 1},
		"empty packet":          {0, 1, 0, 0},
		"unknown packet length": {0, 1, 0, 12, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12},
	}
	for name, inp := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := New("key", "token").parseBinary(inp)
			require.Error(t, err)
		})
	}
}

func TestTextErrorMessage(t *testing.T) {
	var got []string
	tk := New("key", "token")
	tk.OnError(func(err error) { got = append(got, err.Error()) })

	tk.processTextMessage([]byte(`{"type":"error","data":"100% bad"}`))
	tk.processTextMessage([]byte(`{"type":"error","data":null}`))
	require.Equal(t, []string{"100% bad", "<nil>"}, got)
}

// serve runs the ticker without auto reconnect and fails if it doesn't return.
func serve(t *testing.T, u url.URL) {
	t.Helper()
	tk := New("key", "token")
	tk.SetAutoReconnect(false)
	tk.SetRootURL(u)

	done := make(chan struct{})
	go func() {
		defer close(done)
		tk.Serve()
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		tk.Stop()
		t.Fatal("Serve did not return")
	}
}

func TestServeWithoutAutoReconnect(t *testing.T) {
	var conns int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&conns, 1)
		up := websocket.Upgrader{}
		if c, err := up.Upgrade(w, r, nil); err == nil {
			c.Close()
		}
	}))
	u, err := url.Parse(srv.URL)
	require.NoError(t, err)
	u.Scheme = "ws"

	// The server drops the connection.
	serve(t, *u)
	require.EqualValues(t, 1, atomic.LoadInt32(&conns))

	// The server can't be reached.
	srv.Close()
	serve(t, *u)
}

func TestNotConnected(t *testing.T) {
	tk := New("key", "token")
	require.Equal(t, errNotConnected, tk.Subscribe([]uint32{1}))
	require.Equal(t, errNotConnected, tk.SetMode(ModeFull, []uint32{1}))
	require.Equal(t, errNotConnected, tk.Resubscribe())
	require.Equal(t, errNotConnected, tk.Unsubscribe([]uint32{2}))
	require.Equal(t, errNotConnected, tk.Close())

	// Failed writes keep the subscription and its mode for the next connection.
	require.Equal(t, map[uint32]Mode{1: ModeFull}, tk.subscribedTokens)
}

// Changes subscriptions from many goroutines while the connection is dropped
// and reestablished. Meant to be run with -race.
func TestConcurrentUseDuringReconnect(t *testing.T) {
	const fixedToken = 999

	var (
		conns    int32
		restored = make(chan struct{})
		once     sync.Once
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up := websocket.Upgrader{}
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()

		first := atomic.AddInt32(&conns, 1) == 1
		for i := 0; ; i++ {
			var msg struct {
				Type string        `json:"a"`
				Val  []interface{} `json:"v"`
			}
			if err := c.ReadJSON(&msg); err != nil {
				return
			}

			// Drop the first connection while it's in use.
			if first && i == 200 {
				return
			}

			// The mode of the fixed token is set again only by a resubscribe.
			if !first && msg.Type == "mode" && msg.Val[0] == string(ModeFull) {
				for _, to := range msg.Val[1].([]interface{}) {
					if to == float64(fixedToken) {
						once.Do(func() { close(restored) })
					}
				}
			}
		}
	}))
	defer srv.Close()
	u, err := url.Parse(srv.URL)
	require.NoError(t, err)
	u.Scheme = "ws"

	tk := New("key", "token")
	tk.SetRootURL(*u)
	tk.reconnectMaxDelay = 10 * time.Millisecond

	connected := make(chan struct{})
	var connectOnce sync.Once
	tk.OnConnect(func() {
		connectOnce.Do(func() {
			// Methods must be callable from callbacks.
			tk.Subscribe([]uint32{fixedToken})
			tk.SetMode(ModeFull, []uint32{fixedToken})
			close(connected)
		})
	})
	tk.OnError(func(error) {
		// Don't wait for the data timeout to notice the dropped connection.
		tk.lastPingTime.Set(time.Now().Add(-time.Minute))
	})

	go tk.Serve()
	defer tk.Stop()

	select {
	case <-connected:
	case <-time.After(5 * time.Second):
		t.Fatal("ticker did not connect")
	}

	var wg sync.WaitGroup
	stop := make(chan struct{})
	for i := uint32(1); i <= 8; i++ {
		wg.Add(1)
		go func(token uint32) {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				// Writes fail while disconnected, which is expected.
				tk.Subscribe([]uint32{token})
				tk.SetMode(ModeQuote, []uint32{token})
				tk.Unsubscribe([]uint32{token})
				tk.SetAccessToken("token")
				time.Sleep(time.Millisecond)
			}
		}(i)
	}

	select {
	case <-restored:
	case <-time.After(15 * time.Second):
		t.Error("subscription was not restored after reconnect")
	}
	close(stop)
	wg.Wait()
}
