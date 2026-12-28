# `pkg/internal/hostname`

The rules for a host name that launcher writes into an object
(go-kure/launcher#2131).

`Check(host, wildcard, ip)` refuses a name that Kubernetes would refuse, and says
why: not a DNS-1123 subdomain (or one behind `*.`, where `wildcard` allows it),
upper case (with the spelling to write), or an IP address where `ip` is false.

Callers: the route traits (`pkg/oam/builtin/traits`), the checks of the platform
file (`pkg/oam`) and the drafting of one from a cluster (`pkg/discover`).

`CheckNames(field, ipAdvice, names)` holds the DNS names a server certificate is
made for to the form of a DNS name. It is wider than `Check`, since a private CA
signs upper case and `_`: it refuses an IP address, with `ipAdvice` as what to do
instead, and what is no DNS name, bare or behind `*.`. No refusal prints the
entry, which can be a URL with a password. Caller: `certificates.serverAltDNSNames`
of the `cnpg-cluster` component.

`CheckCertificate(names)` is the same rule for a certificate's `dnsNames`, and
also refuses a name written twice. Callers: the `certificate` trait and the
`certificate` component.
