package components

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/go-kure/kure/pkg/stack"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/internal/addrcheck"
	"github.com/go-kure/launcher/pkg/oam"
)

// URL fetch limits. Vars (not consts) so tests can lower them.
var (
	maxManifestBytes int64 = 5 << 20 // 5 MiB
	maxRedirects           = 10
	fetchTimeout           = 30 * time.Second
)

// ErrDigestMismatch (fetched bytes with another digest) and ErrDigestMalformed
// (a digest of another form) are found with errors.Is on what FetchManifestURL
// returns and on what a manifests or crd component returns.
var (
	ErrDigestMismatch  = errors.New("content digest mismatch")
	ErrDigestMalformed = errors.New("must be sha256: followed by 64 lowercase hex digits")
)

// manifestSource is the shared core behind the `crd` and `manifests` OAM
// components: exactly one of inline/url (chart is recognized but not yet
// implemented), and with url an optional digest of the file. resolve()
// parses/fetches once and memoizes, handing back defensive copies so repeated
// Generate() calls and downstream mutators never corrupt the cache.
type manifestSource struct {
	inline string
	url    string
	digest string

	// allowedHosts is the policy registry allowlist, stored by the owning
	// config's ApplyPolicy so the URL resolver (and its redirect check) has
	// policy context at fetch time. Empty means unrestricted (no policy).
	allowedHosts []string

	// internalHosts is the policy's InternalSourcePolicy list, stored by the
	// owning config's ApplyPolicy: the hosts the fetch may reach although they
	// resolve to a non-public address. Empty means none, whatever the policy.
	internalHosts []string

	// content is the caller's source of bytes for the url, stored by the owning
	// config's ApplyPolicy from the policy's ContentSourcePolicy. Nil means
	// every url is fetched.
	content oam.ContentSource

	// cancellation is the context the owning config was given
	// (oam.CancellationBound); nil reads as context.Background.
	cancellation context.Context

	cached []client.Object // memoized resolve() result
}

// manifestSourceExclusive is the top-level group of the crd and manifests
// components: exactly one of inline and url, counted as parseManifestSource
// counts them (present and not null).
func manifestSourceExclusive() []oam.ExclusiveGroup {
	return []oam.ExclusiveGroup{{Keys: []string{"inline", "url"}, Required: true}}
}

// manifestURLSchema is the url of the crd and manifests components with its
// description: a digest makes it required, which is how the schema says that a
// digest goes with url alone.
func manifestURLSchema(description string) oam.PropertySchema {
	return oam.PropertySchema{Type: oam.PropertyTypeString, Description: description, RequiredWhen: &oam.RequiredWhen{Key: "digest"}}
}

// manifestDigestSchema is the digest of the crd and manifests components.
func manifestDigestSchema() oam.PropertySchema {
	return oam.PropertySchema{Type: oam.PropertyTypeString, Description: "SHA-256 of the file at url, as sha256: followed by 64 lowercase hex digits; a file with another digest is refused. Write it with url only, never with inline."}
}

// parseManifestSource reads a component's properties strictly: exactly one of
// inline/url must be set, and digest only with url; unknown keys and
// recognized-but-unsupported sources (chart, oci:// urls) get distinct errors.
func parseManifestSource(props map[string]any) (*manifestSource, error) {
	s := &manifestSource{}
	count := 0
	// Sorted for the same reason as stringMapStrict in common.go: four of the
	// arms below return an error naming k, so `{chart: ..., bogus: ...}` would
	// otherwise report "not yet supported" or "unknown property" at random.
	for _, k := range slices.Sorted(maps.Keys(props)) {
		v := props[k]
		if (k == "inline" || k == "url" || k == "digest") && isExplicitNull(v) {
			continue // an explicit null reads as omission
		}
		switch k {
		case "digest":
			str, ok := v.(string)
			if !ok {
				return nil, errors.Errorf("manifest source: property %q must be a string: a digest %w", k, ErrDigestMalformed)
			}
			if err := checkDigestForm(str); err != nil {
				return nil, err
			}
			s.digest = str
		case "inline":
			str, ok := v.(string)
			if !ok {
				return nil, errors.Errorf("manifest source: property %q must be a YAML string", k)
			}
			s.inline = str
			count++
		case "url":
			str, ok := v.(string)
			if !ok {
				return nil, errors.Errorf("manifest source: property %q must be a string", k)
			}
			if err := validateURLScheme(str); err != nil {
				return nil, err
			}
			s.url = str
			count++
		case "chart":
			return nil, errors.Errorf("manifest source: %q source is not yet supported (designed, not implemented)", k)
		default:
			return nil, errors.Errorf("manifest source: unknown property %q", k)
		}
	}
	if s.digest != "" && s.url == "" {
		return nil, errors.New("manifest source: digest is only valid with url")
	}
	if count != 1 {
		return nil, errors.Errorf("manifest source: exactly one of inline/url is required (got %d)", count)
	}
	return s, nil
}

