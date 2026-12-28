// Package registry turns an image credentials secret into a sign-in for one pull (ADR-062): a username and
// password for any registry, or AWS keys exchanged for a short-lived sign-in to Amazon ECR.
package registry

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/enclavestack/platform/internal/sigv4"
)

// ErrRefused marks credentials that can't work however often they are tried.
var ErrRefused = errors.New("image credentials refused")

const requestTimeout = 20 * time.Second

// Credentials are one image credentials secret: a username and password, or AWS keys. Never logged.
type Credentials struct {
	Secret    string `json:",omitempty"` // the secret's name, for messages
	Username  string `json:",omitempty"`
	Password  string `json:",omitempty"`
	AccessKey string `json:",omitempty"`
	SecretKey string `json:",omitempty"`
}

// Parse reads the secret named name (L3-002 §19.2).
func Parse(name, value string) (*Credentials, error) {
	var c struct{ Username, Password, AccessKey, SecretKey string }
	err := json.Unmarshal([]byte(value), &c)
	user, aws := c.Username != "" && c.Password != "", c.AccessKey != "" && c.SecretKey != ""
	if err != nil || user == aws {
		return nil, fmt.Errorf(`%w: the secret %s must hold JSON {"username": "…", "password": "…"}, or {"accessKey": "…", "secretKey": "…"} for Amazon ECR`, ErrRefused, name)
	}
	return &Credentials{Secret: name, Username: c.Username, Password: c.Password, AccessKey: c.AccessKey, SecretKey: c.SecretKey}, nil
}

// SignIn is what a registry is told for one pull.
type SignIn struct{ Server, Username, Password string }

// Client signs in. The zero value talks to AWS.
type Client struct {
	HTTP *http.Client
	Now  func() time.Time
	// ECR overrides the ECR API's address (tests).
	ECR string
}

// ecrHost is a private ECR registry: account, region and the partition's domain.
var ecrHost = regexp.MustCompile(`^\d{12}\.dkr\.ecr\.([a-z0-9-]+)\.(amazonaws\.com(?:\.cn)?)$`)

// Host is the registry an image reference is pulled from; Docker Hub when it names none.
func Host(image string) string {
	first, _, ok := strings.Cut(image, "/")
	if ok && (strings.ContainsAny(first, ".:") || first == "localhost") {
		return first
	}
	return "docker.io"
}

// SignIn returns the sign-in for image. ECR's is asked for every time: it lasts 12 hours.
func (c Client) SignIn(ctx context.Context, cr *Credentials, image string) (SignIn, error) {
	host := Host(image)
	if cr.AccessKey == "" {
		return SignIn{Server: host, Username: cr.Username, Password: cr.Password}, nil
	}
	m := ecrHost.FindStringSubmatch(host)
	if m == nil {
		return SignIn{}, fmt.Errorf("%w: the secret %s holds AWS keys, which only work for Amazon ECR images, and this one is on %s", ErrRefused, cr.Secret, host)
	}
	region, endpoint := m[1], c.ECR
	if endpoint == "" {
		endpoint = "https://api.ecr." + region + "." + m[2]
	}
	now, hc := time.Now, http.DefaultClient
	if c.Now != nil {
		now = c.Now
	}
	if c.HTTP != nil {
		hc = c.HTTP
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	body := []byte("{}")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/", bytes.NewReader(body))
	if err != nil {
		return SignIn{}, err
	}
	req.Header.Set("Content-Type", "application/x-amz-json-1.1")
	req.Header.Set("X-Amz-Target", "AmazonEC2ContainerRegistry_V20150921.GetAuthorizationToken")
	sigv4.Sign(req, body, cr.AccessKey, cr.SecretKey, region, "ecr", now())
	res, err := hc.Do(req)
	if err != nil {
		return SignIn{}, fmt.Errorf("the sign-in to Amazon ECR in %s can't be reached: %w", region, err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return SignIn{}, fmt.Errorf("read the Amazon ECR sign-in: %w", err)
	}
	if res.StatusCode != http.StatusOK {
		var e struct {
			Type    string `json:"__type"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(raw, &e)
		if res.StatusCode >= 500 || res.StatusCode == http.StatusTooManyRequests || strings.Contains(e.Type, "Throttling") {
			return SignIn{}, fmt.Errorf("couldn't sign in to Amazon ECR: %s %s", res.Status, e.Type)
		}
		return SignIn{}, fmt.Errorf("%w: Amazon ECR refused the keys in the secret %s: %s %s", ErrRefused, cr.Secret, res.Status, e.Type)
	}
	var out struct {
		AuthorizationData []struct {
			AuthorizationToken string `json:"authorizationToken"`
		} `json:"authorizationData"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || len(out.AuthorizationData) == 0 {
		return SignIn{}, errors.New("couldn't sign in to Amazon ECR: it answered without a sign-in")
	}
	tok, err := base64.StdEncoding.DecodeString(out.AuthorizationData[0].AuthorizationToken)
	user, pass, ok := strings.Cut(string(tok), ":")
	if err != nil || !ok {
		return SignIn{}, errors.New("couldn't sign in to Amazon ECR: its answer is unreadable")
	}
	return SignIn{Server: host, Username: user, Password: pass}, nil
}
