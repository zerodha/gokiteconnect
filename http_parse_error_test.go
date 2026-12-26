package kiteconnect

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// serveBody starts a local server that answers every request with the given
// status code and body.
func serveBody(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// A success envelope whose login_time cannot be parsed must surface the
// underlying decoding error instead of a bare "Error parsing response."
// See https://github.com/zerodha/gokiteconnect/issues/121.
func TestGenerateSessionParseErrorKeepsCause(t *testing.T) {
	body := `{"status":"success","data":{"user_id":"AB1234","access_token":"a","login_time":"NOT-A-TIMESTAMP"}}`
	srv := serveBody(t, http.StatusOK, body)

	c := New("k")
	c.SetBaseURI(srv.URL)

	_, err := c.GenerateSession("req", "secret")
	if err == nil {
		t.Fatal("expected a parse error, got nil")
	}

	e, ok := err.(Error)
	if !ok {
		t.Fatalf("expected kiteconnect.Error, got %T", err)
	}
	if e.ErrorType != DataError {
		t.Errorf("ErrorType = %q, want %q", e.ErrorType, DataError)
	}
	if !strings.HasPrefix(e.Message, "Error parsing response") {
		t.Errorf("Message = %q, want it to start with %q", e.Message, "Error parsing response")
	}
	if !strings.Contains(e.Message, "unknown time format") {
		t.Errorf("Message = %q, want it to include the underlying cause %q", e.Message, "unknown time format")
	}
}

// Malformed JSON in a success response should report the JSON syntax error.
func TestEnvelopeMalformedJSONKeepsCause(t *testing.T) {
	srv := serveBody(t, http.StatusOK, `{"status":"success","data":{`)

	c := New("k")
	c.SetBaseURI(srv.URL)

	_, err := c.GetUserProfile()
	if err == nil {
		t.Fatal("expected a parse error, got nil")
	}
	if !strings.Contains(err.Error(), "unexpected end of JSON input") {
		t.Errorf("error = %q, want it to include the JSON syntax error", err.Error())
	}
}

// An HTTP error response whose body is not a valid error envelope should also
// report why decoding failed.
func TestErrorEnvelopeMalformedJSONKeepsCause(t *testing.T) {
	err := readEnvelope(HTTPResponse{
		Body:     []byte("<html>bad gateway</html>"),
		Response: &http.Response{StatusCode: http.StatusBadGateway},
	}, nil)
	if err == nil {
		t.Fatal("expected a parse error, got nil")
	}
	e, ok := err.(Error)
	if !ok {
		t.Fatalf("expected kiteconnect.Error, got %T", err)
	}
	if e.ErrorType != DataError {
		t.Errorf("ErrorType = %q, want %q", e.ErrorType, DataError)
	}
	if e.Message == "Error parsing response." || !strings.HasPrefix(e.Message, "Error parsing response: ") {
		t.Errorf("Message = %q, want the underlying decoding error appended", e.Message)
	}
}

// DoJSON should include the decoding error in the returned error as well.
func TestDoJSONParseErrorKeepsCause(t *testing.T) {
	srv := serveBody(t, http.StatusOK, "not json")

	h := NewHTTPClient(nil, nil, false)
	var out map[string]interface{}
	_, err := h.DoJSON(http.MethodGet, srv.URL, nil, nil, &out)
	if err == nil {
		t.Fatal("expected a parse error, got nil")
	}
	if !strings.HasPrefix(err.Error(), "Error parsing response: ") {
		t.Errorf("error = %q, want the underlying decoding error appended", err.Error())
	}
}

// Well-formed error envelopes must still be decoded into the server's error.
func TestErrorEnvelopeStillDecoded(t *testing.T) {
	srv := serveBody(t, http.StatusForbidden, `{"status":"error","message":"Invalid session","error_type":"TokenException"}`)

	c := New("k")
	c.SetBaseURI(srv.URL)

	_, err := c.GetUserProfile()
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
	e, ok := err.(Error)
	if !ok {
		t.Fatalf("expected kiteconnect.Error, got %T", err)
	}
	if e.ErrorType != TokenError || e.Message != "Invalid session" {
		t.Errorf("got %q / %q, want %q / %q", e.ErrorType, e.Message, TokenError, "Invalid session")
	}
}