// checkDigestForm refuses a digest that is not in the one form ociSHA256Digest
// takes.
func checkDigestForm(digest string) error {
	if !ociSHA256Digest(digest) {
		// The value is not shown: a url pasted there can carry a credential.
		return errors.Errorf("manifest source: digest %w", ErrDigestMalformed)
	}
	return nil
}

// contentDigest is the digest of data in the form the digest property takes.
func contentDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return digestPrefix + hex.EncodeToString(sum[:])
}

// validateURLScheme rejects non-http(s) schemes up front. oci:// gets a distinct
// "not yet supported" message. An unparsable URL is refused without the URL and
// without url.Parse's error, whose text repeats it, credential included.
func validateURLScheme(rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return errors.Errorf("manifest source: url is not a valid URL")
	}
	switch u.Scheme {
	case "http", "https":
		return nil
	case "oci":
		return errors.Errorf("manifest source: oci:// urls are not yet supported (designed, not implemented)")
	default:
		// The scheme is not quoted: it is authored text, so it can hold anything.
		return errors.New("manifest source: unsupported url scheme (only http/https)")
	}
}

func (s *manifestSource) setAllowedHosts(hosts []string) { s.allowedHosts = hosts }

func (s *manifestSource) setInternalHosts(hosts []string) { s.internalHosts = hosts }

func (s *manifestSource) setContentSource(src oam.ContentSource) { s.content = src }

// resolve parses inline YAML or fetches the URL (once, memoized) and returns
// defensive copies of the resulting objects.
func (s *manifestSource) resolve() ([]client.Object, error) {
	if s.cached == nil {
		var data []byte
		var err error
		switch {
		case s.inline != "":
			data = []byte(s.inline)
		case s.url != "":
			ctx := s.cancellation
			if ctx == nil {
				ctx = context.Background()
			}
			data, err = fetchURL(ctx, s.url, s.digest, s.allowedHosts, s.internalHosts, s.content)
			if err != nil {
				return nil, err
			}
		default:
			return nil, errors.Errorf("manifest source: no source configured")
		}
		// The decode template delivery gives a rendered chart: a workload or a
		// claim that sets a field its API type does not declare is refused, and
		// any other registered kind that does is emitted as written.
		objs, err := decodeManifestDocuments(data)
		if err != nil {
			return nil, errors.Errorf("manifest source: parse manifests: %w", err)
		}
		s.cached = objs
	}
	return copyObjects(s.cached), nil
}

func copyObjects(objs []client.Object) []client.Object {
	out := make([]client.Object, len(objs))
	for i, o := range objs {
		out[i] = o.DeepCopyObject().(client.Object)
	}
	return out
}

// parsesAsManifests reports whether data decodes as manifest documents, the
// test a stored copy of a url's body passes before it is served.
func parsesAsManifests(data []byte) bool {
	_, err := decodeManifestDocuments(data)
	return err == nil
}

// FetchManifestURL returns the file at the url of a manifests or crd component,
// fetched as the component fetches it, so that a caller can check its documents
// before the component is built. The bytes are returned as received and are not
// held to the policy's object checks. Fetched bytes are not parsed; a stored
// copy is served only if it parses as manifests.
//
// digest is what the file must hash to ("sha256:" and 64 lowercase hex digits),
// or "" for none. A digest of another form is ErrDigestMalformed, before any
// request. Fetched bytes with another digest are ErrDigestMismatch.
//
// policy says what the component's ApplyPolicy reads of it for a url: the
// allowed registries, the internal source hosts (oam.InternalSourcePolicy) and
// the content source (oam.ContentSourcePolicy). Nil means no allowlist, no
// internal host and no content source. The rest is as fetchURL says.
func FetchManifestURL(ctx context.Context, rawURL, digest string, policy oam.EnvironmentPolicy) ([]byte, error) {
	if digest != "" {
		if err := checkDigestForm(digest); err != nil {
			return nil, err
		}
	}
	var allowedHosts []string
	if policy != nil {
		allowedHosts = policy.AllowedRegistries()
	}
	return fetchURL(ctx, rawURL, digest, allowedHosts, oam.InternalSourceHostsOf(policy), oam.ContentSourceOf(policy))
}

