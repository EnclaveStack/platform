package api

import (
	"cmp"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
)

// Outside providers that something uses (L2-019 OUT-*, L3-002 §21.3).

// ConnectionResource is a resource that uses a connection.
type ConnectionResource struct {
	ID    string `json:"id"`
	Kind  Kind   `json:"kind"`
	Name  string `json:"name"`
	Phase Phase  `json:"phase"`
}

// Connection is one use of a provider outside EnclaveStack.
type Connection struct {
	Provider          string               `json:"provider"`
	Title             string               `json:"title"`
	Use               string               `json:"use"`
	Target            string               `json:"target"`
	Project           string               `json:"project"`
	CredentialsSecret string               `json:"credentialsSecret"`
	Resources         []ConnectionResource `json:"resources"`
}

// ConnectionList is every connection.
type ConnectionList struct {
	Items []Connection `json:"items"`
}

// What a connection is for.
const (
	UseFiles, UseBackups, UseDNS, UsePublicAccess = "files", "backups", "dns", "public-access"
	UseEmail, UseSecrets, UseAlerts, UseLogs      = "email", "secrets", "alerts", "logs"
	UseImages, UseCode, UseAppService             = "images", "code", "app-service"
)

// ConnectionUses lists every use.
var ConnectionUses = []string{UseFiles, UseBackups, UseDNS, UsePublicAccess, UseEmail, UseSecrets, UseAlerts, UseLogs, UseImages, UseCode, UseAppService}

type provider struct{ id, title string }

var (
	awsCloud    = provider{"aws", "AWS"}
	cloudflare  = provider{"cloudflare", "Cloudflare"}
	google      = provider{"google", "Google"}
	azure       = provider{"microsoft", "Microsoft"}
	gitHub      = provider{"github", "GitHub"}
	gitLab      = provider{"gitlab", "GitLab"}
	ownServer   = provider{"own-server", "Your own server"}
	providerIDs = map[string]provider{
		ProviderCloudflare: cloudflare, ProviderRoute53: awsCloud, ProviderAWS: awsCloud,
		ProviderVault: {"vault", "HashiCorp Vault"}, ProviderOnePassword: {"onepassword", "1Password"},
		ProviderDoppler: {"doppler", "Doppler"}, ProviderInfisical: {"infisical", "Infisical"},
		TunnelTailscale: {"tailscale", "Tailscale"}, TunnelNgrok: {"ngrok", "ngrok"}, TunnelQuick: cloudflare, TunnelRelay: ownServer,
		ChannelSlack: {"slack", "Slack"}, ChannelDiscord: {"discord", "Discord"}, ChannelTelegram: {"telegram", "Telegram"},
	}
	// providerHosts are known by the end of a host name.
	providerHosts = []struct {
		suffix string
		provider
	}{
		{"amazonaws.com", awsCloud}, {"amazonaws.com.cn", awsCloud}, {"cloudflarestorage.com", cloudflare}, {"cloudflare.com", cloudflare},
		{"googleapis.com", google}, {"gcr.io", google}, {"pkg.dev", google}, {"gmail.com", google}, {"google.com", google},
		{"azurecr.io", azure}, {"windows.net", azure}, {"office365.com", azure}, {"office.com", azure}, {"azure.com", azure},
		{"github.com", gitHub}, {"ghcr.io", gitHub}, {"gitlab.com", gitLab}, {"bitbucket.org", provider{"bitbucket", "Bitbucket"}},
		{"docker.io", provider{"docker-hub", "Docker Hub"}}, {"quay.io", provider{"quay", "Quay"}},
		{"digitaloceanspaces.com", provider{"digitalocean", "DigitalOcean"}}, {"digitalocean.com", provider{"digitalocean", "DigitalOcean"}},
		{"backblazeb2.com", provider{"backblaze", "Backblaze"}}, {"wasabisys.com", provider{"wasabi", "Wasabi"}},
		{"your-objectstorage.com", provider{"hetzner", "Hetzner"}}, {"supabase.co", provider{"supabase", "Supabase"}},
		{"resend.com", provider{"resend", "Resend"}}, {"sendgrid.net", provider{"sendgrid", "SendGrid"}}, {"mailgun.org", provider{"mailgun", "Mailgun"}},
		{"postmarkapp.com", provider{"postmark", "Postmark"}}, {"brevo.com", provider{"brevo", "Brevo"}},
		{"grafana.net", provider{"grafana", "Grafana Cloud"}}, {"datadoghq.com", provider{"datadog", "Datadog"}}, {"datadoghq.eu", provider{"datadog", "Datadog"}},
		{"slack.com", provider{"slack", "Slack"}}, {"discord.com", provider{"discord", "Discord"}},
	}
)

// hostOf is the host of an address, with or without a scheme, and never its user, password or path.
func hostOf(address string) string {
	if !strings.Contains(address, "://") {
		address = "x://" + address
	}
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

func providerOf(host string) provider {
	for _, p := range providerHosts {
		if host == p.suffix || strings.HasSuffix(host, "."+p.suffix) {
			return p.provider
		}
	}
	host = cmp.Or(host, "elsewhere")
	return provider{host, host}
}

// registryOf is the host an image is pulled from.
func registryOf(image string) string {
	first, _, ok := strings.Cut(image, "/")
	if ok && (strings.ContainsAny(first, ".:") || first == "localhost") {
		return hostOf(first)
	}
	return "docker.io"
}

// repositoryOf is a Git address without user or password.
func repositoryOf(git string) string {
	u, err := url.Parse(git)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Host) + strings.TrimSuffix(u.Path, ".git")
}

