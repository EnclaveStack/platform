package client

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"

	"github.com/enclavestack/platform/pkg/api"
)

// Copies of data between environments (L3-002 §19.7). Both stream for as long as the data takes, and are not
// retried.

// Export streams a copy of a resource's data; the caller closes it. Only a server's import can tell whether it is
// complete.
func (c *Client) Export(ctx context.Context, id string, rules api.CopyRules) (io.ReadCloser, error) {
	b, err := json.Marshal(rules)
	if err != nil {
		return nil, err
	}
	resp, err := c.patient().stream(ctx, http.MethodPost, resourcePath(id, "/export"), bytes.NewReader(b), int64(len(b)), http.Header{"Content-Type": {"application/json"}})
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

// Import replaces a resource's data with a copy: confirm is its name, from says where the copy is from. The
// resource is ready again once the data is checked; its outputs say how it went.
func (c *Client) Import(ctx context.Context, id, confirm, from string, data io.Reader) (api.Resource, error) {
	q := url.Values{"confirm": {confirm}, "from": {from}}
	resp, err := c.patient().stream(ctx, http.MethodPut, resourcePath(id, "/import")+"?"+q.Encode(), data, -1, http.Header{"Content-Type": {api.CopyMediaType}})
	if err != nil {
		return api.Resource{}, err
	}
	defer resp.Body.Close()
	var out api.Resource
	return out, json.NewDecoder(resp.Body).Decode(&out)
}

// UndoCopy brings back the data from before the last import.
func (c *Client) UndoCopy(ctx context.Context, id string) (api.Resource, error) {
	var out api.Resource
	return out, c.do(ctx, &request{method: http.MethodPost, path: resourcePath(id, "/undo-copy")}, &out)
}

// patient is the client without a time limit on a whole answer.
func (c *Client) patient() *Client {
	p, h := *c, *c.HTTP
	h.Timeout = 0
	p.HTTP = &h
	return &p
}