// fetchURL is the one fetch of a url, for FetchManifestURL and the components,
// which pass what they read of the policy when it was applied. digest is ""
// or of the accepted form.
//
// The url's scheme and host pass the allowed registries first, then src, when
// there is one, is asked for a stored copy. A copy is served only if it is
// within the size cap, every host the caller recorded for it passes the allowed
// registries (a fetch checks every redirect hop, so a hit checks every recorded
// host), it has the digest, and it parses as manifests; anything else, a Lookup
// error included, is a miss and the url is fetched. After a fetch that
// succeeded, src is handed the body and every host the fetch went to. An error
// of src never fails the call or changes what it returns; a copy it serves is
// the caller's word for what the url holds. src is handed, and hands out, bytes
// of its own: neither side's writes reach the other. The url reaches src exactly
// as given. ctx stops the request (see getURL), and the context src is handed
// derives from it.
func fetchURL(ctx context.Context, rawURL, digest string, allowedHosts, internalHosts []string, src oam.ContentSource) ([]byte, error) {
	if err := checkURL(rawURL, allowedHosts); err != nil {
		return nil, err
	}
	key := oam.ContentKey{Kind: "url", URL: rawURL}
	if src != nil {
		lookup, cancel := context.WithTimeout(ctx, fetchTimeout)
		c, ok, err := src.Lookup(lookup, key)
		cancel()
		// The size is checked first, so that a copy over the cap is not copied.
		if err == nil && ok && int64(len(c.Data)) <= maxManifestBytes {
			c.Data = bytes.Clone(c.Data) // what is checked is what is returned
			if storedCopyUsable(c, allowedHosts, digest) {
				return c.Data, nil
			}
		}
	}
	body, hosts, err := getURL(ctx, rawURL, allowedHosts, internalHosts)
	if err != nil {
		return nil, err
	}
	if digest != "" {
		if got := contentDigest(body); got != digest {
			return nil, errors.Errorf("manifest source: fetch %q: %w: the file has %s, not %s", displayURL(rawURL), ErrDigestMismatch, got, digest)
		}
	}
	if src != nil {
		store, cancel := context.WithTimeout(ctx, fetchTimeout)
		_ = src.Store(store, key, oam.Content{Data: bytes.Clone(body), Hosts: hosts})
		cancel()
	}
	return body, nil
}

// storedCopyUsable reports whether a copy a source returned may be served in
// place of a fetch, once it is within the size cap: with at least one recorded
// host (a fetch here always records the first, so a copy with none was written
// by someone else), every recorded host allowed, with the digest where one is
// given, and a valid manifest.
func storedCopyUsable(c oam.Content, allowedHosts []string, digest string) bool {
	if len(c.Hosts) == 0 {
		return false
	}
	for _, host := range c.Hosts {
		if enforceAllowedURLHosts("https://"+host, allowedHosts) != nil {
			return false
		}
	}
	if digest != "" && contentDigest(c.Data) != digest {
		return false
	}
	return parsesAsManifests(c.Data)
}

