package kiteconnect

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jarcoal/httpmock"
)

const (
	uriGetInstrumentsExchangeTest string = "/instruments/nse"
	uriGetHistoricalTest          string = "/instruments/historical/123/myinterval"
	uriGetHistoricalWithOITest    string = "/instruments/historical/456/myinterval"
)

// Test New Kite Connect instance
func TestNewClient(t *testing.T) {
	t.Parallel()

	apiKey := "api_key"
	client := New(apiKey)

	if client.apiKey != apiKey {
		t.Errorf("Api key is not assigned properly.")
	}
}

// Test all client setters
func TestClientSetters(t *testing.T) {
	t.Parallel()

	apiKey := "kitefront"
	client := New(apiKey)

	customDebug := true
	customBaseURI := "test"
	customTimeout := 1000 * time.Millisecond
	customAccessToken := "someaccesstoken"
	customHTTPClientTimeout := time.Duration(2000)
	customHTTPClient := &http.Client{
		Timeout: customHTTPClientTimeout,
	}

	// Check if default debug is false
	if client.debug != false || client.httpClient.GetClient().debug != false {
		t.Errorf("Default debug is not false.")
	}

	// Set custom debug
	client.SetDebug(customDebug)
	if client.debug != customDebug || client.httpClient.GetClient().debug != customDebug {
		t.Errorf("Debug is not set properly.")
	}

	// Test default base uri
	if client.baseURI != baseURI {
		t.Errorf("Default base URI is not set properly.")
	}

	// Set custom base URI
	client.SetBaseURI(customBaseURI)
	if client.baseURI != customBaseURI {
		t.Errorf("Base URI is not set properly.")
	}

	// Test default timeout
	if client.httpClient.GetClient().client.Timeout != requestTimeout {
		t.Errorf("Default request timeout is not set properly.")
	}

	// Set custom timeout for default http client
	client.SetTimeout(customTimeout)
	if client.httpClient.GetClient().client.Timeout != customTimeout {
		t.Errorf("HTTPClient timeout is not set properly.")
	}

	// Set access token
	client.SetAccessToken(customAccessToken)
	if client.accessToken != customAccessToken {
		t.Errorf("Access token is not set properly.")
	}

	// Set custom HTTP Client
	client.SetHTTPClient(customHTTPClient)
	if client.httpClient.GetClient().client != customHTTPClient {
		t.Errorf("Custom HTTPClient is not set properly.")
	}

	// Set timeout for custom http client
	if client.httpClient.GetClient().client.Timeout != customHTTPClientTimeout {
		t.Errorf("Custom HTTPClient timeout is not set properly.")
	}

	// Set custom timeout for custom http client
	client.SetTimeout(customTimeout)
	if client.httpClient.GetClient().client.Timeout != customTimeout {
		t.Errorf("HTTPClient timeout is not set properly.")
	}
}

// Synthetic Personal Access Token: pat-<24 characters>-<32 characters>
var (
	testPATKey    = "pat-" + strings.Repeat("a", 24)
	testPATSecret = strings.Repeat("b", 32)
	testPAT       = testPATKey + "-" + testPATSecret
)

