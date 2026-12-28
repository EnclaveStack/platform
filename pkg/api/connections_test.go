package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestConnections(t *testing.T) {
	res := func(kind Kind, name, spec string) Resource {
		r := Resource{ID: name, Project: "shop", Kind: kind, Name: name, Spec: json.RawMessage(spec)}
		r.Status.Phase = PhaseReady
		return r
	}
	got := Connections([]Resource{
		res(KindBucket, "media", `{"external":{"endpoint":"https://s3.eu-west-1.amazonaws.com","bucket":"shop-media","credentialsSecret":"aws"}}`),
		res(KindBucket, "local", `{}`),
		res(KindBackup, "nightly", `{"destination":{"s3":{"endpoint":"abc.r2.cloudflarestorage.com","bucket":"dumps","credentialsSecret":"r2"}}}`),
		res(KindBackup, "inside", `{"destination":{"bucket":"local"}}`),
		res(KindApp, "web", `{"image":"1234.dkr.ecr.eu-west-1.amazonaws.com/web:1","imageCredentialsSecret":"ecr"}`),
		res(KindJob, "sweep", `{"image":"1234.dkr.ecr.eu-west-1.amazonaws.com/sweep:1","imageCredentialsSecret":"ecr"}`),
		res(KindApp, "nginx", `{"image":"nginx:1.27"}`),
		res(KindApp, "private", `{"image":"acme/api:1","imageCredentialsSecret":"hub"}`),
		res(KindApp, "site", `{"source":{"git":"https://bob:hunter2@github.com/acme/site.git","ref":"main"}}`),
		res(KindZone, "zone", `{"provider":"route53","zone":"example.com","credentialsSecret":"aws"}`),
		res(KindTunnel, "relay", `{"provider":"relay","machine":"edge"}`),
		res(KindTunnel, "own", `{"provider":"custom","app":"web","url":"https://x.tunnel.example/key123"}`),
		res(KindEmail, "mail", `{"mode":"relay","relay":{"host":"smtp.resend.com","credentialsSecret":"resend"}}`),
		res(KindEmail, "caught", `{"mode":"capture"}`),
		res(KindSecretStore, "vault", `{"provider":"vault","vault":{"address":"https://vault.example.com:8200","tokenSecret":"vt"}}`),
		res(KindChannel, "slack", `{"type":"slack","secret":"hook"}`),
		res(KindChannel, "hook", `{"type":"webhook","webhook":{"url":"https://hooks.example.com/services/T0/key456"}}`),
		res(KindChannel, "mails", `{"type":"email","email":{"service":"mail"}}`),
		res(KindLogExport, "loki", `{"destination":{"loki":{"url":"https://123:key789@logs-prod.grafana.net/loki"}}}`),
		res(KindStack, "db", `{"template":"supabase"}`),
		res(KindStack, "blog", `{"template":"wordpress"}`),
	}, map[string]string{"supabase": "Supabase"})
	var lines []string
	for _, c := range got {
		var by []string
		for _, r := range c.Resources {
			by = append(by, r.Name)
		}
		lines = append(lines, fmt.Sprintf("%s %s %s [%s] %s", c.Provider, c.Use, c.Target, c.CredentialsSecret, strings.Join(by, ",")))
	}
	want := `aws files shop-media [aws] media
aws dns example.com [aws] zone
aws images 1234.dkr.ecr.eu-west-1.amazonaws.com [ecr] web,sweep
cloudflare backups dumps [r2] nightly
docker-hub images docker.io [hub] private
github code github.com/acme/site [] site
grafana logs logs-prod.grafana.net [] loki
vault secrets vault.example.com [vt] vault
hooks.example.com alerts hooks.example.com [] hook
resend email smtp.resend.com [resend] mail
slack alerts  [hook] slack
supabase app-service  [] db
x.tunnel.example public-access x.tunnel.example [] own
own-server public-access edge [] relay`
	if s := strings.Join(lines, "\n"); s != want {
		t.Errorf("connections\n%s\n\nwant\n%s", s, want)
	}
	if b, _ := json.Marshal(got); strings.Contains(string(b), "key") || strings.Contains(string(b), "hunter2") {
		t.Errorf("a key is shown: %s", b)
	}
}

func TestProviderNames(t *testing.T) {
	for host, want := range map[string]string{"s3.amazonaws.com": "aws", "evilamazonaws.com": "evilamazonaws.com", "github.com": "github", "": "elsewhere", "192.168.1.5": "192.168.1.5"} {
		if got := providerOf(host).id; got != want {
			t.Errorf("%q is %s, want %s", host, got, want)
		}
	}
	// Every provider that a resource can name has a title.
	for _, l := range [][]string{DNSProviders, SecretStoreProviders} {
		for _, p := range l {
			if providerIDs[p].title == "" {
				t.Errorf("%s has no title", p)
			}
		}
	}
}
