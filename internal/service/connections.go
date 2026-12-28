package service

import (
	"context"

	"github.com/enclavestack/platform/internal/store"
	"github.com/enclavestack/platform/pkg/api"
)

// Connections lists the outside providers that the resources a person can see use (L2-019 OUT-*).
func (s *Resources) Connections(ctx context.Context, p Principal, project string) (api.ConnectionList, error) {
	var all []api.Resource
	for cursor := ""; ; {
		page, err := s.List(ctx, p, project, store.ListFilter{Limit: 200, Cursor: cursor})
		if err != nil {
			return api.ConnectionList{}, err
		}
		all = append(all, page.Items...)
		if page.NextCursor == nil {
			break
		}
		cursor = *page.NextCursor
	}
	entries, err := s.Catalogue(ctx)
	if err != nil {
		return api.ConnectionList{}, err
	}
	services := map[string]string{}
	for _, e := range entries.Items {
		if e.Category == api.CategoryConnections {
			services[e.Name] = e.Title
		}
	}
	return api.ConnectionList{Items: api.Connections(all, services)}, nil
}
