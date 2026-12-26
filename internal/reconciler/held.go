package reconciler

import (
	"context"

	"github.com/enclavestack/platform/internal/dns"
	"github.com/enclavestack/platform/internal/domain"
)

// Two environments of one app have the same names, and a name points at one place: the live environment
// (L3-002 §19.6, ENV-07). A record that another EnclaveStack resource wrote is therefore left to it, and the
// domain or record here is ready without it, until this project is the live one.

// RecordHeld is the state of a DNS record that another environment holds.
const RecordHeld = "held"

// OutputDNSHeld is set on a record resource that another environment holds.
const OutputDNSHeld = "dnsHeld"

// othersRecord reports whether another EnclaveStack resource wrote cur.
func othersRecord(res *domain.Resource, cur *dns.Record) bool {
	return cur != nil && cur.Owner != "" && cur.Owner != res.ID
}

// live reports whether res is in the live project.
func (r *Reconciler) live(ctx context.Context, res *domain.Resource) (bool, error) {
	p, err := r.Store.GetProject(ctx, res.ProjectName())
	return p.Live, err
}

// heldElsewhere reports whether cur is to be left to the environment that wrote it.
func (r *Reconciler) heldElsewhere(ctx context.Context, res *domain.Resource, cur *dns.Record) (bool, error) {
	if !othersRecord(res, cur) {
		return false, nil
	}
	live, err := r.live(ctx, res)
	return !live, err
}

// deleteOwn deletes a record unless another environment has it by now.
func deleteOwn(ctx context.Context, p dns.Provider, res *domain.Resource, fqdn, typ string) error {
	cur, err := p.Get(ctx, fqdn, typ)
	if err != nil {
		return err
	}
	if othersRecord(res, cur) {
		return nil
	}
	return p.Delete(ctx, fqdn, typ)
}
