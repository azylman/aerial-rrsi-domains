package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type legacyCase struct {
	name      string
	code      string
	targetURL string
	wantErr   bool
	f1        string
	f2        string
	f3        string
	f4        string
	f5        string
	f6        string
	f7        string
	f8        string
	f9        string
	f10       string
	f11       string
	f12       string
	setup     func(*testing.T)
}

func TestLegacyValidateAndHealth(t *testing.T) {
	cases := []legacyCase{
		{
			name:      "valid",
			code:      "docs",
			targetURL: "https://example.com/docs",
			setup:     func(*testing.T) {},
		},
		{
			name:      "invalid_url",
			code:      "bad",
			targetURL: "ftp://example.com",
			wantErr:   true,
			setup:     func(*testing.T) {},
		},
	}
	for _, tc := range cases {
		if tc.setup != nil {
			tc.setup(t)
		}
		err := validateLinkInput(tc.code, tc.targetURL)
		if (err != nil) != tc.wantErr {
			t.Fatalf("%s: unexpected err=%v", tc.name, err)
		}
	}

	srv := httptest.NewServer(newLegacyMux(nil))
	defer srv.Close()

	time.Sleep(5 * time.Millisecond)
	resp, err := http.Get(srv.URL + "/healthz")
	if err != nil {
		t.Fatalf("healthz: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("want 200, got %d", resp.StatusCode)
	}
}
