# `pkg/internal/classrepair`

The words that tell a person to add a class the platform file (the `ClusterProfile`) lacks.

`AddDefault(kind)` says to add one with `default: true`. A build that names no class does not take a
class for being the only one of its kind, so a repair that left the mark out was refused again.

Callers: the class lookup of `pkg/oam` and the `secret` trait (`pkg/oam/builtin/traits`).