// getURL retrieves raw manifest YAML over http(s), treating the URL as
// untrusted: scheme allowlist (initial + every redirect hop), host allowlist
// re-checked on each redirect, request timeout, non-2xx rejection, and a hard
// response-size cap. It also returns every host the request went to, the first
// and each redirect hop it followed, in order. Its errors name the URL only as
// displayURL renders it.
//
// The client refuses a connection to a non-public address (addrcheck), whatever
// allowedHosts holds: an empty list still allows every host name, and the
// address a name resolves to is checked apart from it. It is checked at dial
// time, so on the first request and on every redirect hop, and a host in
// internalHosts is reached whatever it resolves to. The first request and every
// redirect hop are also refused plain http://, unless the host is in
// internalHosts (addrcheck.CheckURL). A refusal is a RefusalRegistry policy
// refusal, as the redirect refusals are. When the request fails, a refusal the
// dial recorded is reported in place of the client's error, so a name with a
// refused address and an allowed one that never answers ends in the refusal and
// not in the client's timeout, when the dial has recorded its refusal by the
// cutoff. The cutoff is the read of that record once the request has failed, not
// the deadline: a dial the deadline left running can record a refusal after the
// deadline and before the read, and it is reported; a dial that has recorded none
// by then, because it has not reached the refused address or not yet stored the
// refusal, ends as the timeout. A refusal of a redirect hop takes precedence over
// a dial's, and a dial that recorded a refusal on one address can still be
// waiting on the other when the request ends.
//
// A done ctx ends the request. The error then matches ctx's own, unless a
// refusal was recorded, which is reported as it is.
func getURL(ctx context.Context, rawURL string, allowedHosts, internalHosts []string) ([]byte, []string, error) {
	shown := displayURL(rawURL)
	var hosts []string
	addHost := func(host string) {
		if host != "" && !slices.Contains(hosts, host) {
			hosts = append(hosts, host)
		}
	}
	if u, err := url.Parse(rawURL); err == nil {
		addHost(u.Host)
	}
	// redirectRefusal is this function's own refusal of a redirect hop, kept so
	// it can be reported in place of the client's error, which wraps it. It is
	// fixed text: the redirect target is the server's, and its scheme, host or
	// userinfo can carry anything, a reflected credential included.
	var redirectRefusal error
	// followed counts the redirects the client has followed, so a refused dial
	// is reported as the first request's or a hop's. CheckRedirect and the
	// failure read below run on the caller's goroutine.
	followed := 0
	transport, refused := addrcheck.Transport(internalHosts)
	httpClient := &http.Client{
		Timeout:   fetchTimeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			switch target := req.URL.String(); {
			case len(via) >= maxRedirects:
				redirectRefusal = errors.Errorf("too many redirects (>%d)", maxRedirects)
			case validateURLScheme(target) != nil:
				redirectRefusal = errors.New("redirect to a url that is not http(s) refused")
			case enforceAllowedURLHosts(target, allowedHosts) != nil:
				redirectRefusal = oam.NewPolicyRefusal(oam.RefusalRegistry, "redirect to a host not in allowed registries refused")
			case addrcheck.CheckURL(req.URL, internalHosts) != nil:
				redirectRefusal = redirectHopRefusal(addrcheck.CheckURL(req.URL, internalHosts))
			default:
				redirectRefusal = nil
				followed++
				addHost(req.URL.Host)
			}
			return redirectRefusal
		},
	}
	// The first request is held to the plain http:// refusal as each hop is, before
	// anything is sent.
	if u, err := url.Parse(rawURL); err == nil {
		if refused := addrcheck.CheckURL(u, internalHosts); refused != nil {
			return nil, nil, errors.Errorf("manifest source: fetch %q: %w", shown, plainHTTPRefusal(u.Host, refused))
		}
	}
	// The client's transport is this fetch's own and no later fetch reuses it,
	// so its idle connections close when this one is done.
	defer httpClient.CloseIdleConnections()
	var resp *http.Response
	// The request's own parse error would repeat the url, so it is reported as
	// Get's is: by newFetchError.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err == nil {
		resp, err = httpClient.Do(req)
	}
	if err != nil {
		if redirectRefusal != nil {
			return nil, nil, errors.Errorf("manifest source: fetch %q: %w", shown, redirectRefusal)
		}
		// A refused dial is read from the transport and not from err: when the
		// client's deadline ends the request first, err is the deadline's and the
		// dial's own error is dropped. The text of the refusal is not shown, only
		// the host and the class addrcheck named.
		if dialRefusal := refused(); dialRefusal != nil {
			return nil, nil, errors.Errorf("manifest source: fetch %q: %w", shown, addressRefusal(dialRefusal, followed))
		}
		if stopped := ctx.Err(); stopped != nil {
			return nil, nil, errors.Errorf("manifest source: fetch %q: %w", shown, stopped)
		}
		return nil, nil, newFetchError("manifest source: fetch "+strconv.Quote(shown), "request failed", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil, errors.Errorf("manifest source: fetch %q: unexpected status %d", shown, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxManifestBytes+1))
	if err != nil {
		if stopped := ctx.Err(); stopped != nil {
			return nil, nil, errors.Errorf("manifest source: read %q: %w", shown, stopped)
		}
		return nil, nil, newFetchError("manifest source: read "+strconv.Quote(shown), "response body could not be read", err)
	}
	if int64(len(body)) > maxManifestBytes {
		return nil, nil, errors.Errorf("manifest source: %q response exceeds max size %d bytes", shown, maxManifestBytes)
	}
	return body, hosts, nil
}

// redirectHopRefusal is the policy refusal of a redirect hop, whatever the reason
// addrcheck gives: fixed text and that reason, never the hop's host. The target
// of a redirect is the server's, and its host can carry anything the server was
// sent, a credential reflected into it included, as the older hop refusals say.
func redirectHopRefusal(reason error) error {
	return oam.NewPolicyRefusal(oam.RefusalRegistry, fmt.Sprintf("redirect to a host refused: %s", reason))
}

