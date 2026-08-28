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
	"fmt"
	"net/url"
	"strings"
)

// serviceBaseURL turns an operator-supplied downstream service address into an
// absolute http/https URL.
//
// Every other service address in this deployment is configured as a bare
// host:port (SHIPPING_SERVICE_ADDR="shippingservice:50051",
// SHOPPING_ASSISTANT_SERVICE_ADDR="shoppingassistantservice:80"), so that is the
// shape operators reach for. net/http rejects it: url.Parse reads
// "packaging:8080/ID" as scheme "packaging", and the request fails with
// `unsupported protocol scheme` before a socket is opened. Nothing retries and
// nothing partially succeeds, so the failure rate for the dependency is 100%
// rather than intermittent.
//
// An address that already carries a scheme is left alone, so prepending
// "http://" unconditionally is not an option either -- that yields
// "http://https://host".
func serviceBaseURL(addr string) (*url.URL, error) {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return nil, fmt.Errorf("service address is empty")
	}

	if !strings.Contains(addr, "://") {
		addr = "http://" + addr
	}

	u, err := url.Parse(addr)
	if err != nil {
		// url.Parse returns a *url.Error whose message embeds the raw address, so
		// wrapping it verbatim would reintroduce the password that redactAddr just
		// removed. Keep only the reason.
		if uerr, ok := err.(*url.Error); ok {
			err = uerr.Err
		}
		return nil, fmt.Errorf("invalid service address %q: %w", redactAddr(addr), err)
	}
	switch u.Scheme {
	case "http", "https":
	default:
		return nil, fmt.Errorf("invalid service address %q: unsupported protocol scheme %q", redactURL(u), u.Scheme)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("invalid service address %q: no host", redactURL(u))
	}
	return u, nil
}

// redactURL renders a parsed address with the whole userinfo component replaced.
//
// url.URL.Redacted only masks the password, but plenty of schemes carry the
// secret as the username (a bare token in userinfo), so the username is masked
// too.
func redactURL(u *url.URL) string {
	if u.User == nil {
		return u.String()
	}
	redacted := *u
	redacted.User = url.User("xxxxx")
	return redacted.String()
}

// redactAddr renders an address for an error message with any password removed.
//
// These errors travel further than the pod log: chatBotHandler hands them to
// renderHTTPError, which writes %+v of the error onto the error page served to
// the browser. An address configured with credentials would otherwise be
// published to every client that trips the misconfiguration.
func redactAddr(addr string) string {
	// The Host check rejects the opaque parse url.Parse produces for a schemeless
	// "user:pass@host" (Scheme "user", Opaque "pass@host"): that parse succeeds,
	// so without the check the credentials would be handed straight back.
	if u, err := url.Parse(addr); err == nil && u.Host != "" {
		return redactURL(u)
	}
	// url.Parse rejected the address, so fall back to a textual strip: drop
	// everything between the scheme and the last "@" of the authority.
	rest := addr
	prefix := ""
	if i := strings.Index(addr, "://"); i >= 0 {
		prefix, rest = addr[:i+3], addr[i+3:]
	}
	authority := rest
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		authority = rest[:i]
	}
	if i := strings.LastIndex(authority, "@"); i >= 0 {
		return prefix + "xxxxx@" + rest[i+1:]
	}
	return addr
}

// serviceURL appends pathSegments to the base address from serviceBaseURL.
//
// Each segment is percent-encoded before being joined. Callers pass
// request-supplied values (product ids come from the URL path), and an
// unescaped segment would let a caller append its own path, query or fragment
// to the outbound request.
func serviceURL(addr string, pathSegments ...string) (string, error) {
	u, err := serviceBaseURL(addr)
	if err != nil {
		return "", err
	}
	for _, segment := range pathSegments {
		// url.PathEscape leaves "." and ".." alone (both are unreserved), and
		// JoinPath runs path.Clean over the joined result, so a segment that is
		// exactly a dot segment climbs out of the configured base path instead of
		// staying under it. Longer traversals like "../x" are already inert because
		// their separators get escaped.
		if segment == "" || segment == "." || segment == ".." {
			return "", fmt.Errorf("invalid path segment %q", segment)
		}
		u = u.JoinPath(url.PathEscape(segment))
	}
	return u.String(), nil
}
