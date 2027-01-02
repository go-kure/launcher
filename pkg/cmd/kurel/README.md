# kurel CLI Reference

[![Go Reference](https://pkg.go.dev/badge/github.com/go-kure/launcher/pkg/cmd/kurel.svg)](https://pkg.go.dev/github.com/go-kure/launcher/pkg/cmd/kurel)

`kurel` is an OAM-native package manager for Kubernetes. A package is a directory with one `Package`
document, in any file layout (design:
[`docs/kurel/design.md`](https://github.com/go-kure/launcher/blob/main/docs/kurel/design.md)); a build
takes the package, the values a person gives and the platform file of a cluster, and writes static,
GitOps-ready Kubernetes manifests. What a build adds, what it refuses and which warnings it
gives are on a page of their own,
[What a build does](/site/content/api-reference/kurel-cli/what-a-build-does.md).

This package defines the `kurel` command tree (`NewKurelCommand`) and entry point
(`Execute`). The completion and version subcommands are provided by
[`pkg/cmd/shared`](https://pkg.go.dev/github.com/go-kure/launcher/pkg/cmd/shared).

## Command tree

```
kurel
├── build <package>                         Build a package into Kubernetes manifests
├── describe <package>                      Say what one install of a package produces
├── images <package>                        List the images a package uses
├── init <dir>                              Start a package in an empty directory
├── profile check <file>                    Print what a platform file leaves open
├── profile discover                        Write a draft platform file from a cluster
├── profile tune <file>                     Settle what a platform file leaves open, with you
├── validate <package>                      Check a package, build its examples and report what fails
├── completion [bash|zsh|fish|powershell]   Generate a shell completion script
└── version                                 Print version information
```

There are no global flags and no config file.

## `kurel init`

```bash
kurel init ./hello --name hello.example.org
```

Writes the smallest package into the directory: `package.yaml` with one `image` input and one
`webservice` component, `values.yaml` with an image, and `profile.yaml`, the empty platform file of
the one example. `kurel validate ./hello` passes, and `kurel build ./hello --values ./hello/values.yaml`
builds it; stderr prints both commands. `--name` is required.

The directory is made where there is none. One that holds an entry that is not hidden is refused, so
no file is written over; `.git` and `.gitignore` of a new repository do not count.

## `kurel profile check`

```bash
kurel profile check platform.yaml
kurel profile check platform.yaml -o yaml
```

Reads one platform file and prints what a build would miss in it. It asks no cluster and changes
nothing.

An **open point** is something the file has and leaves incomplete, so it can be settled for any
cluster: a route class with no wildcard in `hostnames`, or several and no `preferred`; one with no
`trafficFrom`; route or issuer classes of a type of which none serves a word; classes with no default
among them (storage apart, where a claim takes the cluster's own); and no statement on whether
NetworkPolicies are enforced. What the file does **not have at all** follows, one line each, since
that is right for a cluster that has none: a word no class serves, no `ClusterIssuer`, no secret
store, no `metrics`, facts not stated. Each entry says what a build does without it. The open points
stand under the line and name of what they belong to, one head for each. A route or issuer class that
is not the default and serves no word can also be removed, where no package uses it, and its point
says so.

Where the file holds a suggestion for an entry, a line with a single `#` as `profile discover`
writes it, the entry names its line. Lines with `##` or `# ` are not read.

| Exit status | Meaning |
|---|---|
| `0` | no open point |
| `2` | open points |
| `1` | the file is refused, with the error a build gives, or cannot be read |

`-o yaml` writes a list of the entries, both kinds: `notOffered`, `subject`, `line`, `missing`,
`effect`, `advice` and `fixes`, each a `path` to the mapping or list that can take it, the `line` of
the suggestion where there is one, and the `yaml` that settles it. Several `fixes` are a choice,
unless `allFixes` says that each is wanted. `notOffered`, `line`, `advice`, `fixes` and `allFixes`
are left out where there is none.

## `kurel profile tune`

```bash
kurel profile tune platform.yaml
```

Goes through the entries `profile check` lists, one at a time: the open points first, then what the
file does not have where it holds a `#` line for it. The first line counts both. It asks no cluster
and needs a terminal; without one it refuses and names `profile check`.

Where the file has a `#` line for an entry, the line is shown before and after: `y` takes it, `e`
lets you type another value for it, `s` skips it. Where an entry of the file has no `#` line, it is
shown with what to write and you type the value; where there is only one thing it can take, as
`default: true`, `y` takes that. A value is one line of YAML, without the key: `e` and typing open no
editor. A bare `y`, `n` or `e` is not taken for one. Where one of several places is wanted, you pick
it by number, each with its class or with what has to be true of the cluster. What the file does not
have at all is asked only where it has a `#` line. Each suggested fact is asked by itself.

`q` quits. Once you accepted a change it ends the questions instead, and you are asked about the file
as below.

A value the file calls an example, in a `##` line above it that says `(example)` as a draft of
`profile discover` does, is not the cluster's, so `y` is not offered for it: you type your own value,
and also the ones that go in with it. Such a line above a `#facts:` line counts for the facts below
it. The words of `serves` are a choice of yours and stay acceptable.

A value that makes a file `kurel` refuses is not written: the reason is shown and you are asked
again. So is a value that would say more than one key or list entry, one that holds a YAML anchor or
alias, and a typed one that leaves the point open. Where the place cannot be written safely, through a
YAML alias, in a mapping with an anchor, in `{}` or `[]` that run over several lines, or for a `spec`
key that the file lacks and cannot take, what to add is shown and left to you.

Where something changed, at the end it lists the changes and the skipped entries and asks once
whether to write. There a number takes a change back, or takes up a skipped entry, and asks it again;
a change that another one stands on stays until that one is taken back.

Only the lines that are asked about are written or added, and a `spec:` line above them where the
file has no `spec` key: comments, order, blank lines and line ends stay. A link is followed and the
file keeps its owner, group and file mode, or is not written. A file that changed while you answered,
or a link that points elsewhere by then, is not written over, and neither is a file you may not
write. A file with a line that ends in anything but LF or CRLF is refused before anything is asked.

| Exit status | Meaning |
|---|---|
| `0` | the file was written, or has no open point |
| `2` | nothing was written and open points are left |
| `1` | the file is refused or cannot be read or written, or there is no terminal |

An interrupt ends it as it ends any program, and the file stays as it was.

## `kurel profile discover`

```bash
kurel profile discover > platform.yaml
kurel profile discover --context prod --name prod-eu-1 > platform.yaml
```

Reads a cluster and writes a draft platform file, a `ClusterProfile`, to stdout. A person finishes
it: its `##` lines say what was guessed, what could not be read and what was left out, and a line
with a single `#` is a suggestion, switched on by removing that `#`.
[`kurel profile check`](#kurel-profile-check) prints what is still open.
[What goes into the draft](/pkg/discover/README.md#what-comes-out).

| Flag | Meaning |
|---|---|
| `--context` | the kubeconfig context; the current one without it |
| `--kubeconfig` | the kubeconfig file; else `KUBECONFIG`, else `~/.kube/config`, and in a pod without one its service account |
| `--name` | the draft's `metadata.name`, `discovered` without it |

It only reads, and asks for no Secret. A kind you may not list is named in the draft, and the rest
is written. A server that cannot be reached or refuses the login is an error, and nothing is
written. An error about a `proxy-url` names the cluster entry, and does not show the URL.

## `kurel images`

```bash
kurel images ./notes
kurel images ./notes --values prod.yaml --set image.tag=3.3.0 --profile prod-cluster.yaml -o yaml
```

Prints each image of the package once, one reference per line, sorted: what its `image` inputs give
after the values, and what the type of a component chooses, such as the database image of
`postgresql`. A component that is switched off is left out. An image that a component writes itself,
not read from an image input, is **not** listed. `go.yaml.in/yaml/v3` writes the `-o yaml` form.

| Flag | Description |
|------|-------------|
| `--values` | A values file. Repeatable, applied in order. |
| `--set path=value` | Set one value. Repeatable, applied after the files. |
| `--profile` | The platform file. Without it, a package that asks the platform for something it gives no default for is refused. |
| `-o, --output yaml` | Each image with its `registry`, `repository`, `tag` and `digest`, the `inputs` that give it and the `models` (type and component) that choose it. |

The command builds no manifests. It takes no `--name` and `-n`: it reads the package as the default
name in the namespace `default`.

## `kurel build`

```bash
kurel build ./hello --profile dev.yaml
kurel build ./hello --profile prod.yaml --values values/prod.yaml --set replicas=3 -n hello -f hello.yaml
```

| Flag | Description |
|------|-------------|
| `--name` | Application name (default: the first label of the package name, `hello` for `hello.example.org`). |
| `-n, --namespace` | Namespace of the objects (default `default`, and stderr says so). |
| `--profile` | The platform file, a `ClusterProfile`. Without it the build uses the empty profile. |
| `--values` | A values file. Repeatable, applied in order. |
| `--set path=value` | Set one value. Repeatable, applied after the files. |
| `-f, --output-file` | Write the manifests to this file instead of stdout. |

How values and `--set` are read is in the library README,
[Checking values](https://github.com/go-kure/launcher/blob/main/pkg/kurel/README.md#checking-values).

**Streams.** The YAML goes to stdout or to the `-f` file, and everything a person reads goes to stderr:

- `namespace "default": no -n given`;
- the values to put in a secret store before applying, one line per secret with its keys, or, where the
  platform file names no store, the Secrets to create in the namespace;
- the Secrets whose change does not restart a workload, each with those workloads, which you restart yourself;
- `omitted: …` for each peer a generated NetworkPolicy left out;
- `warning: …`, which names each generated NetworkPolicy left out whole, with the reason.

The report holds no value of a secret. A Secret's description is the package's text with its
expressions expanded: where it holds a value that the build writes into a Secret, the line says that
the description is left out. A value that the package changes first (encoded, cut, joined from parts)
is not recognised. Only descriptions are checked: a package that puts a secret input into a name or
a path (a host, a path, an object, a key, a remoteKey, a store setting) can show it on stderr. The
manifests do hold the values that the package or the inputs give a `secret` component or an
s3-access credential.

**A build that fails** exits with 1, writes nothing to stdout and leaves the file of `-f` as it was.
Only a stdout that cannot be written, such as a full disk behind a redirect, can leave part of the
stream there.

**`-f`.** The file is replaced in one step: written beside itself and renamed. A symlink is followed. A
new file is owner-only (`0600`), since the stream can carry Secret values; an existing file keeps its
mode. The directory has to exist. Refused: a path that is no regular file, the `--values` or `--profile`
file, a path inside the package (the next build would read it), and an empty value. A build with no
object writes an empty file, so the file never keeps an earlier build's manifests.

**What the command does not build.** An `app.yaml`, with or without `kurel.yaml`, is refused. The
`--environment`, `--environments`, `--cluster-id`, `--model`, `-o/--output` and `--dry-run` flags and the
`config` command do not exist. The library still renders a parsed `Application`
([`pkg/kurel`](https://pkg.go.dev/github.com/go-kure/launcher/pkg/kurel), `Render`).

## `kurel describe`

```bash
kurel describe ./hello
kurel describe ./hello --profile prod.yaml
kurel describe ./hello --profile prod.yaml --values values/prod.yaml -n hello
kurel describe ./hello --profile dev.yaml --defaults
```

It takes the flags of `build` but `-f`, and `--defaults`. Without `--values`, `--set` or `--defaults` it says
what the package can do; with one of them, what one install produces. It writes no manifests, and a refusal
writes nothing to stdout. Examples of both:
[notes](https://github.com/go-kure/launcher/blob/main/pkg/kurel/testdata/reference/notes-report.txt),
[hello-web](https://github.com/go-kure/launcher/blob/main/pkg/kurel/testdata/reference/hello-web-report.txt).

### What a package can do

Without values nothing is built and no expression is run. The sections, each left out where it has nothing
to say:

- the package, its version and description, and the platform file;
- `Inputs`: each setting and feature with its type, its default or whether a feature is on, its allowed
  values and description, `[]` for what an item of an array is and `*` for what a value of an open map is,
  whether an object takes other keys, which of its fields go together or are required only with another,
  and which inputs exclude each other;
- `Classes`: each place that takes a class alias, its API kinds and aliases; a place that an expression
  computes says so, with every alias it takes. With `--profile`, below each place, what each alias gets on
  that cluster, and what a place with no alias gets: the class, its kind, the rule, and the host names it
  takes;
- `Depends on a condition`: the components and traits with a `forEach` or a `when`, as written;
- `Secrets`: each Secret a build can ask to fill, its keys, the store entry that holds it, and what reads it;
- `Platform questions`, with the answers of the platform file;
- warnings, and the package's documents.

`--name` and `-n` fill in the Secret names and store keys; a part not given stays `{name}` or `{namespace}`.
A line `if needed, a build says: ...` names a refusal a build can give for that class, store or platform
call: only a build says whether it does.
The descriptions, defaults and conditions are the package's own text: one that would break its line is
quoted, a Secret's description is put on one line, an image default is shown as its reference, and a
default that is a list or a map as JSON.

### What one install produces

The package is built as `build` builds it, and what that build decided is written in place of the manifests.
`--defaults` is the install with the package's defaults only, and goes with neither `--values` nor `--set`.
What the library refuses to build is refused here with the same words. The sections, each left out where it
has nothing to say:

- the package and its version, the install name and namespace, the platform file and the value sources;
- `Features`: each feature of the package, `on` or `off`, and who decided it: `default`, the values file, or the
  `--set` path that wrote its `enabled`;
- `Components`: each one built, by `id`, with its type, its name, the `forEach` and `when` its entry
  declares and, after `because`, what they read. Under it each trait of the entry that has a `when`, `added` or
  `left out`, the same way; `#2` says it is the entry's second trait of that type. `Not built`: the entries that
  gave none;
- `Checks`: the message of each of the package's `spec.checks`, all of which `passed`;
- `Classes`: each class property, its API kind, the alias, the class it got and how (`serves`, `default`,
  `fallback`, `named`, `copyStorageClass` or `driver`). A line that repeats an earlier one is left out;
- `Platform questions`: what the package asked, the answer, and for a fact who states it;
- `Hosts`: the host names the install's routes answer on, by component, or `every host name`. A route that a
  `manifests` component or a custom resource writes is not read, and neither is a `grpcroute` or `tlsroute`
  component: the hosts are those of `ingress` and `httproute` routes. A canary Ingress takes no address of its
  own, so its component has no row, and the default backend of an Ingress that also has rules adds no
  `every host name` row;
- the Secrets or store keys to fill, each with `read by` and the components that declare it, and the Secrets
  whose change does not restart a workload. A component that reads a Secret without declaring it, as a database
  takes its `credentialsSecret`, is not named;
- `Read at each run` (Jobs and CronJobs that read a ConfigMap or Secret), peers left out, warnings, the API
  kinds and the objects by kind and name. The members of a `kind: List` in a `manifests` component are listed
  in place of the list.

A value a condition read is shown for a boolean, a number, an `enum` value, a class alias and a platform answer;
any other text prints as `(text)`, so a secret given as a number or a boolean is shown. It does not print the file
a part came from, preset paths, or the checks and conditions inside the package's `Model` and `Trait` documents:
the build report does not hold them. A description, a condition and what it read, a check's message, the answer to a fact, a feature's name or
source, a host name, a component's name in `Hosts` or `read by`, an API kind, or an object's kind or name that
holds a value the build writes into a Secret is left out, with the limit of `build`'s messages: a value that the package changes first or spells another
way, as with an escape in a condition, is not recognised.

## How a refusal is printed

`build`, `validate`, `describe` and `images` write a refusal on stderr in short lines: where it is, what
is wrong, how to repair it where that is known, and then each list, one item a line:

```text
Error: the package does not build

  package.yaml, line 71
  component hello-web, trait expose
    host "hello.localtest.me" is in no zone of the ClusterIssuer "letsencrypt"
    repair: use a host below. Where the package makes the host with platform.domain, add hostnames to the IngressClass "nginx" in the cluster profile.
    hosts you can use:
      a.example.com, and any name under it
```

The first lines name what applies of: the value source, the file and line, the component, the trait and
the property. A refusal with none of these but with a repair or a list starts with what is wrong behind
`Error:`, the repair below it. Any other error is printed whole behind `Error:`. A trait is named as the
file writes it. Where its handler refuses another one that was built from it, both are named, as
`trait expose (built as ingress)`: a property in the message can be one of either.

One run lists each mistake it can find, one block each, in the order of the components of the package; a
wrong value of a values file is one block too. A mistake that could follow from another is left out. The
report of a build ends with `More may show up after you repair these.` where it lists two mistakes or more,
and with one where the checking broke off after it, a refusal was left unnamed, or more than the refused
value itself was left unchecked: the rest of an object, or a rule that names the key. A single mistake can
come with no such line although later checks did not run: the components are not checked while a value of a
values file is wrong, and a component with a wrong property is not built. The checks of the build name one
mistake for each component.
The exit code is 1 either way. Which errors are listed is in
[`pkg/kurel`](https://github.com/go-kure/launcher/blob/main/pkg/kurel/README.md).

## `kurel validate`

`validate` builds every entry of `spec.examples` with its profile, values, name and namespace, in the
order of their names, and writes no manifests. One that fails does not stop the others:

```text
example laptop: ok, 5 objects
example prod: failed

  component <name>
    <what is wrong>
    repair: <how to repair it>
Error: 1 of 2 examples failed
```

A refusal that says neither where it is nor how to repair it follows on the same line, as
`example prod: failed: <why>`, with any line breaks of its own.

A package with no examples is loaded and nothing is built; the command says so, and exits with 0 unless
the check below finds an error or the package does not compile. With
`--values` or `--profile` it runs one build with those instead of the examples, and says whether the
package can go to a given cluster.

Before the builds, in both forms and for a package with no examples too, it prints what it finds in the package
without building it:

```text
error: stray.yaml: is neither a package document nor named by one
warning: spec.components[0].name: the name does not hold self.name, so two installs in one namespace ask for the same name
warning: spec.components[0].properties.image: the image is not read from an input of type image, so `kurel images` and update bots do not see it
```

An error stops no build, and the command exits with 1. A warning does not change the exit status. What each
finding covers is in the library README,
[Inspecting a package](https://github.com/go-kure/launcher/blob/main/pkg/kurel/README.md#inspecting-a-package).
