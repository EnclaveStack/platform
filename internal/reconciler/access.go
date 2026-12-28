package reconciler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/enclavestack/platform/internal/backup"
	"github.com/enclavestack/platform/internal/buckets"
	"github.com/enclavestack/platform/internal/domain"
	"github.com/enclavestack/platform/internal/engine"
	"github.com/enclavestack/platform/internal/store"
	"github.com/enclavestack/platform/pkg/api"
)

// Per-app bucket access (L2-011, ADR-049): before an app's revision or a job's run starts, its object
// store user gets exactly its grants, and the container gets its keys in the standard AWS variables.

// grantBucketAccess gives owner's object store user grants and returns the variables its containers get
// (BKA-02, BKA-04). owner is the app or job whose keys these are: a job that runs as an app passes the app.
func (r *Reconciler) grantBucketAccess(ctx context.Context, owner *domain.Resource, grants []api.BucketGrant) (map[string]string, error) {
	if d, err := r.outsideOf(ctx, owner.Project, grants); err != nil {
		return nil, err
	} else if d != nil {
		return r.outsideAccess(ctx, owner.Project, *d)
	}
	raw, err := r.secretValue(ctx, owner.Project, api.BucketCredentialsSecretFor(owner.Name))
	if err != nil {
		return nil, err
	}
	var keys struct{ AccessKey, SecretKey string }
	if err := json.Unmarshal([]byte(raw), &keys); err != nil || keys.AccessKey == "" || keys.SecretKey == "" {
		return nil, engine.Permanent(fmt.Errorf("the keys of %s are unreadable", owner.Name))
	}
	root, err := r.objectStore(ctx)
	if err != nil {
		return nil, err
	}
	if err := r.Driver.SetStoreUserAccess(ctx, engine.ObjectStore{AccessKey: keys.AccessKey, SecretKey: keys.SecretKey}, grants, root); err != nil {
		return nil, fmt.Errorf("giving %s its bucket access: %w", owner.Name, err)
	}
	endpoint := "http://" + engine.ObjectStoreName + ":" + strconv.Itoa(engine.ObjectStorePort)
	values := []string{keys.AccessKey, keys.SecretKey, api.BucketAccessRegion, endpoint, endpoint}
	env := make(map[string]string, len(values))
	for i, k := range api.BucketAccessEnv {
		env[k] = values[i]
	}
	return env, nil
}

// revokeBucketAccess removes res's object store user if it had one, which makes its keys fail at once
// (BKA-06). A resource that never had access doesn't touch the object store.
func (r *Reconciler) revokeBucketAccess(ctx context.Context, res *domain.Resource) error {
	if had, _ := res.Outputs[api.OutputBucketCredentialsSecret].(string); had != api.BucketCredentialsSecretFor(res.Name) {
		return nil // none, or the keys of buckets outside, which aren't ours to end
	}
	root, err := r.objectStore(ctx)
	if err != nil {
		return nil // no object store left, so no user either
	}
	return r.Driver.SetStoreUserAccess(ctx, engine.ObjectStore{AccessKey: domain.StoreUserFor(res.ID)}, nil, root)
}

// withBucketAccess records the credentials secret's name in the outputs while res has access (BKA-08).
func (r *Reconciler) withBucketAccess(ctx context.Context, res *domain.Resource, spec any) map[string]any {
	if grants := domain.BucketGrantsOf(spec); len(grants) > 0 {
		name := api.BucketCredentialsSecretFor(res.Name)
		if d, err := r.outsideOf(ctx, res.Project, grants); err == nil && d != nil {
			name = d.CredentialsSecret
		}
		return withOutput(res.Outputs, api.OutputBucketCredentialsSecret, name)
	}
	if _, had := res.Outputs[api.OutputBucketCredentialsSecret]; !had {
		return res.Outputs
	}
	out := withOutput(res.Outputs, api.OutputBucketCredentialsSecret, nil)
	delete(out, api.OutputBucketCredentialsSecret)
	return out
}