// Connections finds the outside providers that resources use. services has the titles of the catalogue's
// connections, by template name.
func Connections(resources []Resource, services map[string]string) []Connection {
	type key struct{ provider, use, target, secret, project string }
	found := map[key]*Connection{}
	for _, r := range resources {
		add := func(p provider, use, target, secret string) {
			k := key{p.id, use, target, secret, r.Project}
			if found[k] == nil {
				found[k] = &Connection{Provider: p.id, Title: p.title, Use: use, Target: target, Project: r.Project, CredentialsSecret: secret}
			}
			found[k].Resources = append(found[k].Resources, ConnectionResource{ID: r.ID, Kind: r.Kind, Name: r.Name, Phase: r.Status.Phase})
		}
		addS3 := func(s S3Destination, use string) {
			add(providerOf(hostOf(s.Endpoint)), use, s.Bucket, s.CredentialsSecret)
		}
		addImage := func(image, secret string) {
			if image != "" && secret != "" {
				host := registryOf(image)
				add(providerOf(host), UseImages, host, secret)
			}
		}
		switch r.Kind {
		case KindApp:
			s := specAs[AppSpec](r)
			addImage(s.Image, s.ImageCredentialsSecret)
			if s.Source != nil {
				repo := repositoryOf(s.Source.Git)
				add(providerOf(hostOf(s.Source.Git)), UseCode, repo, s.Source.CredentialsSecret)
			}
		case KindJob:
			s := specAs[JobSpec](r)
			addImage(s.Image, s.ImageCredentialsSecret)
		case KindFunction:
			s := specAs[FunctionSpec](r)
			addImage(s.Image, s.ImageCredentialsSecret)
		case KindBucket:
			if s := specAs[BucketSpec](r); s.External != nil {
				addS3(*s.External, UseFiles)
			}
		case KindBackup:
			if s := specAs[BackupSpec](r); s.Destination.S3 != nil {
				addS3(*s.Destination.S3, UseBackups)
			}
		case KindZone:
			s := specAs[ZoneSpec](r)
			add(providerIDs[s.Provider], UseDNS, s.Zone, s.CredentialsSecret)
		case KindTunnel:
			s := specAs[TunnelSpec](r)
			p, ok := providerIDs[s.Provider]
			host := hostOf(s.URL)
			if !ok { // a connector of one's own: known by its address, if it has one
				p = providerOf(host)
			}
			add(p, UsePublicAccess, cmp.Or(s.Machine, s.Domain, s.Hostname, host, s.App), s.CredentialsSecret)
		case KindEmail:
			if s := specAs[EmailSpec](r); s.Mode == EmailRelaying && s.Relay != nil {
				host := hostOf(s.Relay.Host)
				add(providerOf(host), UseEmail, host, s.Relay.CredentialsSecret)
			}
		case KindSecretStore:
			s := specAs[SecretStoreSpec](r)
			_, secret := s.CredentialSecret()
			add(providerIDs[s.Provider], UseSecrets, storeTarget(s), secret)
		case KindChannel:
			s := specAs[ChannelSpec](r)
			if s.Webhook != nil {
				host := hostOf(s.Webhook.URL)
				add(providerOf(host), UseAlerts, host, s.Webhook.Secret)
			} else if p, ok := providerIDs[s.Type]; ok {
				add(p, UseAlerts, "", s.Secret)
			}
		case KindLogExport:
			d := specAs[LogExportSpec](r).Destination
			if d.S3 != nil {
				addS3(d.S3.S3Destination, UseLogs)
			}
			for _, h := range []*LogHTTP{d.HTTP, d.OTLP, d.Loki} {
				if h != nil {
					host := hostOf(cmp.Or(h.URL, h.Endpoint))
					add(providerOf(host), UseLogs, host, h.HeadersSecret)
				}
			}
		case KindStack:
			if s := specAs[StackSpec](r); services[s.Template] != "" {
				add(provider{s.Template, services[s.Template]}, UseAppService, "", "")
			}
		}
	}
	out := make([]Connection, 0, len(found))
	for _, c := range found {
		slices.SortFunc(c.Resources, func(a, b ConnectionResource) int {
			return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Name, b.Name))
		})
		out = append(out, *c)
	}
	slices.SortFunc(out, func(a, b Connection) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)), cmp.Compare(slices.Index(ConnectionUses, a.Use), slices.Index(ConnectionUses, b.Use)),
			cmp.Compare(a.Target, b.Target), cmp.Compare(a.Project, b.Project), cmp.Compare(a.CredentialsSecret, b.CredentialsSecret))
	})
	return out
}

// specAs reads a stored spec, which was checked when it was saved.
func specAs[T any](r Resource) T {
	var s T
	_ = json.Unmarshal(r.Spec, &s)
	return s
}

func storeTarget(s SecretStoreSpec) string {
	switch {
	case s.Vault != nil:
		return hostOf(s.Vault.Address)
	case s.OnePassword != nil:
		return s.OnePassword.Vault
	case s.AWS != nil:
		return s.AWS.Region
	case s.Infisical != nil:
		return s.Infisical.Environment
	}
	return ""
}