// Test the Authorization header sent by every request path
func TestAuthorizationHeader(t *testing.T) {
	t.Parallel()

	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"data": {}}`)
	}))
	defer srv.Close()

	tests := []struct {
		apiKey, accessToken, want string
	}{
		{"", testPAT, "token " + testPAT},
		{"api_key", testPAT, "token " + testPAT},
		{testPATKey, testPATSecret, "token " + testPATKey + ":" + testPATSecret},
		{"api_key", "access_token", "token api_key:access_token"},
		{"", "access_token", ""},
	}
	for _, tt := range tests {
		client := New(tt.apiKey)
		client.SetBaseURI(srv.URL)
		client.SetAccessToken(tt.accessToken)

		requests := map[string]func() error{
			"doEnvelope": func() error { return client.doEnvelope(http.MethodGet, "/", nil, nil, nil) },
			"do":         func() error { _, err := client.do(http.MethodGet, "/", nil, nil); return err },
			"doRaw":      func() error { _, err := client.doRaw(http.MethodPost, "/", nil, nil); return err },
		}
		for name, request := range requests {
			got = "not called"
			if err := request(); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if got != tt.want {
				t.Errorf("%s with apiKey=%q, accessToken=%q: got %q, want %q", name, tt.apiKey, tt.accessToken, got, tt.want)
			}
		}
	}
}

// Test that the holdings authorisation URL has the api_key of the credentials in use
func TestHoldingsAuthRedirectURL(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"data": {"request_id": "req"}}`)
	}))
	defer srv.Close()

	for _, tt := range [][3]string{
		{"", testPAT, testPATKey},
		{"api_key", testPAT, testPATKey},
		{"api_key", "access_token", "api_key"},
	} {
		client := New(tt[0])
		client.SetBaseURI(srv.URL)
		client.SetAccessToken(tt[1])

		resp, err := client.InitiateHoldingsAuth(HoldingAuthParams{})
		if err != nil {
			t.Fatal(err)
		}
		if want := genHolAuthURL(tt[2], "req"); resp.RedirectURL != want {
			t.Errorf("got %q, want %q", resp.RedirectURL, want)
		}
	}
}

// Test that the holdings authorisation URL ignores a token that is set during the request
func TestHoldingsAuthTokenChange(t *testing.T) {
	t.Parallel()

	client := New("api_key")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		client.SetAccessToken("access_token")
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"data": {"request_id": "req"}}`)
	}))
	defer srv.Close()
	client.SetBaseURI(srv.URL)
	client.SetAccessToken(testPAT)

	resp, err := client.InitiateHoldingsAuth(HoldingAuthParams{})
	if err != nil {
		t.Fatal(err)
	}
	if want := "https://kite.zerodha.com/connect/portfolio/authorise/holdings/" + testPATKey + "/req"; resp.RedirectURL != want {
		t.Errorf("got %q, want %q", resp.RedirectURL, want)
	}
}

// Test that the header and login check follow the current access token
func TestSwitchBetweenPATAndAccessToken(t *testing.T) {
	t.Parallel()

	client := New("api_key")
	for _, tt := range []struct {
		accessToken, header string
		loginAllowed        bool
	}{
		{"access_token", "token api_key:access_token", true},
		{testPAT, "token " + testPAT, false},
		{"access_token", "token api_key:access_token", true},
		{testPAT, "token " + testPAT, false},
		{"", "", true},
	} {
		client.SetAccessToken(tt.accessToken)
		headers := http.Header{}
		client.addAuthHeader(headers)
		if got := headers.Get("Authorization"); got != tt.header {
			t.Errorf("got %q, want %q", got, tt.header)
		}
		if err := client.requireConnectApp(); (err == nil) != tt.loginAllowed {
			t.Errorf("login check with %q: got error %v", tt.accessToken, err)
		}
	}
}

// Test that login methods fail without a request, unless the client has a regular api_key
func TestLoginMethodsNeedConnectApp(t *testing.T) {
	t.Parallel()

	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"data": {}}`)
	}))
	defer srv.Close()

	tests := []struct {
		apiKey, accessToken string
		allowed             bool
	}{
		{"", testPAT, false},
		{"api_key", testPAT, false},
		{testPATKey, testPATSecret, false},
		{"", "", false},
		{"api_key", "", true},
		{"api_key", "access_token", true},
	}
	for _, tt := range tests {
		client := New(tt.apiKey)
		client.SetBaseURI(srv.URL)
		client.SetAccessToken(tt.accessToken)

		methods := map[string]func() error{
			"GenerateSession":        func() error { _, err := client.GenerateSession("request_token", "secret"); return err },
			"RenewAccessToken":       func() error { _, err := client.RenewAccessToken("refresh_token", "secret"); return err },
			"InvalidateAccessToken":  func() error { _, err := client.InvalidateAccessToken(); return err },
			"InvalidateRefreshToken": func() error { _, err := client.InvalidateRefreshToken("refresh_token"); return err },
		}
		for name, method := range methods {
			requests = 0
			err := method()
			if tt.allowed {
				if err != nil || requests != 1 {
					t.Errorf("%s with %+v: got error %v and %d requests", name, tt, err, requests)
				}
				continue
			}
			if e, ok := err.(Error); !ok || e.ErrorType != InputError || requests != 0 {
				t.Errorf("%s with %+v: got error %v and %d requests", name, tt, err, requests)
			}
		}
	}
}

