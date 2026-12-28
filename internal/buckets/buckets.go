// Package buckets is the one place that turns a bucket resource into an address and keys, whether it lives
// on this machine's object store or outside EnclaveStack (ADR-065).
package buckets

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/enclavestack/platform/internal/backup"
	"github.com/enclavestack/platform/internal/domain"
	"github.com/enclavestack/platform/pkg/api"
)

// Secret reads a secret's value.
type Secret func(ctx context.Context, project, name string) (string, error)

// Unusable is a problem that trying again can't solve, such as a secret of the wrong shape.
type Unusable struct{ msg string }

func (e *Unusable) Error() string { return e.msg }

// Outside is where a bucket resource really lives, or nil for one on this machine's object store.
func Outside(b *domain.Resource) *api.S3Destination {
	var s api.BucketSpec
	if b.Kind != api.KindBucket || json.Unmarshal(b.Spec, &s) != nil {
		return nil
	}
	return s.External
}

// Target is how to reach a bucket, with its keys (never logged). The caller checks that it is ready.
func Target(ctx context.Context, b *domain.Resource, secret Secret) (backup.Target, error) {
	if d := Outside(b); d != nil {
		return S3Target(ctx, b.ProjectName(), *d, secret)
	}
	endpoint, _ := b.Outputs["endpoint"].(string)
	if endpoint == "" {
		return backup.Target{}, fmt.Errorf("the bucket %s isn't ready", b.Name)
	}
	raw, err := secret(ctx, api.DefaultProject, domain.ObjectStoreCredentialsSecret)
	if err != nil {
		return backup.Target{}, err
	}
	access, key, ok := keys(raw)
	if !ok {
		return backup.Target{}, &Unusable{"the object store's credentials are unreadable"}
	}
	return backup.Target{Endpoint: endpoint, Bucket: b.Name, AccessKey: access, SecretKey: key}, nil
}

// S3Target is how to reach storage outside EnclaveStack, with the keys in its secret.
func S3Target(ctx context.Context, project string, d api.S3Destination, secret Secret) (backup.Target, error) {
	raw, err := secret(ctx, project, d.CredentialsSecret)
	if err != nil {
		return backup.Target{}, err
	}
	access, key, ok := keys(raw)
	if !ok {
		return backup.Target{}, &Unusable{fmt.Sprintf(`the secret %s must hold JSON {"accessKey": "…", "secretKey": "…"}`, d.CredentialsSecret)}
	}
	return backup.Target{Endpoint: d.Endpoint, Region: d.EndpointRegion(), Bucket: d.Bucket, AccessKey: access, SecretKey: key}, nil
}

func keys(raw string) (access, secret string, ok bool) {
	var c struct{ AccessKey, SecretKey string }
	err := json.Unmarshal([]byte(raw), &c)
	return c.AccessKey, c.SecretKey, err == nil && c.AccessKey != "" && c.SecretKey != ""
}
