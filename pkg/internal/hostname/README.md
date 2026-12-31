# `pkg/internal/hostname`

The rules for a host name that launcher writes into an object
(go-kure/launcher#2131).

`Check(host, wildcard, ip)` refuses a name that Kubernetes would refuse, and says
why: not a DNS-1123 subdomain (or one behind `*.`, where `wildcard` allows it),
upper case, or an IP address where `ip` is false. No refusal prints the name or
a spelling of it, as for certificate names: the caller names the field and the
entry.

Callers: the route traits (`pkg/oam/builtin/traits`), the checks of the platform
file (`pkg/oam`) and the drafting of one from a cluster (`pkg/discover`).

`CheckCertificate(names)` holds a certificate's `dnsNames` to the form of a DNS
name. It is wider than `Check`, since a private CA signs upper case and `_`: it
refuses a name written twice, an IP address, and what is no DNS name, bare or
behind `*.`. No refusal prints the entry, which can be a URL with a password.
Callers: the `certificate` trait and the `certificate` component.

`CheckNames(field, names)` takes the same form of DNS name, and also an IP
address, for a list whose entries are all written into the certificate as DNS
names: PostgreSQL's client library (libpq) matches an IP address written so, a
Go client does not. A name written twice passes. Caller:
`certificates.serverAltDNSNames` of the `cnpg-cluster` component.