// Following boiler plate is used to implement setup/teardown using Go subtests feature
const mockBaseDir = "./mock_responses"

// mockRoute defines a mock HTTP endpoint with its method, URL pattern, and response file.
type mockRoute struct {
	method   string
	route    string
	filePath string
}

var mockRoutes = []mockRoute{
	// GET endpoints
	{http.MethodGet, URIUserProfile, "profile.json"},
	{http.MethodGet, URIFullUserProfile, "full_profile.json"},
	{http.MethodGet, URIUserMargins, "margins.json"},
	{http.MethodGet, URIUserMarginsSegment, "margins_equity.json"},
	{http.MethodGet, URIGetOrders, "orders.json"},
	{http.MethodGet, URIGetTrades, "trades.json"},
	{http.MethodGet, URIGetOrderHistory, "order_info.json"},
	{http.MethodGet, URIGetOrderTrades, "order_trades.json"},
	{http.MethodGet, URIGetPositions, "positions.json"},
	{http.MethodGet, URIGetHoldings, "holdings.json"},
	{http.MethodGet, URIGetHoldingsSummary, "holdings_summary.json"},
	{http.MethodGet, URIGetHoldingsCompact, "holdings_compact.json"},
	{http.MethodGet, URIGetMFOrders, "mf_orders.json"},
	{http.MethodGet, URIGetMFOrderInfo, "mf_orders_info.json"},
	{http.MethodGet, URIGetMFSIPs, "mf_sips.json"},
	{http.MethodGet, URIGetMFSIPInfo, "mf_sip_info.json"},
	{http.MethodGet, URIGetMFHoldings, "mf_holdings.json"},
	{http.MethodGet, fmt.Sprintf(URIGetGTT, 123), "gtt_get_order.json"},
	{http.MethodGet, URIGetGTTs, "gtt_get_orders.json"},
	{http.MethodGet, URIGetInstruments, "instruments_all.csv"},
	{http.MethodGet, URIGetMFInstruments, "mf_instruments.csv"},
	{http.MethodGet, uriGetInstrumentsExchangeTest, "instruments_nse.csv"},
	{http.MethodGet, uriGetHistoricalTest, "historical_minute.json"},
	{http.MethodGet, uriGetHistoricalWithOITest, "historical_oi.json"},
	{http.MethodGet, URIGetTriggerRange, "trigger_range.json"},
	{http.MethodGet, URIGetQuote, "quote.json"},
	{http.MethodGet, URIGetLTP, "ltp.json"},
	{http.MethodGet, URIGetOHLC, "ohlc.json"},
	{http.MethodGet, URIAuctionInstruments, "auctions_list.json"},

	// PUT endpoints
	{http.MethodPut, URIModifyMFSIP, "mf_sip_info.json"},
	{http.MethodPut, URIModifyOrder, "order_modify.json"},
	{http.MethodPut, URIConvertPosition, "positions.json"},
	{http.MethodPut, fmt.Sprintf(URIModifyGTT, 123), "gtt_modify_order.json"},

	// POST endpoints
	{http.MethodPost, URIUserSession, "generate_session.json"},
	{http.MethodPost, URIUserSessionRenew, "generate_session.json"},
	{http.MethodPost, URIPlaceOrder, "order_response.json"},
	{http.MethodPost, fmt.Sprintf(URIPlaceOrder, "iceberg"), "order_response.json"},
	{http.MethodPost, fmt.Sprintf(URIPlaceOrder, "co"), "order_response.json"},
	{http.MethodPost, fmt.Sprintf(URIPlaceOrder, "auction"), "order_response.json"},
	{http.MethodPost, fmt.Sprintf(URIPlaceOrder, "autoslice"), "autoslice_response.json"},
	{http.MethodPost, URIPlaceMFOrder, "order_response.json"},
	{http.MethodPost, URIPlaceMFSIP, "mf_sip_place.json"},
	{http.MethodPost, URIPlaceGTT, "gtt_place_order.json"},
	{http.MethodPost, URIOrderMargins, "order_margins.json"},
	{http.MethodPost, URIBasketMargins, "basket_margins.json"},
	{http.MethodPost, URIInitHoldingsAuth, "holdings_auth.json"},
	{http.MethodPost, URIOrderCharges, "virtual_contract_note.json"},

	// DELETE endpoints
	{http.MethodDelete, URICancelOrder, "order_response.json"},
	{http.MethodDelete, URICancelMFSIP, "mf_sip_cancel.json"},
	{http.MethodDelete, fmt.Sprintf(URIDeleteGTT, 123), "gtt_modify_order.json"},
	{http.MethodDelete, URIUserSessionInvalidate, "session_logout.json"},

	// Alerts API
	{http.MethodPost, URIAlerts, "alerts_create.json"},
	{http.MethodGet, URIAlerts, "alerts_get.json"},
	{http.MethodGet, fmt.Sprintf(URIAlert, testUUID), "alerts_get_one.json"},
	{http.MethodPut, fmt.Sprintf(URIAlert, testUUID), "alerts_modify.json"},
	{http.MethodDelete, URIAlerts, "alerts_delete.json"},
	{http.MethodGet, fmt.Sprintf(URIAlertHistory, testUUID), "alerts_history.json"},
}

