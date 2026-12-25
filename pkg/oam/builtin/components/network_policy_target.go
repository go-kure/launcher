package components

// WritesNetworkPolicy marks a kind whose object is an authored NetworkPolicy or
// Cilium one: the transform reads it for <component>-allow-metrics.

// WritesNetworkPolicy marks the networkpolicy kind.
func (c *NetworkPolicyConfig) WritesNetworkPolicy() bool { return true }

// WritesNetworkPolicy marks the cilium-networkpolicy kind.
func (c *CiliumNetworkPolicyConfig) WritesNetworkPolicy() bool { return true }

// WritesNetworkPolicy marks the cilium-clusterwidenetworkpolicy kind.
func (c *CiliumClusterwideNetworkPolicyConfig) WritesNetworkPolicy() bool { return true }

// WritesNetworkPolicy marks a passthrough object, which can be a policy.
func (c *PassthroughConfig) WritesNetworkPolicy() bool { return true }
