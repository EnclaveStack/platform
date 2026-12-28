package reconciler

import (
	"context"

	"github.com/enclavestack/platform/pkg/api"
)

// Reading a database's tables (ADR-072): the reconciler has what the driver needs to sign in.

// ListTables lists a database's tables.
func (r *Reconciler) ListTables(ctx context.Context, id string) ([]api.TableInfo, error) {
	res, err := r.Store.GetResource(ctx, id)
	if err != nil {
		return nil, err
	}
	in, err := r.inputs(ctx, res)
	if err != nil {
		return nil, err
	}
	return r.Driver.Tables(ctx, in)
}

// ReadRows reads one page of a table.
func (r *Reconciler) ReadRows(ctx context.Context, id string, q api.RowQuery) (api.RowPage, error) {
	res, err := r.Store.GetResource(ctx, id)
	if err != nil {
		return api.RowPage{}, err
	}
	in, err := r.inputs(ctx, res)
	if err != nil {
		return api.RowPage{}, err
	}
	return r.Driver.Rows(ctx, in, q)
}
