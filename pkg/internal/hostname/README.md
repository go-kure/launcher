# `pkg/internal/hostname`

The one rule for a host name that launcher writes into an object
(go-kure/launcher#2131).

`Check(host, wildcard, ip)` refuses a name that Kubernetes would refuse, and says
why: not a DNS-1123 subdomain (or one behind `*.`, where `wildcard` allows it),
upper case (with the spelling to write), or an IP address where `ip` is false.

Callers: the route traits (`pkg/oam/builtin/traits`), the checks of the platform
file (`pkg/oam`) and the drafting of one from a cluster (`pkg/discover`).
