package agent

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/enclavestack/platform/internal/engine"
	"github.com/enclavestack/platform/internal/firewall"
	"github.com/enclavestack/platform/internal/lb"
	"github.com/enclavestack/platform/internal/registry"
)

// Every field of engine.EnsureInput reaches another machine. A field added to it and not to wireInput was
// lost without an error: a TLS database on another machine never got its certificate (L2-017).
func TestEnsureInputCrossesWhole(t *testing.T) {
	in := appInput("web")
	in.Password, in.Recreate, in.HasData = "pw", true, true
	in.ObjectStore = engine.ObjectStore{AccessKey: "a", SecretKey: "s"}
	in.Placement = engine.Placement{Address: "10.0.0.4"}
	in.Firewall, in.LoadBalancer, in.CDN, in.Relay = &firewall.Policy{}, &lb.Config{}, &engine.CDNConfig{Upstream: "x:80"}, &engine.Relay{}
	in.Started = func(context.Context) error { return nil }
	in.Mounts, in.HostPorts = []engine.Mount{{}}, map[int]int{80: 8080}
	in.TLS = &engine.TLSFiles{CertPEM: []byte("cert"), KeyPEM: []byte("key"), CAPEM: []byte("ca"), Serial: "1"}
	in.Registry = &registry.Credentials{Secret: "ecr", AccessKey: "a", SecretKey: "s"}

	w, err := toWireInput(in)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(w)
	if err != nil {
		t.Fatal(err)
	}
	var back wireInput
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	out, err := back.input()
	if err != nil {
		t.Fatal(err)
	}
	sent, got := reflect.ValueOf(in), reflect.ValueOf(out)
	for i := range sent.NumField() {
		name := sent.Type().Field(i).Name
		if sent.Field(i).IsZero() {
			t.Errorf("give %s a value in this test, and carry it in wireInput", name)
		}
		if name == "Started" { // a callback: HasStarted tells the agent to call back
			if !back.HasStarted {
				t.Error("the Started hook is lost")
			}
			continue
		}
		if got.Field(i).IsZero() {
			t.Errorf("%s doesn't reach the other machine", name)
		}
	}
	if !reflect.DeepEqual(out.TLS, in.TLS) || !reflect.DeepEqual(out.Registry, in.Registry) {
		t.Errorf("changed on the way: %+v %+v", out.TLS, out.Registry)
	}
}