// bucketAccessEnv gives res its grants, or takes away access it no longer has, before a revision starts.
func (r *Reconciler) bucketAccessEnv(ctx context.Context, res *domain.Resource, spec any) (map[string]string, error) {
	grants := domain.BucketGrantsOf(spec)
	if len(grants) == 0 {
		return nil, r.revokeBucketAccess(ctx, res)
	}
	d, err := r.outsideOf(ctx, res.Project, grants)
	if err != nil {
		return nil, err
	}
	if d != nil { // it may have moved here from buckets on this machine
		if err := r.revokeBucketAccess(ctx, res); err != nil {
			return nil, err
		}
	}
	return r.grantBucketAccess(ctx, res, grants)
}

// outsideOf is where granted buckets live when they are outside EnclaveStack, or nil for local ones. They
// share one endpoint, region and secret, since a program has one set of AWS variables (EXB-02).
func (r *Reconciler) outsideOf(ctx context.Context, project string, grants []api.BucketGrant) (*api.S3Destination, error) {
	var out *api.S3Destination
	for i, g := range grants {
		b, err := r.Store.GetResourceByName(ctx, project, api.KindBucket, g.Bucket)
		if errors.Is(err, store.ErrNotFound) {
			return nil, engine.Permanent(fmt.Errorf("the bucket %s no longer exists", g.Bucket))
		}
		if err != nil {
			return nil, err
		}
		d := buckets.Outside(b)
		if i > 0 && !api.SameStore(out, d) {
			return nil, engine.Permanent(fmt.Errorf("the buckets %s and %s no longer share one endpoint, region and credentials secret", grants[0].Bucket, g.Bucket))
		}
		if i == 0 {
			out = d
		}
	}
	return out, nil
}

// outsideAccess is the variables for buckets outside: the secret's own keys (ADR-065).
func (r *Reconciler) outsideAccess(ctx context.Context, project string, d api.S3Destination) (map[string]string, error) {
	t, err := buckets.S3Target(ctx, project, d, r.secretValue)
	if err != nil {
		return nil, permanentIfUnusable(err)
	}
	region := t.Region
	if region == "" {
		region = api.BucketAccessRegion
	}
	env := map[string]string{"AWS_ACCESS_KEY_ID": t.AccessKey, "AWS_SECRET_ACCESS_KEY": t.SecretKey, "AWS_REGION": region, "AWS_ENDPOINT_URL_S3": t.Endpoint}
	if !d.Amazon() { // it is for every service, and Amazon's others don't answer at S3's address
		env["AWS_ENDPOINT_URL"] = t.Endpoint
	}
	return env, nil
}

// ensureOutsideBucket checks a bucket outside EnclaveStack can be listed. It changes nothing there (EXB-01).
func (r *Reconciler) ensureOutsideBucket(ctx context.Context, res *domain.Resource, d api.S3Destination, report engine.Reporter) (engine.Outputs, error) {
	report.Step("objectstore", api.StepDone)
	report.Step("bucket", api.StepActive)
	t, err := buckets.S3Target(ctx, res.Project, d, r.secretValue)
	if err != nil {
		return nil, permanentIfUnusable(err)
	}
	st, err := r.Opener.Open(ctx, t)
	if err == nil {
		_, _, _, err = st.Browse(ctx, "", "", 1)
	}
	var refused *backup.Refused
	switch {
	case errors.As(err, &refused):
		return nil, engine.Permanent(fmt.Errorf("%s can't be used: %w", t.Describe(), err))
	case err != nil:
		return nil, fmt.Errorf("%s can't be reached: %w", t.Describe(), err)
	}
	report.Step("bucket", api.StepDone)
	return engine.Outputs{"endpoint": d.Endpoint, "internalEndpoint": d.Endpoint, "externalBucket": d.Bucket, "credentialsSecret": d.CredentialsSecret}, nil
}
