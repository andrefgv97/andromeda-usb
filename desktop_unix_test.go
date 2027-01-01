//go:build linux || darwin

package main

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestBrowserSession(t *testing.T) {
	a := testApp(t)
	s := startSession(a, "127.0.0.1:54321")
	entry := s.entry
	origin := "http://" + s.host
	get := func(path string) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		s.ServeHTTP(rr, httptest.NewRequest("GET", origin+path, nil))
		return rr
	}
	post := func(host, from, key, cmd string) int {
		rr := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "http://"+host+"/action", strings.NewReader(`{"cmd":"`+cmd+`"}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", from)
		r.Header.Set("X-Session", key)
		s.ServeHTTP(rr, r)
		if cmd == "state" && rr.Code == 200 && !strings.Contains(rr.Body.String(), `"arch":"x86_64"`) {
			t.Fatal(rr.Body)
		}
		return rr.Code
	}
	if get("/").Code != 404 || post(s.host, origin, s.key, "state") != 404 {
		t.Fatal("request before handoff")
	}
	rr := get(entry)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), "window.andromeda = async") || !strings.Contains(rr.Body.String(), "connect-src 'self'") || !strings.Contains(rr.Body.String(), s.key) || strings.Contains(rr.Body.String(), "@@TOKEN@@") {
		t.Fatal("incomplete embedded UI")
	}
	if get(entry).Code != 404 || post("example.org", origin, s.key, "state") != 404 || post(s.host, "https://example.org", s.key, "state") != 404 || post(s.host, origin, "", "state") != 404 {
		t.Fatal("session bypass")
	}
	if post(s.host, origin, s.key, "state") != 200 {
		t.Fatal("state rejected")
	}
	a.v.Phase = "verify"
	post(s.host, origin, s.key, "quit")
	if s.closed {
		t.Fatal("closed while writing")
	}
	a.v.Phase = "idle"
	if post(s.host, origin, s.key, "quit") != 200 || post(s.host, origin, s.key, "state") != 404 {
		t.Fatal("app session remains open")
	}
	select {
	case <-s.done:
	case <-time.After(time.Second):
		t.Fatal("no shutdown")
	}
}
