package nativecli

import "context"

// wireHostEgressApproval makes a session's egress proxy ask the same host
// callback before forwarding an external mutating request.
func wireHostEgressApproval(proxy *egressProxy, gate *bridge) {
	if proxy == nil || gate == nil {
		return
	}
	proxy.approve = func(ctx context.Context, method, target, digest string) (bool, string) {
		if gate.approver == nil {
			return false, "external writes require a host approval callback"
		}
		return gate.approver.authorizeExternal(ctx, method, target, digest)
	}
}
