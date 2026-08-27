// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// TestServiceURLAcceptsSchemelessAddress is the regression test for the incident:
// a downstream address configured as bare host:port was handed to net/http,
// which read the host as the URL scheme and failed every request with
// `unsupported protocol scheme` before opening a socket.
func TestServiceURLAcceptsSchemelessAddress(t *testing.T) {
	for _, tt := range []struct {
		name     string
		addr     string
		segments []string
		want     string
	}{
		{
			name:     "bare host port defaults to http",
			addr:     "packaging:8080",
			segments: []string{"OLJCESPC7Z"},
			want:     "http://packaging:8080/OLJCESPC7Z",
		},
		{
			name:     "explicit http scheme is preserved",
			addr:     "http://packaging:8080",
			segments: []string{"OLJCESPC7Z"},
			want:     "http://packaging:8080/OLJCESPC7Z",
		},
		{
			name:     "explicit https scheme is not downgraded",
			addr:     "https://packaging.example.com",
			segments: []string{"OLJCESPC7Z"},
			want:     "https://packaging.example.com/OLJCESPC7Z",
		},
		{
			name:     "base path is kept",
			addr:     "packaging:8080/api/v1",
			segments: []string{"OLJCESPC7Z"},
			want:     "http://packaging:8080/api/v1/OLJCESPC7Z",
		},
		{
			name:     "trailing slash does not double up",
			addr:     "http://packaging:8080/",
			segments: []string{"OLJCESPC7Z"},
			want:     "http://packaging:8080/OLJCESPC7Z",
		},
		{
			name:     "surrounding whitespace is tolerated",
			addr:     "  packaging:8080  ",
			segments: []string{"OLJCESPC7Z"},
			want:     "http://packaging:8080/OLJCESPC7Z",
		},
		{
			name: "no segments yields the base address",
			addr: "shoppingassistantservice:80",
			want: "http://shoppingassistantservice:80",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := serviceURL(tt.addr, tt.segments...)
			if err != nil {
				t.Fatalf("serviceURL(%q, %q) returned error: %v", tt.addr, tt.segments, err)
			}
			if got != tt.want {
				t.Errorf("serviceURL(%q, %q) = %q, want %q", tt.addr, tt.segments, got, tt.want)
			}

			// The whole point is that net/http accepts the result.
			if _, err := http.NewRequest(http.MethodGet, got, nil); err != nil {
				t.Errorf("net/http rejected %q: %v", got, err)
			}
		})
	}
}

// TestServiceURLRejectsUnusableAddresses keeps a misconfiguration loud at the
// call site instead of letting it reach net/http as an opaque
// `unsupported protocol scheme` error on every single request.
func TestServiceURLRejectsUnusableAddresses(t *testing.T) {
	for _, tt := range []struct {
		name string
		addr string
	}{
		{name: "empty", addr: ""},
		{name: "whitespace only", addr: "   "},
		{name: "non http scheme", addr: "ftp://packaging:8080"},
		{name: "file scheme", addr: "file:///etc/passwd"},
		{name: "scheme with no host", addr: "http://"},
		// A control character in the address would end up in the outbound
		// request line. url.Parse must reject it rather than let it through.
		{name: "crlf in address", addr: "packaging:8080\r\nX-Injected: 1"},
		{name: "newline in address", addr: "packaging:8080\npoisoned"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got, err := serviceURL(tt.addr, "OLJCESPC7Z"); err == nil {
				t.Errorf("serviceURL(%q) = %q, want error", tt.addr, got)
			}
		})
	}
}

// TestServiceURLErrorsDoNotLeakCredentials guards the path from a bad address to
// the browser: chatBotHandler renders these errors onto the user-facing error
// page via renderHTTPError, so a password in the configured address must not
// survive into the message.
func TestServiceURLErrorsDoNotLeakCredentials(t *testing.T) {
	const secret = "sup3rs3cr3t"
	for _, tt := range []struct {
		name string
		addr string
	}{
		{name: "unsupported scheme", addr: "ftp://admin:" + secret + "@packaging:8080"},
		{name: "no host", addr: "http://admin:" + secret + "@"},
		{name: "unparseable", addr: "http://admin:" + secret + "@packaging:8080/\x7f\x00"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := serviceURL(tt.addr, "OLJCESPC7Z")
			if err == nil {
				t.Fatalf("serviceURL(%q) succeeded, want error", tt.addr)
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("error message leaked the password: %v", err)
			}
		})
	}
}

// TestRedactAddrMasksWholeUserinfo covers the cases url.URL.Redacted alone does
// not: it keeps the username, and it hands a schemeless "user:pass@host" back
// verbatim because that parses as an opaque URL with an empty Host.
func TestRedactAddrMasksWholeUserinfo(t *testing.T) {
	const secret = "sup3rs3cr3t"
	for _, tt := range []struct {
		name string
		addr string
	}{
		{name: "password in userinfo", addr: "http://admin:" + secret + "@packaging:8080/p"},
		{name: "token as username", addr: "http://" + secret + "@packaging:8080/p"},
		{name: "schemeless with credentials", addr: "admin:" + secret + "@packaging:8080"},
		{name: "unparseable with credentials", addr: "http://admin:" + secret + "@packaging:8080/\x7f\x00"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := redactAddr(tt.addr)
			if strings.Contains(got, secret) {
				t.Errorf("redactAddr(%q) = %q, still contains the secret", tt.addr, got)
			}
			if !strings.Contains(got, "packaging:8080") {
				t.Errorf("redactAddr(%q) = %q, dropped the host needed to diagnose the misconfiguration", tt.addr, got)
			}
		})
	}
}

