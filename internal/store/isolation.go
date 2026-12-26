package store

import (
	"context"
	"database/sql"
	"errors"
)

// ProjectNetwork is a project's own network (ADR-068). CIDR is "" until the network is first needed.
type ProjectNetwork struct {
	Project string
	CIDR    string
}

// AddProjectNetwork gives a new project a network of its own. One left by a deleted project of the same name
// is taken over.
func (q *Queries) AddProjectNetwork(ctx context.Context, project string) error {
	_, err := q.q.ExecContext(ctx, `INSERT INTO project_networks (project) VALUES (?) ON CONFLICT(project) DO NOTHING`, project)
	return err
}

// GetProjectNetwork returns a project's own network, or ErrNotFound when it uses the shared one.
func (q *Queries) GetProjectNetwork(ctx context.Context, project string) (ProjectNetwork, error) {
	n := ProjectNetwork{Project: project}
	err := q.q.QueryRowContext(ctx, `SELECT cidr FROM project_networks WHERE project = ?`, project).Scan(&n.CIDR)
	if errors.Is(err, sql.ErrNoRows) {
		return n, ErrNotFound
	}
	return n, err
}

// ProjectNetworks returns every project's own network, by project. orphans limits it to those whose project
// is gone.
func (q *Queries) ProjectNetworks(ctx context.Context, orphans bool) ([]ProjectNetwork, error) {
	query := `SELECT project, cidr FROM project_networks`
	if orphans {
		query += ` WHERE project NOT IN (SELECT name FROM projects)`
	}
	rows, err := q.q.QueryContext(ctx, query+` ORDER BY project`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProjectNetwork
	for rows.Next() {
		var n ProjectNetwork
		if err := rows.Scan(&n.Project, &n.CIDR); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// SetProjectNetwork saves the range of a project's own network.
func (q *Queries) SetProjectNetwork(ctx context.Context, n ProjectNetwork) error {
	_, err := q.q.ExecContext(ctx, `UPDATE project_networks SET cidr = ? WHERE project = ?`, n.CIDR, n.Project)
	return err
}

// DropProjectNetwork forgets the network of a project that is gone. A project made again meanwhile keeps it.
func (q *Queries) DropProjectNetwork(ctx context.Context, project string) error {
	_, err := q.q.ExecContext(ctx, `DELETE FROM project_networks WHERE project = ? AND project NOT IN (SELECT name FROM projects)`, project)
	return err
}

// KeepData records that a resource has data on its machine, which must not be replaced by nothing (ADR-071).
func (q *Queries) KeepData(ctx context.Context, resourceID string) error {
	_, err := q.q.ExecContext(ctx, `INSERT INTO kept_data (resource_id) VALUES (?) ON CONFLICT(resource_id) DO NOTHING`, resourceID)
	return err
}

// HasData reports whether a resource has been ready with data on its machine.
func (q *Queries) HasData(ctx context.Context, resourceID string) (bool, error) {
	var n int
	err := q.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM kept_data WHERE resource_id = ?`, resourceID).Scan(&n)
	return n > 0, err
}

// AnyBucketHasData reports it for the buckets, which share one volume.
func (q *Queries) AnyBucketHasData(ctx context.Context) (bool, error) {
	var n int
	err := q.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM kept_data JOIN resources ON resources.id = resource_id WHERE kind = 'bucket'`).Scan(&n)
	return n > 0, err
}

// ForgetData lets a resource be made again without its data.
func (q *Queries) ForgetData(ctx context.Context, resourceID string) error {
	_, err := q.q.ExecContext(ctx, `DELETE FROM kept_data WHERE resource_id = ?`, resourceID)
	return err
}

// ForgetBucketData does it for every bucket: they share one volume.
func (q *Queries) ForgetBucketData(ctx context.Context) error {
	_, err := q.q.ExecContext(ctx, `DELETE FROM kept_data WHERE resource_id IN (SELECT id FROM resources WHERE kind = 'bucket')`)
	return err
}

// ForgetAllData does it for everything: the control plane came back on an empty machine.
func (q *Queries) ForgetAllData(ctx context.Context) error {
	_, err := q.q.ExecContext(ctx, `DELETE FROM kept_data`)
	return err
}
