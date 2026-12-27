# Terms

The words launcher uses for its OAM model, and what implements each one today. How the pieces
fit is on
[Model and Layers](https://github.com/go-kure/launcher/blob/main/docs/oam/model-and-layers.md).
Documents named here use `apiVersion: launcher.gokure.dev/v1alpha1`. On this page the bare word
"model" means a Component Model.

## In an Application

| Term | What it is | In a document | Implemented by |
|---|---|---|---|
| OAM Application | The document that lists components, their traits, and policies. | `kind: Application` | `oam.Application` |
| OAM Component | One thing to run or provide. | an entry of `spec.components`, with `name`, `type`, `properties`, `traits` | `oam.Component` |
| OAM Trait | Behaviour added to one component, such as exposing it. | an entry of the component's `traits`, with `type`, `properties` | `oam.Trait` |
| OAM Policy | A rule for the whole application, such as the order of components. | an entry of `spec.policies`, with `name`, `type`, `properties` | `oam.ApplicationPolicy` |

Where the context is clear, the OAM prefix is dropped: Component, Trait, Policy.

## Kinds

A document still writes the key `type:` to name a kind.

| Term | What it is | In a document | Implemented by |
|---|---|---|---|
| OAM Component Kind | What a component's `type:` names. | `type: webservice` on a component | `oam.ComponentHandler` or `oam.ComponentLoweringRule` |
| Go Component | A Component Kind defined by Go code, such as `webservice`. | no document defines it | one of those two interfaces |
| Component Model | A Component Kind written as data: inputs, locals and the components it expands to. | `kind: Model` | `model.Model`, run by `model.Rule`, an `oam.ComponentLoweringRule` |
| Component Definition | A base Component Kind declared as data: it names one custom resource kind and pins its CRD. | `kind: ComponentDefinition` | `definition.Handler`, an `oam.ComponentHandler` |
| Base Component | A Component Kind a handler builds directly, composing no other Component Kind: usually one Kubernetes kind or CRD with its full spec (`manifests` and `helmtemplate` emit any number of Kubernetes kinds). | the level `base` in the type catalog | `oam.LevelBase` |
| Composite Component | A Component Kind built from components of other Component Kinds. | the level `composite` | `oam.LevelComposite` |
| Trait Kind | What a trait's `type:` names. | `type: expose` on a trait | `oam.TraitHandler` or `oam.TraitLoweringRule` |
| Go Trait | A Trait Kind defined by Go code, such as `expose`. | no document defines it | one of those two interfaces |
| Trait Model | A Trait Kind written as data, the counterpart of a Component Model. | `kind: Trait` | `model.Trait`, run by `model.TraitRule`, an `oam.TraitLoweringRule` |
| Policy Kind | What a policy's `type:` names. | `type: dependency` on a policy | `oam.PolicyHandler` or `oam.PolicyLoweringRule` |
| Go Policy | A Policy Kind defined by Go code, such as `dependency`. Every Policy Kind is one today. | no document defines it | one of those two interfaces |

`oam.Trait` is a trait on a component; `model.Trait` is a Trait Model. A Component Kind states its
own level. Launcher's own state base for a handler and composite for a lowering rule; one that
another program registers may state none. Whether a name says a Kubernetes kind or a role is a
separate question: see
[Two Axes of a Type](https://github.com/go-kure/launcher/blob/main/docs/oam/design-gvk.md#two-axes-of-a-type-and-the-naming-rule).

## In a package

The words of the [Kurel Design](https://github.com/go-kure/launcher/blob/main/docs/kurel/design.md).
To write the two files they are used in, start with
[Write a package](https://github.com/go-kure/launcher/blob/main/site/content/getting-started/write-a-package.md)
and
[Write a platform file](https://github.com/go-kure/launcher/blob/main/site/content/getting-started/write-a-platform-file.md).
Every word is built unless its row says "not built" or "partly".

| Term | What it is | In a document | Implemented by |
|---|---|---|---|
| Package | One application, ready to build: a `Package` document plus the models and data files it uses. | `kind: Package` | `pkg/kurel/package.go` |
| Package part | A document that holds some sections of the `Package` spec, so a large package can be split into files. | `kind: PackagePart` | not built |
| Packed package | The whole package as one YAML stream. | one file | partly: the loader reads it, as a file in a package directory or through `LoadDocuments` (`pkg/kurel/load.go`); `kurel pack` and `unpack` are not built |
| Cluster Profile | The document that says what one cluster offers. A platform file is a file that holds one. | `kind: ClusterProfile` | `pkg/oam/profile.go` |
| Served API | An API group, version or kind the cluster accepts and acts on. | `cert-manager.io/v1` | `pkg/oam/profile.go` |
| Class | One real instance on the cluster, named by its real name, whose type is a full API kind (`group/version/Kind`). | `nvme-local`, a `storage.k8s.io/v1/StorageClass` | `pkg/oam/profile.go` |
| Alias | A word from launcher's fixed list that a package or a value writes instead of a real class name. | `fast`, `public` | `pkg/oam/vocabulary.go` |
| Class property | A trait property, a model property or a package input, of the type `class`, with the API kinds it takes (`of`). | `type: class` | `pkg/oam/class.go` |
| Cluster fact | Something true of the cluster that no object can tell. | `clusterName` | `pkg/oam/vocabulary.go` |
| Domain | A host name, or a `*.` wildcard, that a Gateway or IngressClass class accepts; where the issuer class lists `zones`, it must lie in one. | `*.apps.example.com` | `pkg/oam/profile_classes.go` (the checks); `pkg/oam/profile_questions.go` (`platform.domain`, which reads the route class only) |
| Feature | A settings group that can be switched on or off. | `enabledByDefault`, `enabled` | `pkg/oam/model/feature.go` |
| Preset, preset group | A named set of values the package ships; a group of presets of which the user picks at most one. | the value `presets` | not built |
| Input, Values | A typed parameter a package or model declares; the plain data a user gives for the inputs, in a values file or with `--set`. | `spec.inputs` | `pkg/kurel/values.go` |
| Image input | An input that holds registry, repository, tag and digest of one container image. | `type: image` | `pkg/kurel/images.go` |
| Schema | A named object type a package declares once and uses as the type of several inputs. | `kind: Schema` | not built |
| Check | A rule over several inputs that must hold. | `spec.checks` | `pkg/oam/model/checks.go` |
| Vocabulary | The one table in launcher of every alias, per API kind, and every well-known fact. Launcher holds a Cluster Profile's aliases and facts to it. | no document defines it | `pkg/oam/vocabulary.go` |
| `secret` trait | A trait that says its component reads a Kubernetes Secret with these keys. | `type: secret@v1` | `pkg/oam/builtin/traits/secret.go`, `pkg/kurel/secrets.go` |
| Platform function | A function an expression calls to ask the Cluster Profile a question. | `platform.hasAPI('...')` | `pkg/oam/model/platform.go` |
| Application name | The name given to one build. | `self.name` | `pkg/oam/model/package.go` |
| Inner trait, outer trait | A trait the model author writes inside a model; a trait the package author writes on a model component. | `traits` | `pkg/oam/model/traits.go` |

## Other words

| Term | What it is | Today | Implemented by |
|---|---|---|---|
| EnvironmentPolicy | Limits and defaults one environment puts on components and traits. It is not an OAM Policy, and no document names one: what differs per environment for `kurel build` is the profile and values files given to it. | No document holds it: a program passes it in, and `kurel build` passes none. | `oam.EnvironmentPolicy` |
| Components (of a model) | The components a Component Model or Trait Model expands to. | written `spec.components` | `model.Component` |
| Locals | Named values a package or model computes from its inputs, once. | written `spec.locals` | `model.Local` |
| Higher-level type | A type that is rewritten into other types before the build, such as `webservice` or `expose`. | a Component Kind or Trait Kind with a lowering rule | `oam.ComponentLoweringRule`, `oam.TraitLoweringRule` |