// addressRefusal turns a refused dial into the policy refusal getURL reports,
// from the host the dial was made to and the class addrcheck named, never from
// the url. followed is the number of redirects the client had followed when the
// dial was made: none means the first request, whose host is the author's own and
// is shown, through displayHost; a hop is redirectHopRefusal.
func addressRefusal(r *addrcheck.Refusal, followed int) error {
	if followed > 0 {
		return redirectHopRefusal(r.Cause)
	}
	return oam.NewPolicyRefusal(oam.RefusalRegistry, fmt.Sprintf("connection to host %s refused: %s", shownDialHost(r.Host), r.Cause))
}

// plainHTTPRefusal is the policy refusal of a plain http:// request of the first
// request: the host as the author's url names it, through displayHost, and
// addrcheck's reason, never the rest of the url. A hop is redirectHopRefusal.
func plainHTTPRefusal(hostPort string, reason error) error {
	return oam.NewPolicyRefusal(oam.RefusalRegistry, fmt.Sprintf("request to host %s refused: %s", shownHostPort(hostPort), reason))
}

// shownDialHost renders the host a dial was made to for a refusal: through
// displayHost, with an IPv6 literal, which the dial reports without brackets, put
// back in them, and "(not shown)" for a host that is not a plain host name or
// address.
func shownDialHost(host string) string {
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		host = "[" + host + "]"
	}
	if shown, _ := displayHost(host); shown != "" {
		return shown
	}
	return "(not shown)"
}

// displayURL renders a fetch URL for an error message from its scheme and host,
// port included, only. Every other part can carry a credential: the userinfo,
// user included, since url.URL.Redacted masks only the password and a token is
// as often written as the user (https://<token>@host); the path, where a
// capability URL puts its token (https://host/download/<token>/x.yaml); and the
// query, where a signed URL does. A URL with no host, such as the opaque
// https:user:token@host, which parses with everything after the scheme in
// Opaque, is not rendered at all. The host itself goes through displayHost,
// which drops an IPv6 zone.
func displayURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return "(url without a host)"
	}
	host, _ := displayHost(u.Host)
	if host == "" {
		return "(url whose host is not shown)"
	}
	return u.Scheme + "://" + host
}

// displayHost reduces a host, as urlHost or url.URL.Host returns it, to the part
// that is safe to print, or to "" when that part cannot be told apart from the
// rest. The userinfo runs to the last "@" and is dropped, unless "[", "]", "?"
// or "#", none of which a userinfo may hold, precedes that "@": the "@" may
// then sit inside IPv6 brackets or a query or fragment instead, so nothing is
// shown. A query or fragment urlHost keeps is dropped, and so is an
// IPv6 zone ("%" up to the last "]"), since net/url keeps arbitrary zone text
// in Host, "]" included. What is left is shown only when it is a plain host
// (plainHost); anything else, such as a "]" left from a userinfo inside the
// brackets or a port that is not numeric, is not shown at all. trimmed reports
// whether shown differs from host.
func displayHost(host string) (shown string, trimmed bool) {
	shown = host
	at := strings.LastIndex(shown, "@")
	if at >= 0 && strings.ContainsAny(shown[:at], "[]?#") {
		return "", true
	}
	if q := strings.IndexAny(shown, "?#"); q >= 0 {
		shown = shown[:q]
	}
	if at >= 0 {
		shown = shown[at+1:]
	}
	if i := strings.Index(shown, "%"); i >= 0 {
		rest := ""
		if j := strings.LastIndex(shown, "]"); j > i {
			rest = shown[j:]
		}
		shown = shown[:i] + rest
	}
	if !plainHost.MatchString(shown) {
		return "", host != ""
	}
	return shown, shown != host
}

// plainHost matches a host displayHost may print: a DNS name or IPv4 address,
// or a bracketed IPv6 address, with an optional numeric port.
var plainHost = regexp.MustCompile(`^(\[[0-9A-Fa-f:.]+\]|[A-Za-z0-9._-]+)(:[0-9]+)?$`)

