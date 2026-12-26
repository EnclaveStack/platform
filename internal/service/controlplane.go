package service

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/enclavestack/platform/internal/domain"
	"github.com/enclavestack/platform/internal/store"
	"github.com/enclavestack/platform/pkg/api"
)

// Control-plane backups hold every project's secrets, so they and their passphrases are for the machine's
// admins, whichever project they are in (L2-017 CPB-03, ADR-064).

func isControlPlaneBackup(r *domain.Resource) bool {
	var s api.BackupSpec
	return r.Kind == api.KindBackup && json.Unmarshal(r.Spec, &s) == nil && s.Source.ControlPlane
}

// opensControlPlane reports whether a resource is a secret that a control-plane backup is encrypted with.
func opensControlPlane(ctx context.Context, q *store.Queries, r *domain.Resource) (bool, error) {
	if r.Kind != api.KindSecret {
		return false, nil
	}
	deps, err := q.Dependants(ctx, r.ID)
	if err != nil {
		return false, err
	}
	for _, d := range deps {
		var s api.BackupSpec
		if isControlPlaneBackup(d) && json.Unmarshal(d.Spec, &s) == nil && s.EncryptionSecret == r.Name {
			return true, nil
		}
	}
	return false, nil
}

// guardControlPlane refuses anyone but the machine's admins a control-plane backup or its passphrase.
func guardControlPlane(ctx context.Context, q *store.Queries, p Principal, r *domain.Resource) error {
	if p.IsMachineAdmin() {
		return nil
	}
	guarded := isControlPlaneBackup(r)
	if !guarded {
		var err error
		if guarded, err = opensControlPlane(ctx, q, r); err != nil {
			return err
		}
	}
	if !guarded {
		return nil
	}
	return api.NewError(api.CodeForbidden, "This needs the admin role on the whole machine: a backup of the control plane holds every project's secrets.")
}

// protectPassphrases keeps a control-plane backup's passphrase out of every other resource: an app that
// names the secret would hand it to whoever can edit the app. r's spec is the one being saved.
func protectPassphrases(ctx context.Context, q *store.Queries, r *domain.Resource, refs []store.Ref) error {
	for _, ref := range refs {
		to, err := q.GetResource(ctx, ref.ToID)
		if err != nil {
			return err
		}
		if to.Kind != api.KindSecret {
			continue
		}
		if r.Kind == api.KindBackup && ref.Field == "spec.encryptionSecret" { // reveals nothing
			if !isControlPlaneBackup(r) {
				continue
			}
			deps, err := q.Dependants(ctx, to.ID)
			if err != nil {
				return err
			}
			for _, d := range deps {
				if d.Kind != api.KindBackup {
					return api.Validation([]api.FieldError{{Field: ref.Field, Code: api.FieldNotAllowed,
						Message: fmt.Sprintf("The %s %s uses the secret %s too, and could give it away. Make a secret only for backups.", kindWords(d.Kind), d.Name, to.Name)}})
				}
			}
			continue
		}
		guarded, err := opensControlPlane(ctx, q, to)
		if err != nil {
			return err
		}
		if guarded {
			return api.Validation([]api.FieldError{{Field: ref.Field, Code: api.FieldNotAllowed,
				Message: fmt.Sprintf("The secret %s opens the control plane's backups, so only backups can use it, as their passphrase.", to.Name)}})
		}
	}
	return nil
}
