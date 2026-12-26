---
title: "Policy defaults and classes"
weight: 26
---

Implementation, history and tests of the sections on the reference page
[Policy defaults and classes](../../api-reference/oam/policy-and-capability.md).
Text in square brackets is added here to say what a moved sentence refers to.

## Policy defaults & enforcement

- **History:**
  - go-kure/launcher#752 (a trait's sub-application runs its `ApplyPolicy` after the trait's
    `Apply`, held to the `TraitHandler` rule).
  - go-kure/launcher#786 (`ExplicitSecretPolicy` and `AllowExplicitSecrets() bool`).
  - go-kure/launcher#790 (the `secret` kind component, one of the places the explicit-secret
    check reaches).
  - go-kure/launcher#794 (a core Secret that the `passthrough` or `manifests` component
    carries, another of them).
  - go-kure/launcher#922 (`ObjectKindPolicy`).
  - go-kure/launcher#1994 (`InternalSourcePolicy`: the opt-in beside the address check a `manifests` or
    `crd` url fetch and the chart render are held to).
  - go-kure/launcher#1644 (`ImageReferencePolicy` and `SourceReferencePolicy`: the level rides on
    the component, which the Transformer sets, so no handler method can bypass it; a config's
    `ImageReferences` is read a second time at the policy's level).

### Refusal classes

- **History:**
  - go-kure/launcher#849 (the `Class` of a `ViolationError`, so that a consumer does not match
    error text).
  - go-kure/launcher#1580 (`RefusalResourceDefaultLimit`: the refusal of an authored request
    above the policy's default limit, added by go-kure/launcher#1582, had no class).