// fetchError is a fetch or read failure whose text is fixed (see failureOf) and
// whose cause is only the class failureOf kept: context.DeadlineExceeded for a
// timeout, the system error of a failed network operation, or nothing. A caller
// can still tell a timeout or a refused connection from other failures with
// errors.Is and errors.As, and a caller that prints the chain finds only this
// error's own text and the class where there is one: the error behind it, which
// can quote the request url, a Location, a trailer or a certificate, is not kept
// (go-kure/launcher#1997). A url fetch's text names the url by scheme and host
// (displayURL); a chart fetch's names no url, only the sentence for the step that
// failed and the same class where there is one (chartFetchFailure). The class
// is "timed out" for a timeout, with no system error even where one sits behind
// it, and for another failed network operation the operation and its system
// error where it has one. A failed host lookup is "host lookup failed" with no
// cause, although it is a failed network operation too. A chart fetch has one
// class more, for a registry whose token service is refused (tokenRealmClass),
// with no cause. Its Error is that fixed text. Where neither names a class the
// text holds the fixed sentence alone:
// a url fetch's ends in its fallback sentence ("request failed", "response body
// could not be read"), after the scheme and host it names or one of
// displayURL's placeholders ("(url without a host)", "(url whose host is not
// shown)"), and a chart fetch's is its step sentence. It is never the text of
// the error it was made from.
type fetchError struct {
	msg   string
	cause error
}

func (e *fetchError) Error() string { return e.msg }
func (e *fetchError) Unwrap() error { return e.cause }

// newFetchError is the fetchError of err, as prefix and the text failureOf names
// for it, or fallback when it names none.
func newFetchError(prefix, fallback string, err error) *fetchError {
	text, kept := failureOf(err)
	return &fetchError{msg: prefix + ": " + orDefault(text, fallback), cause: kept}
}

// failureOf names why a request or a response read failed using fixed text
// only, or returns "" when it has none, and returns the cause a caller may keep
// matching on, or nil. An error's own text is never repeated: net/http's
// *url.Error names the request URL with only the password masked, a malformed
// redirect Location or response trailer is quoted whole, and a nested TLS error
// quotes the server's certificate, any of which can carry the URL's credential.
// Named are a timeout, a failed host lookup, and otherwise the failing network
// operation (dial, read, proxyconnect, …) with its system error (connection
// refused, …). Only a timeout and a system error are kept, as
// context.DeadlineExceeded and the syscall.Errno: neither holds a url or an
// address. A failed host lookup is named and keeps nothing, since its error holds
// the name.
func failureOf(err error) (text string, kept error) {
	var nerr net.Error
	if errors.As(err, &nerr) && nerr.Timeout() {
		return "timed out", context.DeadlineExceeded
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return "host lookup failed", nil
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		var errno syscall.Errno
		if errors.As(err, &errno) {
			return opErr.Op + " failed: " + errno.Error(), errno
		}
		return opErr.Op + " failed", nil
	}
	return "", nil
}

// orDefault returns cause, or def when cause is empty.
func orDefault(cause, def string) string {
	if cause == "" {
		return def
	}
	return cause
}

// checkURL enforces the scheme allowlist and the policy host allowlist on a URL
// (used for both the initial request and every redirect hop).
func checkURL(rawURL string, allowedHosts []string) error {
	if err := validateURLScheme(rawURL); err != nil {
		return err
	}
	return enforceAllowedURLHosts(rawURL, allowedHosts)
}

// enforceAllowedURLHosts returns an error if the host extracted from a URL is
// not in the allowed registries list. An empty allowed list means all hosts are
// permitted. This is the URL-source counterpart to the image-reference allowlist
// (registryHost / enforceAllowedRegistries) — kept separate because image refs
// default to docker.io and strip tags/digests, which is wrong for fetch URLs.
func enforceAllowedURLHosts(rawURL string, allowed []string) error {
	if len(allowed) == 0 {
		return nil
	}
	host := urlHost(rawURL)
	for _, registry := range allowed {
		if host == strings.TrimRight(registry, "/") {
			return nil
		}
	}
	// The refusal names the host as displayHost renders it from the raw
	// authority, not from host: the compared value can carry the url's userinfo,
	// query or IPv6 zone, any of which can hold a credential, and urlHost's own
	// reduction of an ssh:// url could drop the context displayHost needs to
	// tell them apart. Matching above is unchanged, so such a url still fails
	// closed.
	shown, trimmed := displayHost(urlAuthority(rawURL))
	switch {
	case !trimmed:
		return oam.NewPolicyRefusal(oam.RefusalRegistry, fmt.Sprintf("source registry %q is not in allowed registries %v", shown, allowed))
	case shown != "":
		return oam.NewPolicyRefusal(oam.RefusalRegistry, fmt.Sprintf("source registry %q is not in allowed registries %v; the url's userinfo, IPv6 zone, query or fragment, which no entry matches, is not shown", shown, allowed))
	default:
		return oam.NewPolicyRefusal(oam.RefusalRegistry, fmt.Sprintf("source registry is not in allowed registries %v; it is not shown, since the url's userinfo, IPv6 zone, query or fragment cannot be told apart from its host", allowed))
	}
}

