package reconciler

import "testing"

// The meshes are configured with a new network before it is made. Once it is, the same configuration must go
// out again, or a mesh never joins it.
func TestAMadeNetworkSendsTheMeshAgain(t *testing.T) {
	r := &Reconciler{}
	r.mesh.applied = map[string]string{"mch_main": "same", "mch_2": "same"}
	r.networkMade()
	if len(r.mesh.applied) != 0 {
		t.Errorf("still counted as applied: %v", r.mesh.applied)
	}
}
