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
| Base Component | A Component Kind a handler builds directly, composing no other Component Kind: usually one Kubernetes kind or CRD with its full spec (`manifests` and `helmtemplate` emit any number of Kubernetes kinds). | today: the level `base-kind` in the type catalog | `oam.LevelBaseKind` |
| Composite Component | A Component Kind built from components of other Component Kinds. | today: the level `higher-level-model` | `oam.LevelHigherLevelModel` |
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

## Other words

| Term | What it is | Today | Implemented by |
|---|---|---|---|
| EnvironmentPolicy | Limits and defaults one environment puts on components and traits. It is not an OAM Policy, and not an `EnvironmentSet` (`environments.yaml`), the document that names the profile and values files `kurel build --environment` selects between. | the code calls it `Policy`. No document holds it: a program passes it in, and `kurel build` passes none. | `oam.Policy` |
| Components (of a model) | The components a Component Model or Trait Model expands to. | written `spec.components` | `model.Component` |
| Locals (of a model) | Named values a model computes from its inputs. | written `spec.locals` | `model.Local` |