// TestServiceURLRejectsDotSegments pins the guarantee serviceURL documents: a
// request-supplied segment stays one element under the configured base path.
// url.PathEscape leaves "." and ".." intact and JoinPath path.Cleans the result,
// so these have to be rejected rather than escaped.
func TestServiceURLRejectsDotSegments(t *testing.T) {
	const base = "packaging:8080/api/v1"
	for _, segment := range []string{"", ".", ".."} {
		t.Run("segment_"+segment, func(t *testing.T) {
			if got, err := serviceURL(base, segment); err == nil {
				t.Errorf("serviceURL(%q, %q) = %q, want error", base, segment, got)
			}
		})
	}

	// A traversal that is not a whole dot segment stays escaped and inert.
	got, err := serviceURL(base, "../..")
	if err != nil {
		t.Fatalf("serviceURL returned error: %v", err)
	}
	if want := "http://packaging:8080/api/v1/..%2F.."; got != want {
		t.Errorf("serviceURL(%q, %q) = %q, want %q", base, "../..", got, want)
	}
}

// TestServiceURLEscapesRequestSuppliedSegments covers the path segments that
// reach serviceURL from the request URL. An unescaped segment would let a caller
// append its own path, query or fragment to the outbound request.
func TestServiceURLEscapesRequestSuppliedSegments(t *testing.T) {
	for _, tt := range []struct {
		name    string
		segment string
	}{
		{name: "parent traversal", segment: "../../admin"},
		{name: "absolute path", segment: "/admin/secrets"},
		{name: "query injection", segment: "id?admin=true"},
		{name: "fragment injection", segment: "id#frag"},
		{name: "credential injection", segment: "id@evil.example.com"},
		{name: "encoded traversal", segment: "..%2Fadmin"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := serviceURL("packaging:8080/api", tt.segment)
			if err != nil {
				t.Fatalf("serviceURL returned error: %v", err)
			}

			u, err := url.Parse(got)
			if err != nil {
				t.Fatalf("serviceURL produced an unparseable URL %q: %v", got, err)
			}
			if u.Scheme != "http" || u.Host != "packaging:8080" {
				t.Errorf("segment %q retargeted the request to %s://%s", tt.segment, u.Scheme, u.Host)
			}
			if u.RawQuery != "" || u.Fragment != "" {
				t.Errorf("segment %q added query %q / fragment %q", tt.segment, u.RawQuery, u.Fragment)
			}

			// The segment must survive as exactly one path element under the
			// configured base path. "@" is left as-is on purpose: it is a legal
			// path character and cannot move the host, which the authority above
			// already pins.
			if !strings.HasPrefix(u.EscapedPath(), "/api/") {
				t.Fatalf("segment %q escaped the base path: %q", tt.segment, u.EscapedPath())
			}
			rest := strings.TrimPrefix(u.EscapedPath(), "/api/")
			for _, bad := range []string{"/", "?", "#"} {
				if strings.Contains(rest, bad) {
					t.Errorf("segment %q left an unescaped %q in %q", tt.segment, bad, got)
				}
			}
		})
	}
}

// TestHTTPGetPackagingInfoWithSchemelessURL exercises the real call path end to
// end. Before the fix this failed with
// `unsupported protocol scheme "127.0.0.1"`, because PACKAGING_SERVICE_URL was
// concatenated straight into http.Get.
func TestHTTPGetPackagingInfoWithSchemelessURL(t *testing.T) {
	var gotPath string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(PackagingInfo{Weight: 1.5, Width: 2, Height: 3, Depth: 4})
	}))
	defer ts.Close()

	schemeless := strings.TrimPrefix(ts.URL, "http://")
	if schemeless == ts.URL {
		t.Fatalf("expected httptest URL to start with http://, got %q", ts.URL)
	}

	original := packagingServiceUrl
	defer func() { packagingServiceUrl = original }()
	packagingServiceUrl = schemeless

	info, err := httpGetPackagingInfo("OLJCESPC7Z")
	if err != nil {
		t.Fatalf("httpGetPackagingInfo with address %q failed: %v", schemeless, err)
	}
	if info.Weight != 1.5 {
		t.Errorf("Weight = %v, want 1.5", info.Weight)
	}
	if gotPath != "/OLJCESPC7Z" {
		t.Errorf("server saw path %q, want %q", gotPath, "/OLJCESPC7Z")
	}
}

// TestHTTPGetPackagingInfoDoesNotRetargetOnHostileProductID makes sure a product
// id taken from the request path cannot redirect the outbound call.
func TestHTTPGetPackagingInfoDoesNotRetargetOnHostileProductID(t *testing.T) {
	var gotRequestURI, gotQuery string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotRequestURI = r.RequestURI
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(PackagingInfo{})
	}))
	defer ts.Close()

	original := packagingServiceUrl
	defer func() { packagingServiceUrl = original }()
	packagingServiceUrl = ts.URL + "/packaging"

	if _, err := httpGetPackagingInfo("../../admin?leak=1"); err != nil {
		t.Fatalf("httpGetPackagingInfo failed: %v", err)
	}
	// Asserted on the raw request line, not r.URL.Path: the server decodes
	// %2F back into "/", so only the wire form shows the id stayed one segment.
	if want := "/packaging/..%2F..%2Fadmin%3Fleak=1"; gotRequestURI != want {
		t.Errorf("server saw request URI %q, want %q", gotRequestURI, want)
	}
	if gotQuery != "" {
		t.Errorf("server saw query %q, want none", gotQuery)
	}
}
