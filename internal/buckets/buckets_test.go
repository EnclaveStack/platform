package buckets_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/enclavestack/platform/internal/buckets"
	"github.com/enclavestack/platform/internal/domain"
	"github.com/enclavestack/platform/pkg/api"
)

func bucket(spec api.BucketSpec, outputs map[string]any) *domain.Resource {
	raw, _ := json.Marshal(spec)
	return &domain.Resource{Kind: api.KindBucket, Name: "media", Project: "shop", Spec: raw, Outputs: outputs}
}

func TestTargetReachesBucketsWhereverTheyLive(t *testing.T) {
	ctx := context.Background()
	secret := func(_ context.Context, project, name string) (string, error) {
		switch project + "/" + name {
		case "default/" + domain.ObjectStoreCredentialsSecret:
			return `{"accessKey":"root","secretKey":"local"}`, nil
		case "shop/aws":
			return `{"accessKey":"AKIA","secretKey":"outside"}`, nil
		case "shop/plain":
			return "just-a-token", nil
		}
		return "", errors.New("no such secret")
	}
	local := bucket(api.BucketSpec{}, map[string]any{"endpoint": "http://127.0.0.1:9000"})
	if tg, err := buckets.Target(ctx, local, secret); err != nil || tg.Endpoint != "http://127.0.0.1:9000" || tg.Bucket != "media" || tg.AccessKey != "root" {
		t.Errorf("local: %s %v", tg.Describe(), err)
	}
	if _, err := buckets.Target(ctx, bucket(api.BucketSpec{}, nil), secret); err == nil {
		t.Error("a bucket without an address is reachable")
	}
	d := api.S3Destination{Endpoint: "https://s3.ap-south-1.amazonaws.com", Bucket: "acme-media-prod", CredentialsSecret: "aws"}
	tg, err := buckets.Target(ctx, bucket(api.BucketSpec{External: &d}, nil), secret)
	if err != nil || tg.Bucket != "acme-media-prod" || tg.Region != "ap-south-1" || tg.AccessKey != "AKIA" || tg.SecretKey != "outside" {
		t.Errorf("outside: %s %q %v", tg.Describe(), tg.Region, err)
	}
	d.CredentialsSecret = "plain"
	var bad *buckets.Unusable
	if _, err := buckets.Target(ctx, bucket(api.BucketSpec{External: &d}, nil), secret); !errors.As(err, &bad) || !strings.Contains(err.Error(), "secret plain") || strings.Contains(err.Error(), "just-a-token") {
		t.Errorf("a secret of another shape: %v", err)
	}
}
