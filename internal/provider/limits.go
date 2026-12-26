package provider

import (
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/enclavestack/platform/pkg/api"
)

// limitsModel is what apps, jobs and functions share of ADR-069 (TF-65).
type limitsModel struct {
	CPUs              types.Float64 `tfsdk:"cpus"`
	DockerPermissions types.Bool    `tfsdk:"docker_permissions"`
}

func (m *limitsModel) limits() api.ContainerLimits {
	return api.ContainerLimits{CPUs: m.CPUs.ValueFloat64(), DockerPermissions: m.DockerPermissions.ValueBool()}
}

func (m *limitsModel) fillLimits(l api.ContainerLimits) {
	m.CPUs, m.DockerPermissions = types.Float64Null(), types.BoolValue(l.DockerPermissions)
	if l.CPUs > 0 {
		m.CPUs = types.Float64Value(l.CPUs)
	}
}
