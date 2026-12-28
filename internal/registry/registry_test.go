package registry

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const ecrImage = "123456789012.dkr.ecr.ap-south-1.amazonaws.com/shop/api:1.4"

func TestParse(t *testing.T) {
	for _, ok := range []string{`{"username":"u","password":"p"}`, `{"accessKey":"a","secretKey":"s"}`} {
		if _, err := Parse("reg", ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"hunter2", `{}`, `{"username":"hunter2"}`, `{"accessKey":"hunter2"}`, `{"username":"hunter2","password":"p","accessKey":"a","secretKey":"s"}`} {
		_, err := Parse("reg", bad)
		if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "secret reg") {
			t.Errorf("%s: %v", bad, err)
		}
		if err != nil && strings.Contains(err.Error(), "hunter2") {
			t.Errorf("the message carries the value: %v", err)
		}
	}
}

func TestHost(t *testing.T) {
	for image, want := range map[string]string{"nginx:1.27": "docker.io", "acme/api": "docker.io", "ghcr.io/acme/api:1": "ghcr.io",
		"localhost:5000/api": "localhost:5000", "localhost/api": "localhost", ecrImage: "123456789012.dkr.ecr.ap-south-1.amazonaws.com"} {
		if got := Host(image); got != want {
			t.Errorf("Host(%s) = %s, want %s", image, got, want)
		}
	}
}

func TestPasswordSignInMakesNoRequest(t *testing.T) {
	s, err := Client{ECR: "http://127.0.0.1:1"}.SignIn(context.Background(), &Credentials{Username: "u", Password: "p"}, "ghcr.io/acme/api:1")
	if err != nil || s != (SignIn{Server: "ghcr.io", Username: "u", Password: "p"}) {
		t.Fatalf("%+v %v", s, err)
	}
}

func TestECRSignIn(t *testing.T) {
	status, answer := http.StatusOK, `{"authorizationData":[{"authorizationToken":"`+base64.StdEncoding.EncodeToString([]byte("AWS:short:lived"))+`"}]}`
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("X-Amz-Target") != "AmazonEC2ContainerRegistry_V20150921.GetAuthorizationToken" {
			t.Errorf("target %q", r.Header.Get("X-Amz-Target"))
		}
		if a := r.Header.Get("Authorization"); !strings.Contains(a, "Credential=AKIA/20261225/ap-south-1/ecr/aws4_request") {
			t.Errorf("authorization %q", a)
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	defer srv.Close()
	c := Client{ECR: srv.URL, Now: func() time.Time { return time.Date(2026, 12, 25, 1, 2, 3, 0, time.UTC) }}
	cr := &Credentials{Secret: "ecr", AccessKey: "AKIA", SecretKey: "topsecret"}
	s, err := c.SignIn(context.Background(), cr, ecrImage)
	if err != nil || s.Username != "AWS" || s.Password != "short:lived" || s.Server != Host(ecrImage) {
		t.Fatalf("%+v %v", s, err)
	}

	status, answer = http.StatusBadRequest, `{"__type":"UnrecognizedClientException","message":"The security token included in the request is invalid."}`
	if _, err = c.SignIn(context.Background(), cr, ecrImage); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "secret ecr") || strings.Contains(err.Error(), "topsecret") {
		t.Errorf("refused keys: %v", err)
	}
	status, answer = http.StatusInternalServerError, `{}`
	if _, err = c.SignIn(context.Background(), cr, ecrImage); err == nil || errors.Is(err, ErrRefused) {
		t.Errorf("a server error must be tried again: %v", err)
	}
	srv.Close()
	if _, err = c.SignIn(context.Background(), cr, ecrImage); err == nil || errors.Is(err, ErrRefused) {
		t.Errorf("an unreachable AWS must be tried again: %v", err)
	}
}

// AWS keys never leave for a host that isn't ECR's, look-alikes included.
func TestAWSKeysOnlyGoToECR(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls++ }))
	defer srv.Close()
	for _, image := range []string{"nginx", "ghcr.io/acme/api:1", "123456789012.dkr.ecr.ap-south-1.amazonaws.com.evil.example/api",
		"123456789012.dkr.ecr.evil.example/x.amazonaws.com/api", "public.ecr.aws/acme/api"} {
		if _, err := (Client{ECR: srv.URL}).SignIn(context.Background(), &Credentials{Secret: "ecr", AccessKey: "a", SecretKey: "s"}, image); !errors.Is(err, ErrRefused) {
			t.Errorf("%s: %v", image, err)
		}
	}
	if calls != 0 {
		t.Errorf("%d requests were made", calls)
	}
}
