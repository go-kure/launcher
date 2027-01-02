package oam

import (
	"testing"

	"github.com/go-kure/launcher/pkg/errors"
)

// A member a lowering rule emitted under its default name takes a claim when it
// moves, so that a later owner of that name there is refused.
func TestMoveClaim_EmittedMember(t *testing.T) {
	t.Parallel()
	names := &NameAllocator{}
	key := nameClaimKey{class: nameClassObject, objectIdentity: objectIdentity{kind: "Secret", namespace: "default", name: "front-creds"}}
	if err := names.moveClaim(key, "front-creds", "flux"); err != nil {
		t.Fatalf("moveClaim: %v", err)
	}
	key.namespace = "flux"
	err := names.claimName(key, resolvedNameClaim{owner: nameOwner{component: "other", role: NameRoleObject, def: "other"}})
	var collision *NameCollisionError
	if !errors.As(err, &collision) {
		t.Fatalf("err = %v, want a name collision in the Flux namespace", err)
	}
}
