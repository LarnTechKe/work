package webui

import (
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// maxBodyBytes bounds a request body. The largest legitimate one is a job's
// arguments, which Redis has to hold as well.
const maxBodyBytes = 1 << 20

// Server timeouts. The write timeout has to cover the slowest endpoint, which
// is namespace discovery scanning a large keyspace over a slow link.
const (
	readHeaderTimeout = 10 * time.Second
	readTimeout       = 30 * time.Second
	writeTimeout      = 2 * time.Minute
	idleTimeout       = 2 * time.Minute
	maxHeaderBytes    = 64 << 10
)

// contentSecurityPolicy fits the embedded UI: scripts, styles and fonts all
// come from this server, and the page has no inline script or style element.
// React sets element styles through the CSSOM, which style-src does not
// govern.
const contentSecurityPolicy = "default-src 'self'; " +
	"script-src 'self'; " +
	"style-src 'self'; " +
	"img-src 'self' data:; " +
	"font-src 'self'; " +
	"connect-src 'self'; " +
	"object-src 'none'; " +
	"base-uri 'self'; " +
	"form-action 'self'; " +
	"frame-ancestors 'none'"

// securityHeaders sets the response headers that stop the dashboard being
// framed, sniffed or made to load anything from elsewhere.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		next.ServeHTTP(w, r)
	})
}

// isReadMethod reports whether a request only reads. Everything else changes
// state and has to pass guardWrites.
func isReadMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead
}

// guardWrites rejects state-changing requests that another site could have
// made a signed-in browser send.
//
// The dashboard is usually protected by HTTP basic auth or a proxy session,
// which the browser attaches to any request to this origin, including one
// submitted by a form on a hostile page. Such a "simple" cross-site request
// cannot carry a custom header or a JSON content type without a CORS
// preflight, which this server never approves, so requiring both is what
// keeps it out. The Sec-Fetch-Site and Origin checks reject the same requests
// earlier and with a clearer reason in browsers that send those headers.
func guardWrites(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isReadMethod(r.Method) {
			next.ServeHTTP(w, r)
			return
		}
		if err := checkWrite(r); err != nil {
			renderStatus(w, http.StatusForbidden, err)
			return
		}
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		}
		next.ServeHTTP(w, r)
	})
}

func checkWrite(r *http.Request) error {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return errors.New("cross-site requests may not change anything: this request came from another site")
	}

	if origin := r.Header.Get("Origin"); origin != "" && !sameOrigin(r, origin) {
		return errors.New("cross-origin requests may not change anything: the Origin header does not match this server's host")
	}

	if r.Header.Get(headerWorkspace) == "" {
		return fmt.Errorf("requests that change anything must name their workspace in the %s header", headerWorkspace)
	}

	if hasBody(r) {
		mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mediaType != "application/json" {
			return errors.New("a request body must be sent with Content-Type: application/json")
		}
	}

	return nil
}

func hasBody(r *http.Request) bool {
	return r.ContentLength != 0 || len(r.TransferEncoding) > 0
}

// sameOrigin reports whether an Origin header names the host this request was
// addressed to. A reverse proxy that rewrites Host is expected to pass the
// original along as X-Forwarded-Host; a browser cannot set that header on a
// cross-site request without a preflight, so honouring it opens nothing.
func sameOrigin(r *http.Request, origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		// Includes the opaque "null" origin of sandboxed and file documents.
		return false
	}
	// Only a web page can be this server's own origin. The scheme is not
	// compared with the connection's: behind a TLS-terminating proxy the
	// page is https while this server sees http.
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	for _, forwarded := range r.Header.Values("X-Forwarded-Host") {
		for _, host := range strings.Split(forwarded, ",") {
			if strings.EqualFold(u.Host, strings.TrimSpace(host)) {
				return true
			}
		}
	}
	return false
}

// decodeJSON reads a JSON request body into dst, answering the request itself
// when the body is missing, malformed or too large. It reports whether the
// handler should carry on.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst interface{}) bool {
	err := json.NewDecoder(r.Body).Decode(dst)
	if err == nil {
		return true
	}

	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		renderStatus(w, http.StatusRequestEntityTooLarge,
			fmt.Errorf("the request body is larger than the %d KiB limit", maxBodyBytes>>10))
		return false
	}
	renderBadRequest(w, fmt.Errorf("the request is not valid JSON: %v", err))
	return false
}

// allowHosts refuses requests addressed to a host name that is not in the
// list. With an empty list every host is accepted.
//
// Both Host and any X-Forwarded-Host must be listed. Accepting a listed
// X-Forwarded-Host in place of an unlisted Host would undo the protection: a
// page reaching the server through DNS rebinding is same-origin with it and
// free to add that header.
func allowHosts(allowed []string, next http.Handler) http.Handler {
	if len(allowed) == 0 {
		return next
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hosts := []string{r.Host}
		for _, forwarded := range r.Header.Values("X-Forwarded-Host") {
			for _, host := range strings.Split(forwarded, ",") {
				hosts = append(hosts, strings.TrimSpace(host))
			}
		}
		for _, host := range hosts {
			if !hostAllowed(allowed, host) {
				renderStatus(w, http.StatusForbidden,
					errors.New("this server is not configured to answer for the host name in the request; add it to allowed_hosts"))
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// hostAllowed matches a Host header value against the allowed entries. An
// entry without a port matches the host on any port.
func hostAllowed(allowed []string, host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		return false
	}
	name := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		name = h
	}
	name = strings.Trim(name, "[]")

	for _, entry := range allowed {
		entry = strings.ToLower(strings.TrimSpace(entry))
		if entry == "" {
			continue
		}
		if entry == host || strings.Trim(entry, "[]") == name {
			return true
		}
	}
	return false
}