// Test only function prefix with this
const suiteTestMethodPrefix = "Test"

// TestSuite is an interface where you define suite and test case preparation and tear down logic.
type TestSuite struct {
	KiteConnect *Client
}

// SetupAPITestSuit sets up the mock HTTP environment for the test suite.
func (ts *TestSuite) SetupAPITestSuit(t *testing.T) {
	ts.KiteConnect = New("test_api_key")
	httpmock.ActivateNonDefault(ts.KiteConnect.httpClient.GetClient().client)

	// Compile the regex once for replacing URL variables.
	re := regexp.MustCompile("%s")

	for _, r := range mockRoutes {
		base, err := url.Parse(ts.KiteConnect.baseURI)
		if err != nil {
			t.Fatalf("Failed to parse base URI: %v", err)
		}

		// Replace all url variables with string "test"
		formattedRoute := re.ReplaceAllString(r.route, "test")
		base.Path = path.Join(base.Path, formattedRoute)

		httpmock.RegisterResponder(r.method, base.String(),
			httpmock.NewBytesResponder(200, httpmock.File(path.Join(mockBaseDir, r.filePath)).Bytes()))
	}

	// Catch any unregistered routes immediately instead of silently failing.
	httpmock.RegisterNoResponder(httpmock.NewNotFoundResponder(t.Fatal))
}

// TearDownAPITestSuit cleans up the mock HTTP environment.
func (ts *TestSuite) TearDownAPITestSuit() {
	httpmock.DeactivateAndReset()
}

/*
RunAPITests sets up the suite, runs its test cases and tears it down:
 1. Calls SetupAPITestSuit
 2. Seeks for any methods that have "Test" prefix, for each of them it
    runs the test method as a subtest
 3. Calls TearDownAPITestSuit via t.Cleanup
*/
func RunAPITests(t *testing.T, ts *TestSuite) {
	ts.SetupAPITestSuit(t)
	t.Cleanup(ts.TearDownAPITestSuit)

	suiteType := reflect.TypeOf(ts)
	for i := 0; i < suiteType.NumMethod(); i++ {
		m := suiteType.Method(i)
		if strings.HasPrefix(m.Name, suiteTestMethodPrefix) {
			t.Run(m.Name, func(t *testing.T) {
				in := []reflect.Value{reflect.ValueOf(ts), reflect.ValueOf(t)}
				m.Func.Call(in)
			})
		}
	}
}

func TestAPIMethods(t *testing.T) {
	s := &TestSuite{}
	RunAPITests(t, s)
}