// urlHost extracts the host, port included, that a source URL or endpoint names.
// For oci://, https:// and http:// the scheme is stripped and the host ends at
// the first "/". For ssh:// (a GitRepository url) the host ends at the first "/",
// "?" or "#", and the user is dropped at the last "@", both as net/url splits
// them, so ssh://git@github.com/org/repo yields github.com. A value with no
// scheme (a Bucket endpoint, host[:port]) is its own host.
//
// enforceAllowedURLHosts compares the result for equality with each allowlist
// entry, so a value this does not reduce to a bare host — userinfo on an
// oci://, https:// or http:// URL, an unknown scheme — matches no entry and is
// refused: the check fails closed.
func urlHost(rawURL string) string {
	if rest, ok := strings.CutPrefix(rawURL, "ssh://"); ok {
		if i := strings.IndexAny(rest, "/?#"); i >= 0 {
			rest = rest[:i]
		}
		if i := strings.LastIndex(rest, "@"); i >= 0 {
			rest = rest[i+1:]
		}
		return rest
	}
	for _, scheme := range []string{"oci://", "https://", "http://"} {
		if after, ok := strings.CutPrefix(rawURL, scheme); ok {
			rawURL = after
			break
		}
	}
	if before, _, ok := strings.Cut(rawURL, "/"); ok {
		return before
	}
	return rawURL
}

// urlAuthority is the authority a source URL or endpoint names, unreduced: the
// value with its oci://, https://, http:// or ssh:// scheme stripped, up to the
// first "/". Unlike urlHost it keeps the userinfo of an ssh:// url, so
// displayHost sees everything before the host.
func urlAuthority(rawURL string) string {
	for _, scheme := range []string{"oci://", "https://", "http://", "ssh://"} {
		if after, ok := strings.CutPrefix(rawURL, scheme); ok {
			rawURL = after
			break
		}
	}
	before, _, _ := strings.Cut(rawURL, "/")
	return before
}

// ociNamesRegistry reports whether an oci:// url names its registry explicitly:
// its first path segment is localhost or contains "." or ":", and, with
// requireRepository, a "/" and a non-empty repository path follow it. A value
// without the oci:// scheme names none. The segment is not otherwise parsed or
// validated as an OCI reference: userinfo, a query or a fragment stays in the
// compared segment, so it cannot match a plain registry entry, and Flux's own
// parser rejects such a reference.
//
// This is the rule go-containerregistry's name.NewRepository — how Flux's
// source-controller parses an OCIRepository url — uses to pick the registry:
// without an explicit registry, an otherwise valid repository reference
// resolves against Docker Hub, whatever host urlHost returns.
func ociNamesRegistry(value string, requireRepository bool) bool {
	rest, ok := strings.CutPrefix(value, "oci://")
	if !ok {
		return false
	}
	registry, repository, _ := strings.Cut(rest, "/")
	if requireRepository && repository == "" {
		return false
	}
	return registry == "localhost" || strings.ContainsAny(registry, ".:")
}

// manifestConfig is the shared stack.ApplicationConfig behind the crd and
// manifests components. It resolves a manifestSource and runs a per-type
// `process` hook (CRD-only validation, or scope-aware namespace stamping).
type manifestConfig struct {
	name      string
	namespace string
	src       *manifestSource
	process   func(namespace string, objs []client.Object) ([]client.Object, error)

	// policy is the environment policy ApplyPolicy was given, kept so that
	// Generate holds the objects it emits to it. Nil until then.
	policy oam.EnvironmentPolicy
}

