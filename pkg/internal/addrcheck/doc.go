// Package addrcheck decides whether a fetch the build makes may connect to an
// address, and gives the check to the two places that fetch: the HTTP client of a
// manifests or crd url, and kure's chart render.
//
// The address class is kure's (helm.CheckPublicAddress), so both fetches and kure
// agree on what "non-public" means: unspecified, loopback, private, link-local,
// shared, multicast and reserved addresses are refused. The check runs at dial
// time, after the name is resolved, so a redirect hop and a name that resolves
// differently on a second lookup are held to it too.
//
// An environment allows an internal source on purpose by naming its host: Check
// passes a connection whose dialled host equals an entry of the internal list,
// whatever address the host resolves to. Nothing else passes a non-public address.
//
// SetLoopbackAllowedForTests and SetLoopbackHTTPAllowedForTests let a test that
// serves a fixture over plain http on 127.0.0.1 run without weakening the other
// classes or hosts. Each is package-global state: a test that touches one, and a
// test of a package whose TestMain sets it, never runs in parallel with a test
// that turns it off.
package addrcheck
