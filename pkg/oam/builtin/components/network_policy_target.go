package components

// NetworkPolicyTarget marks a kind whose object is an authored NetworkPolicy or
// Cilium one: the transform reads it for <component>-allow-metrics, against
// whatever pods it selects, so each method returns "".

// NetworkPolicyTarget marks the networkpolicy kind.
func (c *NetworkPolicyConfig) NetworkPolicyTarget() string { return "" }

// NetworkPolicyTarget marks the cilium-networkpolicy kind.
func (c *CiliumNetworkPolicyConfig) NetworkPolicyTarget() string { return "" }

// NetworkPolicyTarget marks the cilium-clusterwidenetworkpolicy kind.
func (c *CiliumClusterwideNetworkPolicyConfig) NetworkPolicyTarget() string { return "" }

// NetworkPolicyTarget marks a passthrough object, which can be a policy.
func (c *PassthroughConfig) NetworkPolicyTarget() string { return "" }
