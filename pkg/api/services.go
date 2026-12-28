package api

import "slices"

// Running services (L2-019 SVC-*, L3-002 §21.1).

// ServiceKinds have a program of their own that stays on: only they are counted as running. OnDemandKinds run
// when something asks for it. Every other kind is a setting, and is ready without running.
var (
	ServiceKinds  = []Kind{KindApp, KindDatabase, KindCache, KindSearch, KindEmail, KindCDN, KindLoadBalancer, KindVM}
	OnDemandKinds = []Kind{KindJob, KindFunction, KindBackup, KindTranscoder}
)

// The states of a service.
const (
	ServiceRunning  = "running"
	ServiceStopped  = "stopped"
	ServiceChanging = "changing"
	ServiceFailed   = "failed"
)

// ServiceStates lists every state of a service.
var ServiceStates = []string{ServiceRunning, ServiceStopped, ServiceChanging, ServiceFailed}

// IsService reports whether a kind is a service.
func (k Kind) IsService() bool { return slices.Contains(ServiceKinds, k) }

// ServiceState says whether a service runs. A VM can be ready and powered off.
func ServiceState(r Resource) string {
	switch r.Status.Phase {
	case PhaseFailed:
		return ServiceFailed
	case PhaseStopped:
		return ServiceStopped
	case PhaseReady:
		if power, ok := r.Outputs["power"].(string); ok && r.Kind == KindVM && power != "running" {
			return ServiceStopped
		}
		return ServiceRunning
	}
	return ServiceChanging
}
