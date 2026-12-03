package apiserver

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// stripHeaders is the list of caller credential headers that must never
// reach an agent pod through the terminal or browser proxies.
//
// This is the fixed list; additional headers from the configured proxy
// authenticator are appended at runtime via stripExtraHeaders.
var stripHeaders = []string{
	"cookie",
	"authorization",
	"proxy-authorization",
	"x-forwarded-user",
	"x-forwarded-email",
	"x-forwarded-groups",
	"x-forwarded-preferred-username",
	"x-forwarded-access-token",
	"remote-user",
	"remote-email",
	"remote-groups",
	"remote-name",
	"cf-access-jwt-assertion",
	"cf-access-authenticated-user-email",
	"x-pomerium-jwt-assertion",
	"x-agenthive-proxy-auth",
}

// stripPrefixes are header name prefixes (lowercase) that indicate
// caller credentials and must be stripped.
var stripPrefixes = []string{
	"x-auth-request-",
	"tailscale-user-",
}

// stripExtraHeaders are additional headers from the configured proxy
// authenticator (e.g. auth.proxy.jwt.header, auth.proxy.sharedSecret headers)
// that must be stripped from forwarded requests. Set at startup.
var stripExtraHeaders []string

// SetStripExtraHeaders sets the additional headers to strip from forwarded
// requests, based on the configured proxy authenticator.
func SetStripExtraHeaders(headers []string) {
	stripExtraHeaders = headers
}

// stripCallerCredentials removes caller-sent credential, identity, and
// session headers from h so they never leak to an upstream agent pod.
// Call this after the reverse proxy's baseDirector has cloned the
// request headers, and before injecting upstream auth.
//
// X-Forwarded-For is intentionally NOT stripped (standard proxy
// behavior, carries client IP). Forwarded, X-Forwarded-Host and
// X-Forwarded-Proto are not credentials and are also left alone.
func stripCallerCredentials(h http.Header) {
	for _, name := range stripHeaders {
		h.Del(name)
	}
	for _, name := range stripExtraHeaders {
		h.Del(name)
	}
	for key := range h {
		lower := strings.ToLower(key)
		for _, prefix := range stripPrefixes {
			if strings.HasPrefix(lower, prefix) {
				h.Del(key)
				break
			}
		}
	}
}

// Embedded injected scripts for sandboxed proxy iframes.

//go:embed ttyd_hook.html
var ttydHookScript string

//go:embed novnc_shim.html
var novncShimScript string

// proxyCSPHeader is the Content-Security-Policy header applied to every
// proxied response from the terminal and browser proxies. The sandbox
// directive gives the iframe an opaque origin (window.origin === null),
// preventing it from accessing the parent or making authenticated requests
// to AgentHive's API. frame-ancestors 'self' ensures only AgentHive can
// frame the page.
const proxyCSPHeader = "sandbox allow-scripts; frame-ancestors 'self'"

// stripUpstreamSecurityHeaders removes security-related headers that the
// upstream (ttyd, noVNC/nginx) may have set, so AgentHive's own headers
// take full effect.
func stripUpstreamSecurityHeaders(h http.Header) {
	h.Del("Content-Security-Policy")
	h.Del("Content-Security-Policy-Report-Only")
	h.Del("X-Frame-Options")
	h.Del("Access-Control-Allow-Origin")
	h.Del("Access-Control-Allow-Headers")
	h.Del("Cross-Origin-Resource-Policy")
	h.Del("Referrer-Policy")
	h.Del("Set-Cookie")
}

// setProxyResponseHeaders sets the security and CORS headers on every
// proxied response from the terminal and browser proxies.
func setProxyResponseHeaders(h http.Header) {
	stripUpstreamSecurityHeaders(h)
	h.Set("Content-Security-Policy", proxyCSPHeader)
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Referrer-Policy", "no-referrer")
}

// isHTMLPage reports whether the response is a 200 OK with text/html content.
func isHTMLPage(resp *http.Response) bool {
	return resp.StatusCode == http.StatusOK &&
		strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html")
}