// ApplyPolicy holds the source and the objects it yields to the environment
// policy. A nil policy checks nothing.
//
// For a url source it stores the policy registry allowlist on the source (so
// the URL resolver's redirect check has policy context) and rejects a
// disallowed configured-url host up front. It reads the allowlist through the
// oam.EnvironmentPolicy interface (AllowedRegistries) rather than type-asserting a
// concrete type, so any policy implementation enforces correctly.
//
// The objects are held to the policy an authored workload is held to
// (enforceRenderedObjectPolicy, the check template delivery runs on the
// objects a chart renders): the image, pod security, resource, storage and
// replica rules, on every kind that check reads. Under a policy that forbids
// explicit secrets a core Secret is refused (enforceExplicitSecretObject), and
// an object of a kind with a typed component that refuses a credential is held
// to that component's check (enforceTypedExplicitSecret). One whose typed
// component refuses host access is held to that check for it
// (enforceTypedHostAccess). An object of any other kind passes, a custom
// resource included, whatever it holds: the pods its controller creates are
// not covered. An inline source is checked here, since its objects are already
// known. A url source is fetched at generation, as it
// was, so its objects are checked there: the policy is kept, and Generate
// checks whatever it emits.
func (c *manifestConfig) ApplyPolicy(p oam.EnvironmentPolicy) error {
	if p == nil {
		return nil
	}
	c.policy = p
	if c.src.url != "" {
		allowed := p.AllowedRegistries()
		c.src.setAllowedHosts(allowed)
		c.src.setInternalHosts(oam.InternalSourceHostsOf(p))
		c.src.setContentSource(oam.ContentSourceOf(p))
		return enforceAllowedURLHosts(c.src.url, allowed)
	}
	objs, err := c.objects()
	if err != nil {
		return err
	}
	return enforceManifestPolicy(objs, p)
}

// enforceManifestPolicy checks every object a manifest source yields against
// p and names the object in what it refuses; each caller adds the component.
func enforceManifestPolicy(objs []client.Object, p oam.EnvironmentPolicy) error {
	for _, obj := range objs {
		err := enforceExplicitSecretObject(obj, p)
		if err == nil {
			err = enforceTypedExplicitSecret(obj, p)
		}
		if err == nil {
			err = enforceTypedOperatorAdditions(obj, p)
		}
		if err == nil {
			err = enforceRenderedObjectPolicy(obj, p)
		}
		if err == nil {
			err = enforceTypedHostAccess(obj, p)
		}
		if err != nil {
			return errors.Wrapf(err, "manifest source: object %s", renderedObjectRef(obj))
		}
	}
	return nil
}

// SetCancellation implements oam.CancellationBound: a url source is fetched
// under ctx.
func (c *manifestConfig) SetCancellation(ctx context.Context) { c.src.cancellation = ctx }

// Generate resolves the source (cached) and applies the per-type process hook.
// The workload objects it yields are held, object by object, to the container
// name rules, the mount rules and the lifecycle and probe rules, in the order
// the typed pod reader applies them, whatever the policy
// (validateManifestObjects); those refusals are plain errors, not policy
// violations. Once ApplyPolicy has supplied a policy it holds the objects it is
// about to emit to it, which is where the objects of a url source are first
// known. A refusal here is the component's oam.ViolationError, as the transform
// reports one from ApplyPolicy; a source that cannot be fetched or read keeps
// its own error.
func (c *manifestConfig) Generate(_ *stack.Application) ([]*client.Object, error) {
	objs, err := c.objects()
	if err != nil {
		return nil, err
	}
	if err := validateManifestObjects(objs); err != nil {
		return nil, err
	}
	if c.policy != nil {
		if err := enforceManifestPolicy(objs, c.policy); err != nil {
			return nil, oam.NewViolationError(c.name, err)
		}
	}
	out := make([]*client.Object, len(objs))
	for i := range objs {
		o := objs[i]
		out[i] = &o
	}
	return out, nil
}

// objects resolves the source (cached) and applies the per-type process hook:
// the objects Generate emits, and the ones ApplyPolicy checks.
func (c *manifestConfig) objects() ([]client.Object, error) {
	objs, err := c.src.resolve()
	if err != nil {
		return nil, err
	}
	if c.process != nil {
		return c.process(c.namespace, objs)
	}
	return objs, nil
}

// RenderedObjects implements oam.ObjectRenderer with copies of the source's
// objects, the ones Generate emits.
func (c *manifestConfig) RenderedObjects() (oam.RenderedObjects, bool, error) {
	objs, err := c.objects()
	if err != nil {
		return oam.RenderedObjects{}, false, err
	}
	out := make([]*client.Object, len(objs))
	for i := range objs {
		o := objs[i]
		out[i] = &o
	}
	return oam.RenderedObjects{Objects: out}, true, nil
}

// validateInline runs resolve + process eagerly for inline sources so config
// errors surface at ToApplicationConfig time (offline, fail fast). url sources
// are validated at Generate time, after ApplyPolicy.
func (c *manifestConfig) validateInline() error {
	if c.src.inline == "" {
		return nil
	}
	_, err := c.Generate(nil)
	return err
}
