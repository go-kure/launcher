// Package discover writes a first draft of a platform file (a ClusterProfile)
// from what was read from a cluster (docs/kurel/design.md §5.5).
//
// It reads data, not a cluster: the caller fetches the kinds of [Resources],
// the server's version and the result of API discovery, and [FromCluster] turns
// them into a [Draft]. The package holds no client, so a program that can read
// a cluster in any way can use it.
//
// No Secret is asked for or read: an input that holds one is refused. A draft
// copies only what it names, and everything it guessed, could not read or left
// out is a [Note], written into the text as a comment.
package discover
