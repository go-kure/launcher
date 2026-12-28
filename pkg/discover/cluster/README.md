# cluster

Reads from a running cluster what [`pkg/discover`](/pkg/discover/README.md) writes a draft platform file
from. `kurel profile discover` calls it
([kurel CLI](/pkg/cmd/kurel/README.md#kurel-profile-discover)).

## Use

```go
read, err := cluster.Read(ctx, config) // config is a *rest.Config of k8s.io/client-go
if err != nil {
	return err // no draft from a reading that ended early
}
read.Name = "prod" // Read leaves it empty
draft, err := discover.FromCluster(read)
```

## What it asks for

- The server's version, and the APIs the server serves (API discovery).
- A list, over all namespaces, of each kind `discover.Resources` names, 500 objects a page, where
  the server serves it at the version named there, or discovery could not read that version.

Every request is a `GET`. It asks for no Secret, watches nothing and writes nothing. A request has
30 seconds where the config states no time limit, and a warning the server sends is not shown.

## What fails, and what is noted

| What happens | Result |
|---|---|
| The server cannot be reached, or does not tell its version | an error |
| A request ends in 401, the server refusing the login | an error |
| API discovery fails as a whole | an error |
| One group and version of API discovery fails | an entry in `Unread` |
| A kind is not served | nothing |
| A list fails in another way, such as a refusal | an entry in `Unread`; no object of that kind is kept |

The reason of an `Unread` entry goes into the draft, a file people commit. A refusal reads
`you may not list it` and a request without an answer `no answer within 30 s` (the time limit the
request had), so that the text of a refusal, which names the user, is not written. Any other reason
is the client's own text without the request's URL, cut where it is long; a text that names a user
as `User "..."` is left out whole. No error of `Read` carries the login or the password of a server
URL. An error about the server's version or its list of APIs names the server, with the scheme the
client uses and without the query and fragment of its URL.
