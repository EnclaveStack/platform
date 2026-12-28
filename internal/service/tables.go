package service

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/enclavestack/platform/internal/domain"
	"github.com/enclavestack/platform/internal/engine"
	"github.com/enclavestack/platform/internal/store"
	"github.com/enclavestack/platform/pkg/api"
)

// Reading a database's tables (L2-019 TBL-*, L3-002 §21.2).

// TableReader reads a database's tables; the reconciler is one.
type TableReader interface {
	ListTables(ctx context.Context, id string) ([]api.TableInfo, error)
	ReadRows(ctx context.Context, id string, q api.RowQuery) (api.RowPage, error)
}

// tablesOf returns a PostgreSQL database that can be read now.
func (s *Resources) tablesOf(ctx context.Context, id string) (*domain.Resource, error) {
	r, err := s.Store.GetResource(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, notFound()
	}
	if err != nil {
		return nil, err
	}
	if r.Kind != api.KindDatabase {
		return nil, api.NewError(api.CodeActionNotSupported, "Only a database has tables.")
	}
	spec, _, err := api.NormalizeSpec(r.Kind, r.Spec)
	if err != nil {
		return nil, err
	}
	if sp, ok := spec.(api.DatabaseSpec); !ok || sp.Engine != api.EnginePostgres {
		return nil, api.NewError(api.CodeActionNotSupported, "Only the tables of a PostgreSQL database can be shown.")
	}
	return r, readyToCopy(r)
}

// tablesError says what went wrong: a permanent error is about what was asked for.
func (s *Resources) tablesError(ctx context.Context, r *domain.Resource, err error) error {
	var ae *api.Error
	switch {
	case ctx.Err() != nil, errors.As(err, &ae):
		return err
	case engine.IsPermanent(err):
		return api.NewError(api.CodeValidationFailed, sentence(err.Error()))
	}
	s.Log.Error("reading tables failed", "resource_id", r.ID, "error", err)
	return api.NewError(api.CodeEngineUnavailable, "The database couldn't be read: "+err.Error())
}

// ListTables lists a database's tables and views (TBL-01).
func (s *Resources) ListTables(ctx context.Context, id string) (api.TableList, error) {
	r, err := s.tablesOf(ctx, id)
	if err != nil {
		return api.TableList{}, err
	}
	items, err := s.Tables.ListTables(ctx, id)
	if err != nil {
		return api.TableList{}, s.tablesError(ctx, r, err)
	}
	return api.TableList{Items: append([]api.TableInfo{}, items...)}, nil
}

// ReadRows reads one page of a table and records who read it (TBL-02, TBL-06).
func (s *Resources) ReadRows(ctx context.Context, p Principal, id string, q api.RowQuery) (api.RowPage, error) {
	q, errs := api.NormalizeRowQuery(q)
	if len(errs) > 0 {
		return api.RowPage{}, api.Validation(errs)
	}
	r, err := s.tablesOf(ctx, id)
	if err != nil {
		return api.RowPage{}, err
	}
	page, err := s.Tables.ReadRows(ctx, id, q)
	if err != nil {
		return api.RowPage{}, s.tablesError(ctx, r, err)
	}
	var shown []string
	for _, c := range page.Columns {
		if !c.Hidden && api.SecretColumn(c.Name) {
			shown = append(shown, c.Name)
		}
	}
	if q.Offset == 0 || len(shown) > 0 {
		detail := q.Schema + "." + q.Table
		if len(shown) > 0 {
			slices.Sort(shown)
			detail += ", with the hidden columns " + strings.Join(shown, ", ")
		}
		writeAudit(ctx, s.Store, s.Now(), s.Log, p, "table_read", r.ProjectName()+"/"+r.Name, detail)
	}
	return page, nil
}
