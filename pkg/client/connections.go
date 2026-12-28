package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/enclavestack/platform/pkg/api"
)

// Connections lists the outside providers in use in a project, or in every project the caller can see when
// project is empty (L3-002 §21.3).
func (c *Client) Connections(ctx context.Context, project string) ([]api.Connection, error) {
	q := url.Values{}
	if project != "" {
		q.Set("project", project)
	}
	var out api.ConnectionList
	return out.Items, c.do(ctx, &request{method: http.MethodGet, path: "/api/v1/connections", query: q}, &out)
}
