# Address Check

Package `addrcheck` (internal to `pkg`, so the tests of `pkg/oam` and `pkg/cmd/kurel` can use its test
allowance) refuses a connection a build's own fetch
is about to make to an address that is not public (go-kure/launcher#1994). Two places
fetch: the HTTP client of the `url` of a `manifests` or `crd` component, and kure's
chart render for a `helm` component under template delivery and for `helmtemplate`.
Both use this package, so they cannot disagree on what "non-public" means.

The class is kure's (`helm.CheckPublicAddress`): unspecified, loopback, private,
link-local, shared (carrier-grade NAT), multicast and reserved addresses are refused.
An IPv4-mapped or NAT64 (`64:ff9b::/96`) address is judged by the IPv4 address it
holds. The check runs at dial time, after the name is resolved, so the first request,
every redirect hop and a name that resolves differently on a second lookup are held to
it.

- `Check(host, addr, internal)` returns nil when `host`, the host the dial was made to,
  is named by `internal` or `addr` is public; otherwise an error naming the class
  (`loopback address is not public`) and not the address.
- `Allowed(host, internal)` is the opt-in: an entry is a host name or an IP literal,
  without port or scheme, matched exactly and without regard to ASCII case; a host or an
  entry with a byte outside ASCII never matches (Go dials the IDNA ASCII form, and Unicode
  case folding equates names that are distinct in the DNS), so an international name is
  written in punycode: the address check compares the name as it is dialled, always the
  ASCII form, and `CheckURL` compares the url as it is written, so a url names such a host in
  punycode too. An empty host never matches and an empty entry names nothing (a url with no
  host, `http://:8080/`, is dialled as local). An IPv6 literal is written without brackets.
  No wildcard, no prefix. A named host is reached wherever its name resolves.
- `Transport(internal)` is a transport built here, with Go's default settings (proxy from
  the environment, HTTP/2, timeouts) and no dial but a dialer whose `Control` function asks
  `Check` about each address; it is not cloned from `http.DefaultTransport`, which a program
  may have wrapped or given a dial hook that would connect past the check. A dial that
  reaches no address and met a refusal fails with a `*Refusal`, which `errors.As` finds
  through the client's wrapping. It returns a second value, a function that reports the
  refusal of the dial in progress as soon as the dial meets it. A request that ends first,
  at the client's deadline, returns the deadline error in place of the dial's own, so a
  name with a refused address and an allowed one that never answers would end as a
  timeout; the caller reads this function when the request fails
  (go-kure/launcher#1998). A dial that connects clears it. The function is for a transport
  that dials for one request at a time, as the `url` fetch's does: it keeps one refusal for
  the transport, so with dials in flight together a dial that connects clears the refusal
  another, still pending, met, and nothing says which dial a refusal belongs to. The
  caller closes the client's idle connections when done.
- `CheckURL(u, internal)` refuses a plain `http://` request to a host `internal` does
  not name; `getURL` asks it about the first request and each redirect hop of a `url`, and
  kure asks it about every request of a chart fetch, an `http://` archive an `https://` index
  names included.
- `SetLoopbackAllowedForTests(allowed)` lets a test serve a fixture on `127.0.0.1`
  and returns the previous setting. Loopback is the one class it passes.
  `SetLoopbackHTTPAllowedForTests(allowed)` does the same for the plain `http://`
  refusal of `CheckURL`, for a host that is `localhost` or a loopback IP literal, since a
  test server speaks http. Each is package-global state: a package's `TestMain` sets both,
  no test that reads or sets one runs in parallel with a test that turns it off, and a test
  that turns it off restores it with `t.Cleanup`.

## Not covered

- A proxy set in the environment: the proxy is dialled in place of the target, so the
  check sees the proxy's address.
- An internal service on a public address.
- A body served from a content source (`oam.ContentSourcePolicy`): no request is made.
- A host named by `internal`, which is reached wherever its name resolves.
