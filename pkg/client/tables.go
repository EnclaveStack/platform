package client

import (
	"context"
	"net/http"

	"github.com/enclavestack/platform/pkg/api"
)

// Tables lists a PostgreSQL database's tables and views (L3-002 §21.2).
func (c *Client) Tables(ctx context.Context, id string) (api.TableList, error) {
	var out api.TableList
	return out, c.do(ctx, &request{method: http.MethodGet, path: resourcePath(id, "/tables")}, &out)
}

// Rows reads one page of a table. It changes nothing.
func (c *Client) Rows(ctx context.Context, id string, q api.RowQuery) (api.RowPage, error) {
	var out api.RowPage
	return out, c.do(ctx, &request{method: http.MethodPost, path: resourcePath(id, "/tables/rows"), body: q}, &out)
}