// decompressGzipBody decompresses a gzip-encoded response body in place.
// Returns the decompressed body and whether the response was gzip-encoded.
// If the response uses an encoding we can't decode (e.g. br), it returns
// (nil, false, ErrUnsupportedEncoding) so the caller knows to skip injection.
var errUnsupportedEncoding = fmt.Errorf("unsupported content encoding")

func decompressGzipBody(resp *http.Response) ([]byte, bool, error) {
	encoding := resp.Header.Get("Content-Encoding")
	if encoding == "" {
		return nil, false, nil
	}
	if encoding != "gzip" {
		// Can't decode this encoding (e.g. br) — skip injection.
		return nil, false, errUnsupportedEncoding
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, true, err
	}
	resp.Body.Close()
	gr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, true, err
	}
	decompressed, err := io.ReadAll(gr)
	gr.Close()
	if err != nil {
		return nil, true, err
	}
	return decompressed, true, nil
}

// injectIntoHTML injects the given script into the HTML body.
// For ttyd: appends before </body>. The window.open shim must also be
// injected before ttyd's first <script> so that ttyd's bundled WebLinksAddon
// picks it up at initialisation time (it calls window.open on click).
// For noVNC: inserts before the first <script type="module">.
func injectIntoHTML(html []byte, script string, injectBeforeModule bool) []byte {
	scriptStr := string(script)
	if injectBeforeModule {
		// noVNC: inject before first <script type="module">
		idx := strings.Index(string(html), "<script type=\"module\"")
		if idx >= 0 {
			return append(append([]byte{}, html[:idx]...), append([]byte(scriptStr), html[idx:]...)...)
		}
		// Fallback: inject before </head>
		idx = strings.LastIndex(string(html), "</head>")
		if idx >= 0 {
			return append(append([]byte{}, html[:idx]...), append([]byte(scriptStr), html[idx:]...)...)
		}
	} else {
		// ttyd: inject before </body>
		idx := strings.LastIndex(string(html), "</body>")
		if idx >= 0 {
			html = append(append([]byte{}, html[:idx]...), append([]byte(scriptStr), html[idx:]...)...)
		}
		// Also inject the window.open shim before ttyd's first <script>
		// so the bundled WebLinksAddon sees it at init time.
		scriptIdx := strings.Index(string(html), "<script")
		if scriptIdx >= 0 {
			html = append(append([]byte{}, html[:scriptIdx]...), append([]byte(scriptStr), html[scriptIdx:]...)...)
		}
	}
	// Fallback: append at end
	return append(html, []byte(scriptStr)...)
}

// modifyProxyResponse handles the ModifyResponse callback for both proxies:
// decompresses gzip if needed, injects the appropriate script into HTML
// pages, sets CSP/CORS headers, and fixes Content-Length. For encodings
// we can't decode (e.g. br), it passes the body through unmodified.
func modifyProxyResponse(resp *http.Response, script string, injectBeforeModule bool) error {
	setProxyResponseHeaders(resp.Header)

	if !isHTMLPage(resp) {
		return nil
	}

	body, wasGzip, err := decompressGzipBody(resp)
	if errors.Is(err, errUnsupportedEncoding) {
		// Can't decode this encoding — pass through unchanged.
		return nil
	}
	if err != nil {
		return err
	}

	if wasGzip {
		resp.Header.Del("Content-Encoding")
	}

	// If body was not gzip, we need to read it (resp.Body is still open).
	if !wasGzip {
		body, err = io.ReadAll(resp.Body)
		if err != nil {
			return err
		}
		resp.Body.Close()
	}

	modified := injectIntoHTML(body, script, injectBeforeModule)
	resp.Body = io.NopCloser(bytes.NewReader(modified))
	resp.ContentLength = int64(len(modified))
	resp.Header.Set("Content-Length", strconv.Itoa(len(modified)))

	return nil
}
